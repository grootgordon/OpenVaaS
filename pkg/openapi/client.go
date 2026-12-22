package openapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/idgen"
)

// Client calls an Alibaba Cloud style RPC OpenAPI.
type Client struct {
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string
	Version         string
	SecurityToken   string
	HTTP            *http.Client
	UserAgent       string
	Now             func() time.Time
}

// NewClient creates a client with sane defaults.
func NewClient(endpoint, accessKeyID, accessKeySecret, version string) *Client {
	return &Client{
		Endpoint:        strings.TrimRight(endpoint, "/"),
		AccessKeyID:     accessKeyID,
		AccessKeySecret: accessKeySecret,
		Version:         version,
		HTTP:            &http.Client{Timeout: 30 * time.Second},
		UserAgent:       "openvaas-sdk-go/1.0",
	}
}

// Flatten converts a nested parameter structure into the flat dotted form
// used by the RPC protocol (Outputs.1.TemplateId=...).
func Flatten(prefix string, v any, out url.Values) error {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	if rv.Type() == timeType {
		out.Set(prefix, rv.Interface().(time.Time).UTC().Format(time.RFC3339))
		return nil
	}
	switch rv.Kind() {
	case reflect.String:
		out.Set(prefix, rv.String())
	case reflect.Bool:
		out.Set(prefix, strconv.FormatBool(rv.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		out.Set(prefix, strconv.FormatInt(rv.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		out.Set(prefix, strconv.FormatUint(rv.Uint(), 10))
	case reflect.Float32, reflect.Float64:
		out.Set(prefix, strconv.FormatFloat(rv.Float(), 'f', -1, 64))
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
			out.Set(prefix, string(rv.Bytes()))
			return nil
		}
		for i := 0; i < rv.Len(); i++ {
			if err := Flatten(fmt.Sprintf("%s.%d", prefix, i+1), rv.Index(i).Interface(), out); err != nil {
				return err
			}
		}
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return fmt.Errorf("parameter %s: map keys must be strings", prefix)
		}
		keys := make([]string, 0, rv.Len())
		for _, k := range rv.MapKeys() {
			keys = append(keys, k.String())
		}
		sort.Strings(keys)
		for _, k := range keys {
			name := k
			if prefix != "" {
				name = prefix + "." + k
			}
			if err := Flatten(name, rv.MapIndex(reflect.ValueOf(k).Convert(rv.Type().Key())).Interface(), out); err != nil {
				return err
			}
		}
	case reflect.Struct:
		t := rv.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" {
				continue
			}
			name := fieldParamName(f)
			if name == "" {
				continue
			}
			full := name
			if prefix != "" {
				full = prefix + "." + name
			}
			if err := Flatten(full, rv.Field(i).Interface(), out); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("parameter %s: unsupported type %s", prefix, rv.Type())
	}
	return nil
}

// BuildParams flattens action parameters and adds the common RPC parameters.
func (c *Client) BuildParams(action string, params map[string]any) (url.Values, error) {
	values := url.Values{}
	for k, v := range params {
		if err := Flatten(k, v, values); err != nil {
			return nil, err
		}
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	values.Set("Action", action)
	values.Set("Version", c.Version)
	values.Set("Format", "JSON")
	values.Set("AccessKeyId", c.AccessKeyID)
	values.Set("SignatureMethod", "HMAC-SHA1")
	values.Set("SignatureVersion", "1.0")
	values.Set("SignatureNonce", idgen.RequestID())
	values.Set("Timestamp", now().UTC().Format("2006-01-02T15:04:05Z"))
	if c.SecurityToken != "" {
		values.Set("SecurityToken", c.SecurityToken)
	}
	values.Set("Signature", Sign(http.MethodPost, values, c.AccessKeySecret))
	return values, nil
}

// Do invokes an action and returns the decoded response object.
func (c *Client) Do(ctx context.Context, action string, params map[string]any) (map[string]any, error) {
	var out map[string]any
	err := c.DoInto(ctx, action, params, &out)
	return out, err
}

// DoInto invokes an action and decodes the response into out.
func (c *Client) DoInto(ctx context.Context, action string, params map[string]any, out any) error {
	values, err := c.BuildParams(action, params)
	if err != nil {
		return InvalidParameter("failed to build request: %v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint+"/", strings.NewReader(values.Encode()))
	if err != nil {
		return InternalError("failed to build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	// A redirect must never forward a signed form to a different origin.
	transport := *client
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := transport.Do(req)
	if err != nil {
		return ServiceUnavailable("request to %s failed: %v", action, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return ServiceUnavailable("failed to read response of %s: %v", action, err)
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Code      string `json:"Code"`
			Message   string `json:"Message"`
			RequestID string `json:"RequestId"`
		}
		_ = json.Unmarshal(body, &e)
		if e.Code == "" {
			e.Code = "InternalError"
			e.Message = http.StatusText(resp.StatusCode)
		}
		apiErr := &Error{Code: e.Code, Message: e.Message, HTTPStatus: resp.StatusCode, Retryable: resp.StatusCode >= 500 || resp.StatusCode == 429}
		if secs, convErr := strconv.Atoi(resp.Header.Get("Retry-After")); convErr == nil && secs > 0 {
			apiErr.RetryAfter = secs
		}
		return apiErr
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return InternalError("failed to decode response of %s: %v", action, err)
	}
	return nil
}

// IsCode reports whether err is an OpenAPI error with the given code.
func IsCode(err error, code string) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Code == code
	}
	return false
}
