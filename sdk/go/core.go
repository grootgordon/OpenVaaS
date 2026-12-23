// Package openvaas is the Go SDK of OpenVaaS: a small hand written core
// (credentials, V1 signing, retries, errors, callback verification) and a
// generated interface layer (one method per action, types.go and
// actions.go).
//
//	client := openvaas.NewClient(openvaas.Config{}) // reads OPENVAAS_* from the environment
//	job, err := client.SubmitMediaInfoJob(ctx, &openvaas.SubmitMediaInfoJobRequest{
//		Input: openvaas.Input{Bucket: "media", Object: "src/movie.mp4"},
//	})
//	done, err := client.WaitJob(ctx, job.Job.JobId, openvaas.WaitOptions{})
package openvaas

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultVersion is the API version the SDK talks.
const DefaultVersion = "2014-06-18"

// Environment variables the SDK reads when a field is left empty.
const (
	EnvAccessKeyID     = "OPENVAAS_ACCESS_KEY_ID"
	EnvAccessKeySecret = "OPENVAAS_ACCESS_KEY_SECRET"
	EnvMPSEndpoint     = "OPENVAAS_MPS_ENDPOINT"
	EnvVODEndpoint     = "OPENVAAS_VOD_ENDPOINT"
)

// Config configures a Client. Empty fields fall back to the environment
// and then to the local all-in-one process.
type Config struct {
	AccessKeyID     string
	AccessKeySecret string
	Endpoint        string
	Version         string
	HTTPClient      *http.Client
	// MaxRetries applies to throttling and to ambiguous failures of reads
	// and idempotent MPS submissions. Zero means 3 and negative disables retries.
	MaxRetries int
	UserAgent  string
}

// Client calls the OpenMPS OpenAPI.
type Client struct{ *rpcClient }

// VODClient calls OpenVOD with the same credentials and transport options as MPS.
type VODClient struct{ *rpcClient }

// IdentityClient manages the signing account's own keys.
type IdentityClient struct{ *rpcClient }

// AdminClient manages accounts and keys with platform administrator credentials.
type AdminClient struct{ *rpcClient }

// NewIdentityClient defaults to MPS. Set Endpoint to select VOD.
func NewIdentityClient(cfg Config) *IdentityClient {
	return &IdentityClient{newRPCClient(cfg, EnvMPSEndpoint, "http://127.0.0.1:8090", IdentityVersion)}
}

// NewAdminClient defaults to MPS. Set Endpoint to provision accounts via VOD.
func NewAdminClient(cfg Config) *AdminClient {
	return &AdminClient{newRPCClient(cfg, EnvMPSEndpoint, "http://127.0.0.1:8090", AdminVersion)}
}

type rpcClient struct {
	cfg  Config
	http *http.Client
}

// NewClient is the original MPS constructor.
func NewClient(cfg Config) *Client { return NewMPSClient(cfg) }

// NewMPSClient reads the MPS endpoint and shared credentials when omitted.
func NewMPSClient(cfg Config) *Client {
	return &Client{newRPCClient(cfg, EnvMPSEndpoint, "http://127.0.0.1:8090", DefaultVersion)}
}

// NewVODClient reads the VOD endpoint and shared credentials when omitted.
func NewVODClient(cfg Config) *VODClient {
	return &VODClient{newRPCClient(cfg, EnvVODEndpoint, "http://127.0.0.1:8080", VODVersion)}
}

func newRPCClient(cfg Config, endpointEnv, fallback, version string) *rpcClient {
	if cfg.AccessKeyID == "" {
		cfg.AccessKeyID = os.Getenv(EnvAccessKeyID)
	}
	if cfg.AccessKeySecret == "" {
		cfg.AccessKeySecret = os.Getenv(EnvAccessKeySecret)
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = os.Getenv(endpointEnv)
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = fallback
	}
	cfg.Endpoint = strings.TrimSuffix(cfg.Endpoint, "/")
	if cfg.Version == "" {
		cfg.Version = version
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	// Do not forward a signed request body, even on HTTP 307/308.
	transport := *cfg.HTTPClient
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cfg.HTTPClient = &transport
	if cfg.MaxRetries == 0 {
		cfg.MaxRetries = 3
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "openvaas-sdk-go/1.0"
	}
	return &rpcClient{cfg: cfg, http: cfg.HTTPClient}
}

// Error is an API error. RequestID can be used to look the call up in the
// operation logs.
type Error struct {
	Code       string `json:"Code"`
	Message    string `json:"Message"`
	RequestID  string `json:"RequestId"`
	HTTPStatus int    `json:"-"`
	// RetryAfter is the Retry-After header of a throttled call, in seconds.
	RetryAfter int `json:"-"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("openvaas: %s: %s (request %s, http %d)", e.Code, e.Message, e.RequestID, e.HTTPStatus)
}

// Throttled reports whether the call was rate limited.
func (e *Error) Throttled() bool { return e.HTTPStatus == http.StatusTooManyRequests }

// call invokes one action: the request struct is flattened into form
// parameters, signed, sent, and the JSON response is decoded into out.
func (c *rpcClient) call(ctx context.Context, action string, req any, out any) error {
	params, err := flatten(req)
	if err != nil {
		return err
	}
	// A connection can be lost after the operation committed. Only retry
	// reads and MPS requests carrying an idempotency key in that case.
	safe := strings.HasPrefix(action, "List") || strings.HasPrefix(action, "Get") || strings.HasPrefix(action, "Search") || strings.HasPrefix(action, "Query") || strings.HasPrefix(action, "Describe") ||
		(c.cfg.Version == DefaultVersion && strings.HasPrefix(action, "Submit") && params.Get("ClientRequestId") != "")
	for attempt := 0; ; attempt++ {
		apiErr, retryAfter, err := c.do(ctx, action, params, out)
		if err == nil {
			return nil
		}
		if apiErr == nil || attempt >= c.cfg.MaxRetries || (!safe && !apiErr.Throttled()) {
			return err
		}
		wait := retryAfter
		if wait <= 0 {
			wait = time.Duration(200*(1<<attempt)) * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// do performs one attempt. It returns a non-nil *Error as first value when
// the failure is retryable.
func (c *rpcClient) do(ctx context.Context, action string, params url.Values, out any) (retryable *Error, retryAfter time.Duration, err error) {
	values := url.Values{}
	for k, v := range params {
		values[k] = v
	}
	values.Set("Action", action)
	values.Set("Version", c.cfg.Version)
	values.Set("Format", "JSON")
	values.Set("AccessKeyId", c.cfg.AccessKeyID)
	values.Set("SignatureMethod", "HMAC-SHA1")
	values.Set("SignatureVersion", "1.0")
	values.Set("SignatureNonce", nonce())
	values.Set("Timestamp", time.Now().UTC().Format("2006-01-02T15:04:05Z"))
	values.Set("Signature", sign(http.MethodPost, values, c.cfg.AccessKeySecret))

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Endpoint+"/", strings.NewReader(values.Encode()))
	if err != nil {
		return nil, 0, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", c.cfg.UserAgent)

	resp, err := c.http.Do(httpReq)
	if err != nil {
		// A network failure is retried like a server error.
		return &Error{Code: "ServiceUnavailable", Message: err.Error(), HTTPStatus: http.StatusServiceUnavailable}, 0, &Error{Code: "ServiceUnavailable", Message: err.Error(), HTTPStatus: http.StatusServiceUnavailable}
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if readErr != nil {
		return &Error{Code: "ServiceUnavailable", Message: readErr.Error(), HTTPStatus: http.StatusServiceUnavailable}, 0, &Error{Code: "ServiceUnavailable", Message: readErr.Error(), HTTPStatus: http.StatusServiceUnavailable}
	}
	if resp.StatusCode >= 300 {
		apiErr := &Error{HTTPStatus: resp.StatusCode}
		if json.Unmarshal(body, apiErr) != nil || apiErr.Code == "" {
			apiErr.Code = "InternalError"
			apiErr.Message = http.StatusText(resp.StatusCode)
		}
		if secs, convErr := strconv.Atoi(resp.Header.Get("Retry-After")); convErr == nil {
			apiErr.RetryAfter = secs
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			return apiErr, time.Duration(apiErr.RetryAfter) * time.Second, apiErr
		}
		return nil, 0, apiErr
	}
	if out == nil {
		return nil, 0, nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return nil, 0, fmt.Errorf("openvaas: decode %s response: %w", action, err)
	}
	return nil, 0, nil
}

// ---------------------------------------------------------------- signing

// PercentEncode is Alibaba Cloud's percentEncode: RFC 3986, spaces as
// %20, '*' as %2A, '~' as is.
func PercentEncode(s string) string {
	e := url.QueryEscape(s)
	e = strings.ReplaceAll(e, "+", "%20")
	e = strings.ReplaceAll(e, "*", "%2A")
	e = strings.ReplaceAll(e, "%7E", "~")
	return e
}

func sign(method string, params url.Values, secret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k != "Signature" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var canonical strings.Builder
	for i, k := range keys {
		if i > 0 {
			canonical.WriteByte('&')
		}
		canonical.WriteString(PercentEncode(k))
		canonical.WriteByte('=')
		canonical.WriteString(PercentEncode(params.Get(k)))
	}
	stringToSign := method + "&" + PercentEncode("/") + "&" + PercentEncode(canonical.String())
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func nonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(b[:])
}

// ---------------------------------------------------------------- parameters

// flatten turns a request struct into form parameters: scalars are sent
// as they are, objects and arrays as JSON strings, and fields tagged
// wire:"indexed" as Name.1, Name.2, ... Zero fields with `omitempty` are
// left out.
func flatten(req any) (url.Values, error) {
	out := url.Values{}
	if req == nil {
		return out, nil
	}
	v := reflect.ValueOf(req)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return out, nil
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, fmt.Errorf("openvaas: a request must be a struct, got %s", v.Kind())
	}
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue
		}
		name, omitEmpty := jsonTag(f)
		if name == "-" || name == "" {
			continue
		}
		fv := v.Field(i)
		if f.Tag.Get("wire") == "indexed" && fv.Kind() == reflect.Slice {
			for j := 0; j < fv.Len(); j++ {
				out.Set(fmt.Sprintf("%s.%d", name, j+1), scalar(fv.Index(j)))
			}
			continue
		}
		if omitEmpty && fv.IsZero() {
			continue
		}
		out.Set(name, scalar(fv))
	}
	return out, nil
}

func jsonTag(f reflect.StructField) (name string, omitEmpty bool) {
	tag := f.Tag.Get("json")
	parts := strings.Split(tag, ",")
	for _, p := range parts[1:] {
		if p == "omitempty" {
			omitEmpty = true
		}
	}
	return parts[0], omitEmpty
}

// scalar renders one value as a form field: structured values as JSON.
func scalar(v reflect.Value) string {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	if v.Type() == reflect.TypeOf(time.Time{}) {
		return v.Interface().(time.Time).UTC().Format("2006-01-02T15:04:05Z")
	}
	switch v.Kind() {
	case reflect.String:
		return v.String()
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'f', -1, 64)
	default:
		raw, err := json.Marshal(v.Interface())
		if err != nil {
			return ""
		}
		return string(raw)
	}
}

// ---------------------------------------------------------------- helpers

// WaitOptions tunes WaitJob.
type WaitOptions struct {
	// Interval between polls; 2 seconds by default.
	Interval time.Duration
	// Timeout for the whole wait; 30 minutes by default.
	Timeout time.Duration
}

// WaitJob polls QueryJob until the job reaches a terminal state and
// returns it. A job that ends in Fail or Canceled is returned as well;
// callers check Job.State.
func (c *Client) WaitJob(ctx context.Context, jobID string, opts WaitOptions) (*Job, error) {
	if opts.Interval <= 0 {
		opts.Interval = 2 * time.Second
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	for {
		out, err := c.QueryJob(ctx, &QueryJobRequest{JobId: jobID})
		if err != nil {
			return nil, err
		}
		switch out.Job.State {
		case "Success", "Fail", "Canceled":
			return &out.Job, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(opts.Interval):
		}
	}
}

// Callback headers of the signed webhook.
const (
	HeaderTimestamp = "X-OpenVaaS-Timestamp"
	HeaderSignature = "X-OpenVaaS-Signature"
)

// VerifyCallback checks the signature of an OpenMPS or OpenVOD callback:
// hex(HMAC-SHA1(secret, timestamp + "\\n" + body)), with a five minute
// tolerance on the timestamp. headers may be an http.Header or any value
// with a Get method (the generated SDKs pass the header map).
func VerifyCallback(headers interface{ Get(string) string }, body []byte, secret string) bool {
	return VerifyCallbackAt(headers, body, secret, time.Now(), 5*time.Minute)
}

// VerifyCallbackAt is VerifyCallback with an explicit clock and tolerance.
func VerifyCallbackAt(headers interface{ Get(string) string }, body []byte, secret string, now time.Time, maxSkew time.Duration) bool {
	if secret == "" {
		return false
	}
	timestamp := headers.Get(HeaderTimestamp)
	signature := headers.Get(HeaderSignature)
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	if d := now.Sub(time.Unix(ts, 0)); d > maxSkew || d < -maxSkew {
		return false
	}
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("\n"))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(signature))
}
