package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// adminClient talks to the admin server of the running OpenResty over
// its unix socket (manager spec 7). Errors wrap the status and the
// path, never a response body: bodies can hold state the operator did
// not choose to log.
type adminClient struct {
	sock string
	http *http.Client
}

func newAdminClient(sock string) *adminClient {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}
	return &adminClient{
		sock: sock,
		http: &http.Client{Transport: tr, Timeout: 10 * time.Second},
	}
}

func (c *adminClient) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://openresty"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &adminStatusError{method: method, path: path, status: resp.StatusCode}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

// adminStatusError is a non 2xx answer of the admin server. Errors wrap
// the status and the path, never a response body: bodies can hold state
// the operator did not choose to log.
type adminStatusError struct {
	method string
	path   string
	status int
}

func (e *adminStatusError) Error() string {
	return fmt.Sprintf("edge: admin %s %s: status %d", e.method, e.path, e.status)
}

// adminStatus reports the HTTP status of an admin error.
func adminStatus(err error) (int, bool) {
	var se *adminStatusError
	if errors.As(err, &se) {
		return se.status, true
	}
	return 0, false
}

// adminState is GET /state.
type adminState struct {
	StateVersion int64  `json:"StateVersion"`
	Domains      int    `json:"Domains"`
	OpenResty    string `json:"OpenResty"`
	Started      int64  `json:"Started"`
}

func (c *adminClient) state(ctx context.Context) (adminState, error) {
	var st adminState
	err := c.do(ctx, http.MethodGet, "/state", nil, &st)
	return st, err
}

// putDomains pushes the domain configuration (the domainsResponse JSON
// as served by VOD).
func (c *adminClient) putDomains(ctx context.Context, resp domainsResponse) error {
	return c.do(ctx, http.MethodPut, "/state/domains", resp, nil)
}

// putGenerations pushes the purge generations. The task type hint feeds
// the openvaas_edge_tasks_total metric of the data plane.
func (c *adminClient) putGenerations(ctx context.Context, gens map[string]map[string]uint64, taskType string) error {
	path := "/state/generations"
	if taskType != "" {
		path += "?task=" + taskType
	}
	return c.do(ctx, http.MethodPut, path, gens, nil)
}

// preload warms one object.
func (c *adminClient) preload(ctx context.Context, domainName, objectPath string) error {
	var out struct {
		Status int    `json:"Status"`
		Cache  string `json:"Cache"`
	}
	err := c.do(ctx, http.MethodPost, "/preload", map[string]string{
		"DomainName": domainName,
		"ObjectPath": objectPath,
	}, &out)
	if err != nil {
		return err
	}
	if out.Status >= 300 {
		return fmt.Errorf("edge: admin preload %s%s: status %d", domainName, objectPath, out.Status)
	}
	return nil
}

func (c *adminClient) usage(ctx context.Context) ([]UsageRecord, error) {
	var recs []UsageRecord
	if err := c.do(ctx, http.MethodGet, "/usage", nil, &recs); err != nil {
		return nil, err
	}
	return recs, nil
}

// putCacheBytes pushes the cache directory size the manager measured
// with its own walk; the data plane has no file system API.
func (c *adminClient) putCacheBytes(ctx context.Context, total int64) error {
	return c.do(ctx, http.MethodPut, "/stats/cache_bytes", map[string]int64{"CacheBytes": total}, nil)
}

func (c *adminClient) flush(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/flush", nil, nil)
}
