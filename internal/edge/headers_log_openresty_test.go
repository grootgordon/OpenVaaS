package edge_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// The O3 table test: it pins the complete response header set and the
// complete decoded access log record of one object on a CORS domain with
// custom response headers (one overriding Content-Type, one X-Cache, one
// Cache-Control), URL auth and a Referer white list, across every cache
// status the edge answers with: MISS, HIT, BYPASS (TTL 0), EXPIRED,
// REVALIDATED and STALE. Date, X-Request-Id, ETag and Last-Modified are
// checked for presence and shape instead of exact values. This table is
// the contract of the header filter and the log phase: written first
// from the current behavior, then the optimization is written against it.

// o3LogRecord is one access log line with every documented field (the
// log format of nginx.conf.tmpl, 02-SPEC-DATAPLANE 8).
type o3LogRecord struct {
	Time       string  `json:"time"`
	RequestID  string  `json:"request_id"`
	Domain     string  `json:"domain"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Query      string  `json:"query"`
	Status     int     `json:"status"`
	Bytes      int64   `json:"bytes"`
	Cache      string  `json:"cache"`
	DurationMs float64 `json:"duration_ms"`
	ClientIP   string  `json:"client_ip"`
	UserAgent  string  `json:"user_agent"`
	Referer    string  `json:"referer"`
	Range      string  `json:"range"`
}

// o3LogKeys is the exact field set of a log line.
var o3LogKeys = []string{
	"time", "request_id", "domain", "method", "path", "query", "status",
	"bytes", "cache", "duration_ms", "client_ip", "user_agent", "referer",
	"range",
}

// o3Referer is sent on every request and must pass the white list; its
// query carries a token the log must drop.
const o3Referer = "https://cdn.ref.example.com/watch?playauth=private-token"

// o3Case is one row of the table: one answer of the object. Every answer
// carries Accept-Ranges exactly once: the origin's own line is hidden in
// the nginx template (proxy_hide_header) and headers.lua writes the single
// one. Writing that header from Lua alone left the origin's line in
// place on answers served from a cache file ("bytes").
type o3Case struct {
	name            string
	host            string
	path            string
	target          string
	wantBody        string
	wantCacheCtl    string
	wantLogCache    string
	wantAcceptRange string
}

// o3PinnedHeaders is the header set every case must carry exactly (the
// values the header filter computes, custom overrides included).
// Cache-Control and Accept-Ranges are replaced per case.
func o3PinnedHeaders(cacheControl, acceptRanges string) map[string]string {
	return map[string]string{
		"Access-Control-Allow-Origin":   "*",
		"Access-Control-Allow-Methods":  "GET, HEAD, OPTIONS",
		"Access-Control-Expose-Headers": "ETag, Content-Length, Content-Range, X-Cache, X-Request-Id",
		"Accept-Ranges":                 acceptRanges,
		"Cache-Control":                 cacheControl,
		"Connection":                    "keep-alive",
		"Content-Type":                  "text/plain",
		"Via":                           "openvaas-edge",
		"X-Cache":                       "custom-xcache",
		"X-Content-Type-Options":        "nosniff",
	}
}

// o3CheckHeaders asserts the complete header set of one answer: every
// pinned value, nothing else (Date, X-Request-Id, ETag and Last-Modified
// are shape checked instead, Content-Length is asserted through
// resp.ContentLength), no chunking, the exact length.
func o3CheckHeaders(t *testing.T, step string, resp *http.Response, body []byte, cacheControl, acceptRanges string) {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: status %d, want 200 (body %q)", step, resp.StatusCode, body)
	}
	if resp.ContentLength != int64(len(body)) {
		t.Errorf("%s: ContentLength = %d, want %d", step, resp.ContentLength, len(body))
	}
	if len(resp.TransferEncoding) != 0 {
		t.Errorf("%s: TransferEncoding %v, want none", step, resp.TransferEncoding)
	}
	got := map[string]string{}
	for k, v := range resp.Header {
		got[k] = strings.Join(v, ", ")
	}
	delete(got, "Content-Length")
	for _, shape := range []string{"Date", "X-Request-Id", "Etag", "Last-Modified"} {
		v, ok := got[shape]
		if !ok || v == "" {
			t.Errorf("%s: %s missing, want present: %v", step, shape, got)
		}
		delete(got, shape)
	}
	if et := resp.Header.Get("Etag"); !strings.HasPrefix(et, `"`) || !strings.HasSuffix(et, `"`) {
		t.Errorf("%s: Etag = %q, want a quoted validator", step, et)
	}
	for _, stamp := range []string{"Date", "Last-Modified"} {
		if v := resp.Header.Get(stamp); v != "" && !strings.HasSuffix(v, "GMT") {
			t.Errorf("%s: %s = %q, want an HTTP date", step, stamp, v)
		}
	}
	if id := resp.Header.Get("X-Request-Id"); id == "" {
		t.Errorf("%s: X-Request-Id empty", step)
	}
	want := o3PinnedHeaders(cacheControl, acceptRanges)
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s = %q, want %q", step, k, got[k], v)
		}
		delete(got, k)
	}
	for k, v := range got {
		t.Errorf("%s: unexpected header %s = %q", step, k, v)
	}
}

// o3Fetch issues one authenticated GET with the white listed referer and
// asserts its headers.
func o3Fetch(t *testing.T, e *edgetest.Edge, c o3Case) []byte {
	t.Helper()
	resp, body := e.Get(c.host, c.target, map[string]string{
		"Referer":    o3Referer,
		"User-Agent": "o3-agent/1",
	})
	o3CheckHeaders(t, c.name, resp, body, c.wantCacheCtl, c.wantAcceptRange)
	return body
}

// TestHeadersAndLogAcrossCacheStates runs the table: the six answers of
// the same objects (plus the fill of the stale domain) and the complete
// access log record of every one of them, in request order.
func TestHeadersAndLogAcrossCacheStates(t *testing.T) {
	t.Parallel()
	logFile := filepath.Join(t.TempDir(), "access.log")
	origin := newPoTTLOrigin(t)
	origin.set("seg-three", `"es3"`)

	features := func(d edge.Domain) edge.Domain {
		d.Cors = true
		d.ResponseHeaders = map[string]string{
			"Content-Type":  "text/plain",
			"X-Cache":       "custom-xcache",
			"Cache-Control": "custom-cc-that-the-guards-replace",
		}
		d.UrlAuth = edge.URLAuth{Enabled: true, Type: "a", Key: dtPlayKey, Timeout: 3600}
		d.Referer = edge.RefererRule{WhiteList: []string{"*.ref.example.com"}}
		return d
	}
	d1 := features(dtDomain("hdr.example.com", 2))        // TTL 2 s: expiry cases
	d2 := features(dtDomain("hdr-bypass.example.com", 0)) // TTL 0: bypass
	d3 := features(dtSelfDomain("hdr-stale.example.com", 2, origin.srv.URL))
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d1, d2, d3}})
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true // the fake origin listens on 127.0.0.1
	cfg.Log.AccessLog = logFile
	e := edgetest.Start(t, cfg, ctl)

	e.Put("seg-1.ts", "seg-one-v1")
	e.Put("seg-2.ts", "seg-two")

	// The objects are not playlists, so the signature covers the request
	// path itself and no auth_path parameter is sent (auth_path scopes
	// playlist requests only, urlauth.within_scope).
	ts := time.Now().Unix()
	key1 := dtAuthKeyFor("a", "/seg-1.ts", ts)
	key2 := dtAuthKeyFor("a", "/seg-2.ts", ts)
	key3 := dtAuthKeyFor("a", "/seg-3.ts", ts)
	q1 := "/seg-1.ts?auth_key=" + key1
	q2 := "/seg-2.ts?auth_key=" + key2
	q3 := "/seg-3.ts?auth_key=" + key3

	// The expected access log record of one request; the log assertions
	// run after all requests, against the flushed lines in order.
	var wantLog []o3LogRecord
	expect := func(c o3Case) {
		wantLog = append(wantLog, o3LogRecord{
			Domain: c.host, Method: "GET", Path: c.path,
			Query: "", Status: 200, Bytes: int64(len(c.wantBody)),
			Cache: c.wantLogCache, ClientIP: "127.0.0.1", UserAgent: "o3-agent/1",
			Referer: "https://cdn.ref.example.com/watch", Range: "",
		})
	}

	cases := []o3Case{
		{name: "MISS", host: "hdr.example.com", path: "/seg-1.ts", target: q1,
			wantBody: "seg-one-v1", wantCacheCtl: "private, no-store", wantLogCache: "MISS",
			wantAcceptRange: "bytes"},
		{name: "HIT", host: "hdr.example.com", path: "/seg-1.ts", target: q1,
			wantBody: "seg-one-v1", wantCacheCtl: "private, no-store", wantLogCache: "HIT",
			wantAcceptRange: "bytes"},
		{name: "BYPASS", host: "hdr-bypass.example.com", path: "/seg-2.ts", target: q2,
			wantBody: "seg-two", wantCacheCtl: "private, no-store", wantLogCache: "BYPASS",
			wantAcceptRange: "bytes"},
	}
	for _, c := range cases {
		body := o3Fetch(t, e, c)
		if string(body) != c.wantBody {
			t.Fatalf("%s: body = %q, want %q", c.name, body, c.wantBody)
		}
		expect(c)
	}

	// EXPIRED: the entry expired and the object changed at the origin,
	// so the revalidation fetch is a 200 with new content.
	time.Sleep(poTTLWait)
	e.Put("seg-1.ts", "seg-one-v2-extended")
	expired := o3Case{name: "EXPIRED", host: "hdr.example.com", path: "/seg-1.ts", target: q1,
		wantBody: "seg-one-v2-extended", wantCacheCtl: "private, no-store", wantLogCache: "EXPIRED",
		wantAcceptRange: "bytes"}
	if body := o3Fetch(t, e, expired); string(body) != expired.wantBody {
		t.Fatalf("EXPIRED: body = %q, want %q", body, expired.wantBody)
	}
	expect(expired)

	// REVALIDATED: the entry expired again, the object is unchanged, the
	// origin confirms with 304 and the cached answer is served.
	time.Sleep(poTTLWait)
	revalidated := o3Case{name: "REVALIDATED", host: "hdr.example.com", path: "/seg-1.ts", target: q1,
		wantBody: "seg-one-v2-extended", wantCacheCtl: "private, no-store", wantLogCache: "REVALIDATED",
		wantAcceptRange: "bytes"}
	if body := o3Fetch(t, e, revalidated); string(body) != revalidated.wantBody {
		t.Fatalf("REVALIDATED: body = %q, want %q", body, revalidated.wantBody)
	}
	expect(revalidated)

	// STALE: fill the self origin domain first, then kill the origin and
	// let the entry expire: the answer comes from the stale cache entry.
	fill := o3Case{name: "STALE-fill", host: "hdr-stale.example.com", path: "/seg-3.ts", target: q3,
		wantBody: "seg-three", wantCacheCtl: "private, no-store", wantLogCache: "MISS",
		wantAcceptRange: "bytes"}
	if body := o3Fetch(t, e, fill); string(body) != fill.wantBody {
		t.Fatalf("stale fill: body = %q, want %q", body, fill.wantBody)
	}
	expect(fill)
	origin.srv.Close()
	time.Sleep(poTTLWait)
	stale := o3Case{name: "STALE", host: "hdr-stale.example.com", path: "/seg-3.ts", target: q3,
		wantBody: "seg-three", wantCacheCtl: "no-store", wantLogCache: "STALE",
		wantAcceptRange: "bytes"}
	if body := o3Fetch(t, e, stale); string(body) != stale.wantBody {
		t.Fatalf("STALE: body = %q, want %q", body, stale.wantBody)
	}
	expect(stale)

	// The access log of every request above, flushed once a second.
	deadline := time.Now().Add(12 * time.Second)
	var recs []o3LogRecord
	var rawMaps []map[string]any
	for {
		recs = nil
		rawMaps = nil
		for _, line := range e.LogLines() {
			var m map[string]any
			if json.Unmarshal([]byte(line), &m) != nil {
				continue
			}
			p, _ := m["path"].(string)
			if p == "/seg-1.ts" || p == "/seg-2.ts" || p == "/seg-3.ts" {
				var r o3LogRecord
				if err := json.Unmarshal([]byte(line), &r); err != nil {
					t.Fatalf("log line is not one JSON object: %v (%s)", err, line)
				}
				recs = append(recs, r)
				rawMaps = append(rawMaps, m)
			}
		}
		if len(recs) >= len(wantLog) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("access log never held %d object lines (has %d): %v", len(wantLog), len(recs), e.LogLines())
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(recs) != len(wantLog) {
		t.Fatalf("got %d object log lines, want exactly %d", len(recs), len(wantLog))
	}
	for i, want := range wantLog {
		got, m := recs[i], rawMaps[i]
		step := want.Cache
		if want.Domain != got.Domain || want.Method != got.Method || want.Status != got.Status {
			t.Errorf("log %d (%s): domain/method/status = %s/%s/%d, want %s/%s/%d",
				i, step, got.Domain, got.Method, got.Status, want.Domain, want.Method, want.Status)
		}
		if got.Path != want.Path || got.Query != "" {
			t.Errorf("log %d (%s): path = %q query = %q, want %q with an empty query",
				i, step, got.Path, got.Query, want.Path)
		}
		if got.Cache != want.Cache {
			t.Errorf("log %d (%s): cache = %q, want %q", i, step, got.Cache, want.Cache)
		}
		if got.Bytes != want.Bytes {
			t.Errorf("log %d (%s): bytes = %d, want %d", i, step, got.Bytes, want.Bytes)
		}
		if got.ClientIP != "127.0.0.1" {
			t.Errorf("log %d (%s): client_ip = %q, want the loopback peer", i, step, got.ClientIP)
		}
		if got.UserAgent != "o3-agent/1" {
			t.Errorf("log %d (%s): user_agent = %q", i, step, got.UserAgent)
		}
		if got.Referer != "https://cdn.ref.example.com/watch" {
			t.Errorf("log %d (%s): referer = %q, want scheme, host and path only", i, step, got.Referer)
		}
		if got.Range != "" {
			t.Errorf("log %d (%s): range = %q, want empty", i, step, got.Range)
		}
		if got.RequestID == "" || got.Time == "" {
			t.Errorf("log %d (%s): request_id/time = %q/%q, want non empty", i, step, got.RequestID, got.Time)
		}
		if got.DurationMs < 0 {
			t.Errorf("log %d (%s): duration_ms = %v", i, step, got.DurationMs)
		}
		if len(m) != len(o3LogKeys) {
			t.Errorf("log %d (%s): the line has %d fields (%v), want exactly the %d documented ones",
				i, step, len(m), m, len(o3LogKeys))
		}
		for _, k := range o3LogKeys {
			if _, ok := m[k]; !ok {
				t.Errorf("log %d (%s): the line misses the field %s", i, step, k)
			}
		}
	}

	// Neither the signed parameters nor the referer token ever reach the log.
	raw, _ := os.ReadFile(logFile)
	for _, secret := range []string{"private-token", key1, key2, key3, "auth_key"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the access log leaked %q", secret)
		}
	}
}
