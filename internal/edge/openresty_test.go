package edge_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// The cache and HTTP behavior tests of the Go edge (edge_test.go), ported
// one to one to the OpenResty data plane. Every test runs a real
// OpenResty against a fake control plane and, where the legacy test
// counted origin reads, against a fake origin server. The legacy tests
// advanced a fake clock; here the TTLs are 2 s and the waits are real
// (the cache clock has one second granularity, so expiry waits are
// 3.3 s). The tests are parallel so their waits overlap instead of
// stretching the whole package.

// poTTLWait is the real wait that replaces one legacy fake clock advance
// past the expiry of a TTL 2 object: the entry goes stale when the cache
// clock (one second granularity) passes the fill second plus the TTL, so
// 2 s TTL need at most 3 s of wall time; the margin stays above that.
const poTTLWait = 3200 * time.Millisecond

// poWaitCacheBytes polls /healthz until the manager pushed a cache size
// of at least min bytes and returns it. The Go edge measured its cache
// index in process (cache.count / cache.bytes); the OpenResty edge
// reports the directory size the manager measured and pushed (data
// plane spec 11).
func poWaitCacheBytes(t *testing.T, e *edgetest.Edge, min int64, timeout time.Duration) int64 {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		resp, body := e.Get("anything", "/healthz")
		if resp.StatusCode == 200 {
			var h struct {
				CacheBytes int64 `json:"cache_bytes"`
			}
			_ = json.Unmarshal(body, &h)
			if h.CacheBytes >= min {
				return h.CacheBytes
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("cache_bytes never reached %d (last body %s)", min, body)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// poGetUntil issues a GET until it answers with the wanted status (the
// manager pushes its persisted state shortly after the data plane
// starts accepting connections) and returns the response.
func poGetUntil(t *testing.T, e *edgetest.Edge, host, target string, want int, timeout time.Duration) (*http.Response, []byte) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		resp, body := e.Do(http.MethodGet, host, target, nil)
		if resp.StatusCode == want {
			return resp, body
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s never answered %d (last %d: %s)", target, want, resp.StatusCode, body)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func poHeader(t *testing.T, resp *http.Response, name, want string) {
	t.Helper()
	if got := resp.Header.Get(name); got != want {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

// ------------------------------------------------------------------ cache

// TestCacheMissThenHitOpenresty is edge_test.go TestCacheMissThenHit:
// one object fetched twice, the second answer served from the cache,
// then a HEAD with the cached length.
func TestCacheMissThenHitOpenresty(t *testing.T) {
	t.Parallel()
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	cfg := edge.Config{}
	cfg.Cache.SizeInterval = 200 * time.Millisecond
	e := edgetest.Start(t, cfg, ctl)
	e.Put("video/1/a.ts", "hello world")

	r := func() *http.Response {
		t.Helper()
		resp, _ := e.Do(http.MethodGet, "vod.example.com", "/video/1/a.ts", nil)
		return resp
	}
	resp := r()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	poHeader(t, resp, "X-Cache", "MISS")
	poHeader(t, resp, "Content-Type", "video/mp2t")
	poHeader(t, resp, "Content-Length", "11")
	poHeader(t, resp, "Accept-Ranges", "bytes")
	poHeader(t, resp, "Cache-Control", "public, max-age=60")
	poHeader(t, resp, "Via", "openvaas-edge")
	if etag := resp.Header.Get("ETag"); len(etag) < 3 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		t.Errorf("ETag = %q, want a quoted value", etag)
	}
	if resp.Header.Get("Last-Modified") == "" {
		t.Error("Last-Modified is missing")
	}
	if resp.Header.Get("X-Request-Id") == "" {
		t.Error("X-Request-Id is missing")
	}

	resp, body := e.Do(http.MethodGet, "vod.example.com", "/video/1/a.ts", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "HIT" || string(body) != "hello world" {
		t.Fatalf("second GET: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}

	resp, body = e.Do(http.MethodHead, "vod.example.com", "/video/1/a.ts", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("HEAD: status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	if len(body) != 0 {
		t.Errorf("HEAD body = %q, want empty", body)
	}
	poHeader(t, resp, "Content-Length", "11")

	// The object is in the disk cache (the legacy assertions
	// cache.count() == 1 and cache.bytes() == 11 have no in process
	// equivalent: the manager walks the directory and pushes the size).
	poWaitCacheBytes(t, e, 11, 5*time.Second)
}

// poTTLOrigin is the fake tenant origin of the TTL and self origin
// tests: switchable body and ETag, 304 on a matching If-None-Match,
// 404 for /missing.ts, 500 for /boom.ts, every request recorded.
type poTTLOrigin struct {
	mu      sync.Mutex
	body    string
	etag    string
	gone    bool
	records []poOriginHit
	srv     *httptest.Server
}

type poOriginHit struct {
	Method string
	URI    string
	Host   string
	INM    string
	Range  string
}

func (o *poTTLOrigin) set(body, etag string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.body, o.etag, o.gone = body, etag, false
}

// setGone models the origin object disappearing.
func (o *poTTLOrigin) setGone() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.gone = true
}

// getHits returns the GET requests (the HEAD probes of the size
// decision are ignored: they never carry a body).
func (o *poTTLOrigin) getHits() []poOriginHit {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []poOriginHit
	for _, r := range o.records {
		if r.Method == http.MethodGet {
			out = append(out, r)
		}
	}
	return out
}

func newPoTTLOrigin(t *testing.T) *poTTLOrigin {
	t.Helper()
	o := &poTTLOrigin{body: "", etag: ""}
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		o.records = append(o.records, poOriginHit{
			Method: r.Method,
			URI:    r.URL.RequestURI(),
			Host:   r.Host,
			INM:    r.Header.Get("If-None-Match"),
			Range:  r.Header.Get("Range"),
		})
		curBody, curETag, gone := o.body, o.etag, o.gone
		o.mu.Unlock()
		if gone {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/missing.ts" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/boom.ts" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", curETag)
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		if r.Header.Get("If-None-Match") == curETag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte(curBody))
	}))
	t.Cleanup(o.srv.Close)
	return o
}

// TestTTLExpiryAndRevalidationOpenresty is edge_test.go
// TestTTLExpiryAndRevalidation: a stale but unchanged object is
// revalidated (304), the revalidation pushes the expiry forward, a
// changed object is fetched again, and an object that disappeared at
// the origin is never served stale.
func TestTTLExpiryAndRevalidationOpenresty(t *testing.T) {
	t.Parallel()
	origin := newPoTTLOrigin(t)
	origin.set("v1", `"e1"`)
	d := dtSelfDomain("self.example.com", 2, origin.srv.URL) // TTL 2 s
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true // the fake origin listens on 127.0.0.1
	e := edgetest.Start(t, cfg, ctl)

	resp, body := e.Do(http.MethodGet, "self.example.com", "/a.ts", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "MISS" || string(body) != "v1" {
		t.Fatalf("first GET: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}
	resp, _ = e.Do(http.MethodGet, "self.example.com", "/a.ts", nil)
	poHeader(t, resp, "X-Cache", "HIT")

	// Stale but unchanged at the origin: conditional fetch, 304.
	time.Sleep(poTTLWait)
	resp, body = e.Do(http.MethodGet, "self.example.com", "/a.ts", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "REVALIDATED" || string(body) != "v1" {
		t.Fatalf("revalidation: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}

	// The revalidation pushed the expiry forward.
	resp, _ = e.Do(http.MethodGet, "self.example.com", "/a.ts", nil)
	poHeader(t, resp, "X-Cache", "HIT")

	// A stale entry whose object disappeared is not served. The legacy
	// engine dropped the entry from its index (cache.count() == 0); the
	// nginx zone entry stays but is expired forever, so the object
	// never comes back: the answer is 404 while the origin is gone and
	// the fresh content once it changed (serve_stale covers origin
	// failures, not 404s). The 404 revalidation does not refresh the
	// entry, so the changed fetch below reuses the same stale window.
	time.Sleep(poTTLWait)
	origin.setGone()
	resp, body = e.Do(http.MethodGet, "self.example.com", "/a.ts", nil)
	if resp.StatusCode != 404 || !strings.Contains(string(body), "object not found") {
		t.Fatalf("disappeared: status %d body %q, want 404", resp.StatusCode, body)
	}

	// Changed at the origin: fetched again.
	origin.set("version-two", `"e2"`)
	resp, body = e.Do(http.MethodGet, "self.example.com", "/a.ts", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "EXPIRED" || string(body) != "version-two" {
		origin.mu.Lock()
		t.Logf("origin records: %+v gone=%v", origin.records, origin.gone)
		origin.mu.Unlock()
		t.Fatalf("changed: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}
	poHeader(t, resp, "ETag", `"e2"`)
}

// TestRangeRequestsOpenresty is edge_test.go TestRangeRequests: every
// documented range form against a cached 1000 byte object, the whole
// object fetched once, suffix ranges on a cold object and the empty
// object edge case. The 416 bodies are nginx HTML pages (plan 5,
// cosmetic); the status codes and Content-Range values are unchanged.
func TestRangeRequestsOpenresty(t *testing.T) {
	t.Parallel()
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	body := strings.Repeat("0123456789", 100) // 1000 bytes
	e.Put("v/a.ts", body)

	cases := []struct {
		hdr    string
		status int
		crange string
		want   string
		clen   string
	}{
		{"bytes=0-99", 206, "bytes 0-99/1000", body[:100], "100"},
		{"bytes=-50", 206, "bytes 950-999/1000", body[950:], "50"},
		{"bytes=900-", 206, "bytes 900-999/1000", body[900:], "100"},
		{"bytes=500-2000", 206, "bytes 500-999/1000", body[500:], "500"},
		{"bytes=999-999", 206, "bytes 999-999/1000", body[999:], "1"},
		{"bytes=1000-2000", 416, "bytes */1000", "", ""},
		{"bytes=-0", 416, "bytes */1000", "", ""},
		{"bytes=abc", 200, "", body, "1000"},
		{"bytes=50-10", 200, "", body, "1000"},
		{"bytes=0-10,20-30", 200, "", body, "1000"},
		{"items=0-10", 200, "", body, "1000"},
	}
	for i, c := range cases {
		t.Run(fmt.Sprintf("%d_%s", i, c.hdr), func(t *testing.T) {
			resp, got := e.Do(http.MethodGet, "vod.example.com", "/v/a.ts", map[string]string{"Range": c.hdr})
			if resp.StatusCode != c.status {
				t.Fatalf("Range %q: status = %d, want %d (body %q)", c.hdr, resp.StatusCode, c.status, got)
			}
			// The first ranged request was a miss: the whole object was
			// fetched into the cache once and every slice since is cut
			// from there (the legacy gets() == 1).
			if i == 0 && resp.Header.Get("X-Cache") != "MISS" {
				t.Errorf("first ranged request: X-Cache %q, want MISS", resp.Header.Get("X-Cache"))
			}
			poHeader(t, resp, "Content-Range", c.crange)
			if c.clen != "" {
				poHeader(t, resp, "Content-Length", c.clen)
			}
			if c.want != "" && string(got) != c.want {
				t.Errorf("Range %q: body = %q, want %d bytes", c.hdr, got, len(c.want))
			}
		})
	}
	resp, _ := e.Do(http.MethodGet, "vod.example.com", "/v/a.ts", map[string]string{"Range": "bytes=0-9"})
	poHeader(t, resp, "X-Cache", "HIT")

	resp, hbody := e.Do(http.MethodHead, "vod.example.com", "/v/a.ts", map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != 206 {
		t.Fatalf("HEAD range: status %d", resp.StatusCode)
	}
	if len(hbody) != 0 {
		t.Errorf("HEAD range body = %q, want empty", hbody)
	}
	poHeader(t, resp, "Content-Length", "100")

	// Suffix range on a cold object.
	e.Put("v/b.ts", "abcdefghij")
	resp, got := e.Do(http.MethodGet, "vod.example.com", "/v/b.ts", map[string]string{"Range": "bytes=-4"})
	if resp.StatusCode != 206 || resp.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("cold suffix range: status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	poHeader(t, resp, "Content-Range", "bytes 6-9/10")
	if string(got) != "ghij" {
		t.Errorf("cold suffix range body = %q", got)
	}

	// A range against an empty object: the legacy engine answered 416
	// with Content-Range bytes */0; nginx's range filter declines the
	// unsatisfiable start==end==0 case and serves the (empty) whole
	// object instead (data plane spec 14: ranges on cached objects are
	// served by nginx from the full copy).
	e.Put("v/empty.ts", "")
	resp, got = e.Do(http.MethodGet, "vod.example.com", "/v/empty.ts", map[string]string{"Range": "bytes=0-0"})
	if resp.StatusCode != 200 || len(got) != 0 {
		t.Fatalf("empty object: status %d body %q, want an empty 200", resp.StatusCode, got)
	}
}

// TestConditionalRequestsOpenresty is edge_test.go
// TestConditionalRequests: If-None-Match in the exact, weak, star and
// list forms is answered 304 from the cache, a non matching validator
// gets the object, and none of it reaches the origin.
func TestConditionalRequestsOpenresty(t *testing.T) {
	t.Parallel()
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")
	resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts", nil)
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}

	inm := func(v string) (*http.Response, []byte) {
		t.Helper()
		return e.Do(http.MethodGet, "vod.example.com", "/a.ts", map[string]string{"If-None-Match": v})
	}
	resp, body := inm(etag)
	if resp.StatusCode != 304 || len(body) != 0 {
		t.Fatalf("If-None-Match: status %d body %q, want an empty 304", resp.StatusCode, body)
	}
	poHeader(t, resp, "ETag", etag)
	poHeader(t, resp, "X-Cache", "HIT")

	if resp, _ = inm(`W/` + etag); resp.StatusCode != 304 {
		t.Errorf("weak If-None-Match: status %d, want 304", resp.StatusCode)
	}
	if resp, _ = inm(`*`); resp.StatusCode != 304 {
		t.Errorf("star If-None-Match: status %d, want 304", resp.StatusCode)
	}
	if resp, _ = inm(`"other", ` + etag); resp.StatusCode != 304 {
		t.Errorf("list If-None-Match: status %d, want 304", resp.StatusCode)
	}
	resp, body = inm(`"other"`)
	if resp.StatusCode != 200 || string(body) != "hello" {
		t.Fatalf("non matching If-None-Match: status %d body %q", resp.StatusCode, body)
	}
	// Answered from the cache, like the legacy gets() == 1: no origin
	// fetch happened.
	poHeader(t, resp, "X-Cache", "HIT")
}

// TestDomainRoutingOpenresty is edge_test.go TestDomainRouting:
// unknown hosts, hosts with a port and port, mixed case hosts,
// disabled domains, the 405 of a wrong method, health and metrics
// bypassing domain routing.
func TestDomainRoutingOpenresty(t *testing.T) {
	t.Parallel()
	off := edgetest.OssDomain("off.example.com")
	off.Status = "Disabled"
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"), off,
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")

	if resp, _ := e.Do(http.MethodGet, "unknown.example.com", "/a.ts", nil); resp.StatusCode != 404 {
		t.Errorf("unknown host: status %d, want 404", resp.StatusCode)
	}
	if resp, _ := e.Do(http.MethodGet, "vod.example.com:8080", "/a.ts", nil); resp.StatusCode != 200 {
		t.Errorf("host with port: status %d, want 200", resp.StatusCode)
	}
	if resp, _ := e.Do(http.MethodGet, "VOD.Example.COM", "/a.ts", nil); resp.StatusCode != 200 {
		t.Errorf("mixed case host: status %d, want 200", resp.StatusCode)
	}
	if resp, body := e.Do(http.MethodGet, "off.example.com", "/a.ts", nil); resp.StatusCode != 403 || !strings.Contains(string(body), "domain disabled") {
		t.Errorf("disabled domain: status %d body %q, want 403", resp.StatusCode, body)
	}
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/missing.ts", nil); resp.StatusCode != 404 {
		t.Errorf("missing object: status %d, want 404", resp.StatusCode)
	}

	resp, _ := e.Do(http.MethodPost, "vod.example.com", "/a.ts", nil)
	if resp.StatusCode != 405 {
		t.Errorf("POST: status %d, want 405", resp.StatusCode)
	}
	poHeader(t, resp, "Allow", "GET, HEAD, OPTIONS")
	if resp, _ := e.Do(http.MethodPut, "unknown.example.com", "/a.ts", nil); resp.StatusCode != 405 {
		t.Errorf("PUT on unknown host: status %d, want 405", resp.StatusCode)
	}

	// Health and metrics bypass domain routing.
	resp, body := e.Do(http.MethodGet, "unknown.example.com", "/healthz", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"service":"edge"`) {
		t.Errorf("healthz: status %d body %q", resp.StatusCode, body)
	}
	resp, body = e.Do(http.MethodGet, "anything", "/metrics", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("metrics status %d", resp.StatusCode)
	}
	// Request accounting of the sequence above. Differences to the Go
	// edge, all visible in the metrics only:
	// - the missing object is a real cache lookup that went upstream
	//   and its answer is accounted (nginx reports MISS), so the
	//   lookups counter says miss 2, not 1;
	// - the 405 answer is an nginx HTML page (plan 5, cosmetic) and the
	//   method check precedes the domain lookup, so the 405 bytes are
	//   not accounted;
	// - the 404 body of 17 bytes travels chunked (nginx adds 11 bytes
	//   of chunked framing counted by body_bytes_sent), so the total is
	//   10 body bytes of the 200s plus 28 wire bytes: 38, not 46.
	for _, want := range []string{
		`# HELP openvaas_edge_cache_bytes `,
		`# HELP openvaas_edge_requests_total `,
		`# HELP openvaas_edge_bytes_total `,
		`# HELP openvaas_edge_cache_lookups_total `,
		`{domain="vod.example.com",status="200"} 2`,
		`{domain="vod.example.com",status="404"} 1`,
		`{result="hit"} 1`,
		`{result="miss"} 2`,
		`openvaas_edge_bytes_total{domain="vod.example.com"} 38`,
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics do not contain %q", want)
		}
	}
}

// TestCacheKeyAndTTLRulesOpenresty is edge_test.go
// TestCacheKeyAndTTLRules: the canonical query in the cache key with
// auth parameters removed, IgnoreQueryString, the suffix, path and all
// TTL rules, and paths that cannot escape the bucket.
func TestCacheKeyAndTTLRulesOpenresty(t *testing.T) {
	t.Parallel()
	iq := edgetest.OssDomain("iq.example.com")
	iq.IgnoreQueryString = true
	rules := edgetest.OssDomain("rules.example.com")
	rules.CacheExpired = []edge.CacheRule{
		{Type: "suffix", Content: ".TS", TTL: 10},
		{Type: "suffix", Content: "m3u8", TTL: 0},
		{Type: "path", Content: "/v/", TTL: 20},
		{Type: "all", TTL: 30},
	}
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"), iq, rules,
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("v/a.ts", "hello")
	e.Put("v/a.mp4", "hello")
	e.Put("a.ts", "hello")
	e.Put("x/a.mp4", "hello")
	e.Put("x/a.m3u8", "#EXTM3U")

	xcache := func(host, target string) string {
		t.Helper()
		resp, _ := e.Do(http.MethodGet, host, target, nil)
		return resp.Header.Get("X-Cache")
	}
	if got := xcache("vod.example.com", "/v/a.ts?b=2&a=1"); got != "MISS" {
		t.Errorf("first query order: X-Cache %q, want MISS", got)
	}
	if got := xcache("vod.example.com", "/v/a.ts?a=1&b=2"); got != "HIT" {
		t.Errorf("sorted query: X-Cache %q, want HIT", got)
	}
	if got := xcache("vod.example.com", "/v/a.ts?auth_key=abc&auth_path=%2Fx&a=1&b=2"); got != "HIT" {
		t.Errorf("auth parameters removed: X-Cache %q, want HIT", got)
	}
	if got := xcache("vod.example.com", "/v/a.ts?a=9&b=2"); got != "MISS" {
		t.Errorf("changed query: X-Cache %q, want MISS", got)
	}

	if got := xcache("iq.example.com", "/v/a.ts?a=1"); got != "MISS" {
		t.Errorf("ignore query string first: X-Cache %q, want MISS", got)
	}
	if got := xcache("iq.example.com", "/v/a.ts?a=2"); got != "HIT" {
		t.Errorf("ignore query string second: X-Cache %q, want HIT", got)
	}

	cacheControl := func(host, target string) string {
		t.Helper()
		resp, _ := e.Do(http.MethodGet, host, target, nil)
		return resp.Header.Get("Cache-Control")
	}
	if got := cacheControl("rules.example.com", "/a.ts"); got != "public, max-age=10" {
		t.Errorf("suffix rule (case insensitive): Cache-Control %q", got)
	}
	if got := cacheControl("rules.example.com", "/v/a.mp4"); got != "public, max-age=20" {
		t.Errorf("path rule: Cache-Control %q", got)
	}
	if got := cacheControl("rules.example.com", "/x/a.mp4"); got != "public, max-age=30" {
		t.Errorf("all rule: Cache-Control %q", got)
	}
	if got := xcache("rules.example.com", "/x/a.m3u8"); got != "BYPASS" {
		t.Errorf("TTL 0 rule: X-Cache %q, want BYPASS", got)
	}

	// Path traversal cannot escape the bucket. nginx rejects the
	// request line with 400 when the dot segments would leave the root,
	// otherwise the key resolves inside the bucket and misses (the
	// legacy engine answered 404; TestDataplaneTraversal accepts both).
	resp, _ := e.Do(http.MethodGet, "vod.example.com", "/v/../../etc/passwd", nil)
	if resp.StatusCode != 400 && resp.StatusCode != 404 {
		t.Errorf("traversal: status %d, want 400 or 404", resp.StatusCode)
	}
	if resp, body := e.Do(http.MethodGet, "vod.example.com", "/", nil); resp.StatusCode != 404 || !strings.Contains(string(body), "object not found") {
		t.Errorf("empty key: status %d body %q, want 404", resp.StatusCode, body)
	}
}

// TestBypassAndLargeObjectsOpenresty is edge_test.go
// TestBypassAndLargeObjects: a TTL 0 domain never caches, objects over
// cache.max_object_bytes stream through with their client range, and
// small objects of the same domain are still cached.
func TestBypassAndLargeObjectsOpenresty(t *testing.T) {
	t.Parallel()
	nocache := edgetest.OssDomain("nocache.example.com")
	nocache.CacheExpired = []edge.CacheRule{{Type: "all", TTL: 0}}
	big := edgetest.OssDomain("big.example.com")
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{nocache, big}})
	cfg := edge.Config{}
	cfg.Cache.MaxObjectBytes = 10
	cfg.Cache.SizeInterval = 200 * time.Millisecond
	e := edgetest.Start(t, cfg, ctl)
	e.Put("a.ts", "0123456789")
	e.Put("big.ts", strings.Repeat("x", 20))

	for i := 0; i < 2; i++ {
		resp, _ := e.Do(http.MethodGet, "nocache.example.com", "/a.ts", nil)
		if got := resp.Header.Get("X-Cache"); got != "BYPASS" {
			t.Errorf("nocache GET %d: X-Cache %q, want BYPASS", i, got)
		}
	}

	resp, _ := e.Do(http.MethodGet, "big.example.com", "/big.ts", nil)
	poHeader(t, resp, "X-Cache", "BYPASS")
	resp, got := e.Do(http.MethodGet, "big.example.com", "/big.ts", map[string]string{"Range": "bytes=0-4"})
	if resp.StatusCode != 206 || resp.Header.Get("X-Cache") != "BYPASS" {
		t.Fatalf("big ranged: status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	poHeader(t, resp, "Content-Range", "bytes 0-4/20")
	if string(got) != "xxxxx" {
		t.Errorf("big ranged body = %q", got)
	}
	resp, got = e.Do(http.MethodGet, "big.example.com", "/big.ts", map[string]string{"Range": "bytes=-3"})
	if resp.StatusCode != 206 {
		t.Fatalf("big suffix range: status %d", resp.StatusCode)
	}
	poHeader(t, resp, "Content-Range", "bytes 17-19/20")
	if string(got) != "xxx" {
		t.Errorf("big suffix range body = %q", got)
	}
	if resp, _ = e.Do(http.MethodGet, "big.example.com", "/big.ts", map[string]string{"Range": "bytes=50-60"}); resp.StatusCode != 416 {
		t.Errorf("big out of range: status %d, want 416", resp.StatusCode)
	}

	// Small objects of the same domain are still cached.
	resp, _ = e.Do(http.MethodGet, "big.example.com", "/a.ts", nil)
	poHeader(t, resp, "X-Cache", "MISS")
	resp, _ = e.Do(http.MethodGet, "big.example.com", "/a.ts", nil)
	poHeader(t, resp, "X-Cache", "HIT")
	// The cached object is on disk (the legacy cache.count() == 1 has
	// no in process equivalent).
	poWaitCacheBytes(t, e, 10, 5*time.Second)
}

// TestSingleflightCollapsesMissesOpenresty is edge_test.go
// TestSingleflightCollapsesMisses: 24 concurrent cold GETs produce one
// origin read and 24 identical answers. The waiting requests report
// HIT (D7 of the plan: nginx proxy_cache_lock replaces the in process
// single flight, whose waiters reported MISS), and the origin reads
// the body once (the HEAD probes the size decision issues are
// separate and never carry a body).
func TestSingleflightCollapsesMissesOpenresty(t *testing.T) {
	t.Parallel()
	var (
		mu   sync.Mutex
		gets int
	)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			mu.Lock()
			gets++
			mu.Unlock()
		}
		time.Sleep(80 * time.Millisecond)
		w.Header().Set("Content-Type", "video/mp2t")
		_, _ = w.Write([]byte("segment"))
	}))
	defer origin.Close()
	d := dtSelfDomain("self.example.com", 60, origin.URL)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true // the fake origin listens on 127.0.0.1
	e := edgetest.Start(t, cfg, ctl)

	const n = 24
	type result struct {
		status int
		xcache string
		body   string
		err    error
	}
	results := make([]result, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req, err := http.NewRequest(http.MethodGet, e.BaseURL()+"/v/a.ts", nil)
			if err != nil {
				results[i].err = err
				return
			}
			req.Host = "self.example.com"
			resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
			if err != nil {
				results[i].err = err
				return
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			results[i] = result{status: resp.StatusCode, xcache: resp.Header.Get("X-Cache"), body: string(body), err: err}
		}(i)
	}
	wg.Wait()
	misses := 0
	for i, res := range results {
		if res.err != nil {
			t.Fatalf("request %d failed: %v", i, res.err)
		}
		if res.status != 200 || res.body != "segment" {
			t.Errorf("request %d: status %d body %q", i, res.status, res.body)
		}
		if res.xcache == "MISS" {
			misses++
		} else if res.xcache != "HIT" {
			t.Errorf("request %d: X-Cache %q, want HIT or MISS", i, res.xcache)
		}
	}
	if misses != 1 {
		t.Errorf("X-Cache MISS count = %d, want exactly 1 (the fill), got HIT for the waiters", misses)
	}
	mu.Lock()
	defer mu.Unlock()
	if gets != 1 {
		t.Errorf("the origin served %d GETs, want 1", gets)
	}
}

// TestLRUEvictionOpenresty is edge_test.go TestLRUEviction, reduced to
// the invariant the brief asks for: after more than cache.max_bytes is
// fetched, the cache size reported by /healthz settles at max_bytes or
// below (plus nginx's allowed overshoot). Skipped in -short because it
// waits for the nginx cache manager.
//
// Tolerance: max_bytes + 64 KiB. nginx evicts whole entries until its
// accounted size (each file rounded up to file system blocks) fits
// max_size, so the settled on-disk size is below max_bytes; the margin
// covers the block rounding of the last entry and the directory walk
// of the manager racing the last unlink of the eviction.
func TestLRUEvictionOpenresty(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the nginx cache manager")
	}
	t.Parallel()
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	cfg := edge.Config{}
	cfg.Cache.MaxBytes = 1 << 20 // 1 MiB
	cfg.Cache.SizeInterval = 200 * time.Millisecond
	e := edgetest.Start(t, cfg, ctl)

	const objects = 12
	body := strings.Repeat("x", 100<<10) // 100 KiB each, 1.2 MiB in total
	for i := 0; i < objects; i++ {
		e.Put(fmt.Sprintf("lru/%d.ts", i), body)
	}
	for i := 0; i < objects; i++ {
		resp, got := e.Do(http.MethodGet, "vod.example.com", fmt.Sprintf("/lru/%d.ts", i), nil)
		if resp.StatusCode != 200 || string(got) != body {
			t.Fatalf("GET %d: status %d len %d", i, resp.StatusCode, len(got))
		}
	}

	// The legacy test asserted the in process size after every fetch;
	// nginx evicts asynchronously, so the size is polled until the
	// cache manager has brought it back under the budget.
	limit := int64(1<<20) + 64<<10
	deadline := time.Now().Add(20 * time.Second)
	var size int64
	for {
		resp, hbody := e.Get("anything", "/healthz")
		var h struct {
			CacheBytes int64 `json:"cache_bytes"`
		}
		_ = json.Unmarshal(hbody, &h)
		size = h.CacheBytes
		if resp.StatusCode == 200 && size <= limit {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cache holds %d bytes after 20s, want at most %d (%d bytes max + overshoot)", size, limit, int64(1<<20))
		}
		time.Sleep(250 * time.Millisecond)
	}
	if size > int64(objects)*(100<<10) {
		t.Errorf("cache holds %d bytes, more than the %d written: no eviction happened", size, objects*(100<<10))
	}

	// The cache keeps serving after the eviction.
	resp, got := e.Do(http.MethodGet, "vod.example.com", "/lru/0.ts", nil)
	if resp.StatusCode != 200 || string(got) != body {
		t.Errorf("after eviction: status %d len %d", resp.StatusCode, len(got))
	}
}

// TestCacheIndexRebuildOpenresty is edge_test.go TestCacheIndexRebuild:
// a restart on the same directories serves the cached objects again
// without the control plane, and a corrupted cache file is rebuilt
// from the origin instead of served. The legacy test truncated one
// entry's data file and asserted the other entry survived; nginx cache
// files cannot be mapped to keys from the test, so every cache file is
// truncated and every entry must be rebuilt.
func TestCacheIndexRebuildOpenresty(t *testing.T) {
	t.Parallel()
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")
	e.Put("b.ts", "world")
	resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts?x=1", nil)
	poHeader(t, resp, "X-Cache", "MISS")
	resp, _ = e.Do(http.MethodGet, "vod.example.com", "/b.ts", nil)
	poHeader(t, resp, "X-Cache", "MISS")

	// Restart on the same directories without talking to the control
	// plane: the persisted domains and the nginx cache survive.
	cfg := e.Config()
	dirs := e.Dirs()
	e.Stop()
	cfg.ControlPlane.Endpoint = "http://127.0.0.1:1" // closed port
	e2 := edgetest.StartAt(t, cfg, nil, dirs)
	resp, body := poGetUntil(t, e2, "vod.example.com", "/a.ts?x=1", 200, 15*time.Second)
	if resp.Header.Get("X-Cache") != "HIT" || string(body) != "hello" {
		t.Fatalf("restart /a.ts?x=1: X-Cache %q body %q, want HIT hello", resp.Header.Get("X-Cache"), body)
	}
	resp, body = poGetUntil(t, e2, "vod.example.com", "/b.ts", 200, 15*time.Second)
	if resp.Header.Get("X-Cache") != "HIT" || string(body) != "world" {
		t.Fatalf("restart /b.ts: X-Cache %q body %q, want HIT world", resp.Header.Get("X-Cache"), body)
	}

	// A corrupted cache file invalidates the entry: every cache file is
	// truncated and every object must come back as a MISS fetch.
	err := filepath.WalkDir(dirs.Cache, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return os.Truncate(p, 2)
	})
	if err != nil {
		t.Fatal(err)
	}
	e2.Stop()
	e3 := edgetest.StartAt(t, cfg, nil, dirs)
	resp, body = poGetUntil(t, e3, "vod.example.com", "/b.ts", 200, 15*time.Second)
	if resp.Header.Get("X-Cache") != "MISS" || string(body) != "world" {
		t.Fatalf("corrupted /b.ts: X-Cache %q body %q, want a MISS refetch", resp.Header.Get("X-Cache"), body)
	}
	resp, body = poGetUntil(t, e3, "vod.example.com", "/a.ts?x=1", 200, 15*time.Second)
	if resp.Header.Get("X-Cache") != "MISS" || string(body) != "hello" {
		t.Fatalf("corrupted /a.ts?x=1: X-Cache %q body %q, want a MISS refetch", resp.Header.Get("X-Cache"), body)
	}
}

// TestSelfOriginOpenresty is edge_test.go TestSelfOrigin: the self
// origin sees the raw path with its query (auth parameters included
// when URL auth is off), no client validators and the origin host; the
// entry is revalidated and refreshed through the origin's ETag; a
// missing object is 404, an origin error is 502, and a conditional
// client request is answered by the edge.
func TestSelfOriginOpenresty(t *testing.T) {
	t.Parallel()
	origin := newPoTTLOrigin(t)
	origin.set("first", `"e1"`)
	d := dtSelfDomain("self.example.com", 2, origin.srv.URL) // TTL 2 s
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true // the fake origin listens on 127.0.0.1
	e := edgetest.Start(t, cfg, ctl)
	originHost := strings.TrimPrefix(strings.TrimPrefix(origin.srv.URL, "http://"), "https://")

	resp, body := e.Do(http.MethodGet, "self.example.com", "/v/a.ts?x=1&auth_key=z", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "MISS" || string(body) != "first" {
		t.Fatalf("first GET: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}
	poHeader(t, resp, "ETag", `"e1"`)
	resp, _ = e.Do(http.MethodGet, "self.example.com", "/v/a.ts?x=1&auth_key=other", nil)
	poHeader(t, resp, "X-Cache", "HIT")

	// The origin saw one GET with the raw path and query, no client
	// validator, no range and its own host (the HEAD of the size probe
	// is ignored; it never carries a body).
	gets := origin.getHits()
	if len(gets) != 1 {
		t.Fatalf("the origin saw %d GETs, want 1: %+v", len(gets), gets)
	}
	if gets[0].URI != "/v/a.ts?x=1&auth_key=z" || gets[0].INM != "" || gets[0].Range != "" || gets[0].Host != originHost {
		t.Errorf("origin record = %+v, want GET /v/a.ts?x=1&auth_key=z inm= range= host %s", gets[0], originHost)
	}

	// Stale: revalidated against the stored ETag.
	time.Sleep(poTTLWait)
	resp, body = e.Do(http.MethodGet, "self.example.com", "/v/a.ts?x=1", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "REVALIDATED" || string(body) != "first" {
		t.Fatalf("revalidation: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}

	// Changed at the origin: fetched again with the old ETag.
	origin.set("second", `"e2"`)
	time.Sleep(poTTLWait)
	resp, body = e.Do(http.MethodGet, "self.example.com", "/v/a.ts?x=1", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "EXPIRED" || string(body) != "second" {
		t.Fatalf("changed: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}
	poHeader(t, resp, "ETag", `"e2"`)
	gets = origin.getHits()
	last := gets[len(gets)-1]
	if last.INM != `"e1"` { // stale entry revalidated against the old ETag
		t.Errorf("last origin If-None-Match = %q, want \"e1\"", last.INM)
	}

	if resp, _ = e.Do(http.MethodGet, "self.example.com", "/missing.ts", nil); resp.StatusCode != 404 {
		t.Errorf("missing: status %d, want 404", resp.StatusCode)
	}
	if resp, _ = e.Do(http.MethodGet, "self.example.com", "/boom.ts", nil); resp.StatusCode != 502 {
		t.Errorf("boom: status %d, want 502", resp.StatusCode)
	}

	// A conditional client request is answered by the edge.
	resp, _ = e.Do(http.MethodGet, "self.example.com", "/v/a.ts?x=1", map[string]string{"If-None-Match": `"e2"`})
	if resp.StatusCode != 304 {
		t.Errorf("conditional client: status %d, want 304", resp.StatusCode)
	}
}

// TestCORSAndResponseHeadersOpenresty is edge_test.go
// TestCORSAndResponseHeaders: the CORS headers and the custom response
// headers of a domain, OPTIONS, and a plain domain without any of it.
func TestCORSAndResponseHeadersOpenresty(t *testing.T) {
	t.Parallel()
	d := edgetest.OssDomain("vod.example.com")
	d.Cors = true
	d.ResponseHeaders = map[string]string{"X-Foo": "bar", "Content-Type": "text/plain"}
	plain := edgetest.OssDomain("plain.example.com")
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d, plain}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")

	resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	poHeader(t, resp, "Access-Control-Allow-Origin", "*")
	poHeader(t, resp, "Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	poHeader(t, resp, "Access-Control-Expose-Headers", "ETag, Content-Length, Content-Range, X-Cache, X-Request-Id")
	poHeader(t, resp, "X-Foo", "bar")
	poHeader(t, resp, "Content-Type", "text/plain")

	resp, body := e.Do(http.MethodOptions, "vod.example.com", "/a.ts", nil)
	if resp.StatusCode != 204 || len(body) != 0 {
		t.Fatalf("OPTIONS: status %d body %q, want an empty 204", resp.StatusCode, body)
	}
	poHeader(t, resp, "Access-Control-Allow-Origin", "*")

	resp, _ = e.Do(http.MethodGet, "plain.example.com", "/a.ts", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("plain status %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("plain Access-Control-Allow-Origin = %q, want none", got)
	}
	if got := resp.Header.Get("X-Foo"); got != "" {
		t.Errorf("plain X-Foo = %q, want none", got)
	}
	if resp, _ = e.Do(http.MethodOptions, "plain.example.com", "/a.ts", nil); resp.StatusCode != 204 {
		t.Errorf("plain OPTIONS: status %d, want 204", resp.StatusCode)
	}
}

// TestAccessLogOpenresty is edge_test.go TestAccessLog: one JSON
// object per line with the documented fields, the query never logged,
// the referer reduced, and the numbers as JSON numbers. The harness
// probes /healthz during the start, so the two requests are found by
// their path instead of their line number, and client_ip is the loopback
// peer (the legacy test forced RemoteAddr 203.0.113.7; the X-Forwarded-For
// policy is covered by TestDataplaneAccessLog).
func TestAccessLogOpenresty(t *testing.T) {
	t.Parallel()
	logFile := filepath.Join(t.TempDir(), "access.log")
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	cfg := edge.Config{}
	cfg.Log.AccessLog = logFile
	e := edgetest.Start(t, cfg, ctl)
	e.Put("a.ts", "hello")
	e.Do(http.MethodGet, "vod.example.com", "/a.ts?x=1", nil)
	e.Do(http.MethodGet, "vod.example.com", "/a.ts?x=1&auth_key=private-signature", map[string]string{
		"User-Agent": "test-agent",
		"Referer":    "http://ref.example.com/p?playauth=private-token",
		"Range":      "bytes=0-2",
	})

	// The access log is flushed once a second.
	deadline := time.Now().Add(8 * time.Second)
	var hits []string
	for {
		hits = nil
		for _, line := range e.LogLines() {
			if strings.Contains(line, `"path":"/a.ts"`) {
				hits = append(hits, line)
			}
		}
		if len(hits) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("access log never held both /a.ts lines: %v", e.LogLines())
		}
		time.Sleep(100 * time.Millisecond)
	}
	raw, _ := os.ReadFile(logFile)
	if strings.Contains(string(raw), "private-") {
		t.Errorf("access log leaked credentials: %s", raw)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(hits[1]), &rec); err != nil {
		t.Fatalf("access log is not one JSON object: %v (%q)", err, hits[1])
	}
	if rec["domain"] != "vod.example.com" {
		t.Errorf("domain = %v", rec["domain"])
	}
	if rec["method"] != "GET" {
		t.Errorf("method = %v", rec["method"])
	}
	if rec["path"] != "/a.ts" {
		t.Errorf("path = %v", rec["path"])
	}
	if rec["query"] != "" {
		t.Errorf("query = %v, want always empty", rec["query"])
	}
	if rec["status"] != float64(206) {
		t.Errorf("status = %v, want 206", rec["status"])
	}
	if rec["bytes"] != float64(3) {
		t.Errorf("bytes = %v, want 3", rec["bytes"])
	}
	if rec["cache"] != "HIT" {
		t.Errorf("cache = %v, want HIT", rec["cache"])
	}
	if rec["client_ip"] != "127.0.0.1" {
		t.Errorf("client_ip = %v, want the loopback peer", rec["client_ip"])
	}
	if rec["user_agent"] != "test-agent" {
		t.Errorf("user_agent = %v", rec["user_agent"])
	}
	if rec["referer"] != "http://ref.example.com/p" {
		t.Errorf("referer = %v, want scheme, host and path only", rec["referer"])
	}
	if rec["range"] != "bytes=0-2" {
		t.Errorf("range = %v", rec["range"])
	}
	for _, k := range []string{"time", "request_id", "duration_ms"} {
		if rec[k] == nil || rec[k] == "" {
			t.Errorf("access log field %q is missing", k)
		}
	}
}
