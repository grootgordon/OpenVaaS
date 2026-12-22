package openvaas

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// UploadResult is the upload gateway's acknowledgement, before any asynchronous media processing.
type UploadResult struct {
	Id        string
	Kind      string
	Size      int64
	ETag      string
	Status    string
	RequestId string
}

// Upload streams a video, image or attachment using a trusted ticket returned by
// CreateUpload* or RefreshUploadVideo. The context controls the transfer timeout.
// Use -1 for an unknown length. A ticket is single-use and uploads are never retried.
func (c *VODClient) Upload(ctx context.Context, address, auth string, body io.Reader, size int64) (*UploadResult, error) {
	var dst struct{ Endpoint, Kind, Id string }
	var cred struct{ UploadToken, Kind, Id string }
	decode := func(src string, v any) bool {
		raw, err := base64.StdEncoding.DecodeString(src)
		return err == nil && json.Unmarshal(raw, v) == nil
	}
	invalid := errors.New("openvaas: invalid upload ticket")
	if !decode(address, &dst) || !decode(auth, &cred) || cred.UploadToken == "" || dst.Id == "" || dst.Id != cred.Id || dst.Kind != cred.Kind || (dst.Kind != "video" && dst.Kind != "image" && dst.Kind != "attached") {
		return nil, invalid
	}
	endpoint, err := url.Parse(dst.Endpoint)
	if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, invalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(dst.Endpoint, "/")+"/"+dst.Kind+"/"+url.PathEscape(dst.Id), body)
	if err != nil {
		return nil, invalid
	}
	req.ContentLength = size
	req.Header.Set("X-Upload-Token", cred.UploadToken)
	req.Header.Set("Content-Type", "application/octet-stream")
	client := http.Client{Transport: c.http.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	dec := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		apiErr := &Error{HTTPStatus: res.StatusCode}
		if dec.Decode(apiErr) != nil || apiErr.Code == "" {
			return nil, fmt.Errorf("openvaas: upload failed with HTTP %d", res.StatusCode)
		}
		return nil, apiErr
	}
	var out UploadResult
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	if out.Status != "Completed" || out.Id != dst.Id {
		return nil, errors.New("openvaas: incomplete upload")
	}
	return &out, nil
}
