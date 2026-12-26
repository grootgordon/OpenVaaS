package edge_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// The playlist flow tests of O2: they pin the headers, the cache states,
// the rewrite of variant query strings, the stale answer and the access
// log of signed playlist requests, so the decision and capture refactor
// is held by tests rather than by the benchmark. Nothing the client sees
// may change when the work of a request stops being done twice.

const flowScope = "/v/index.m3u8"

// flowLogRecord is one access log line of the JSON log format.
type flowLogRecord struct {
	Domain     string  `json:"domain"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Query      string  `json:"query"`
	Status     int     `json:"status"`
	Bytes      int64   `json:"bytes"`
	Cache      string  `json:"cache"`
	DurationMs float64 `json:"duration_ms"`
}

// flowMediaPlaylist is a media playlist whose first segment carries its
// own query parameter.
const flowMediaPlaylist = `#EXTM3U
#EXT-X-TARGETDURATION:6
#EXTINF:6.0,
seg/0001.ts?token=abc
#EXTINF:6.0,
seg/0002.ts
#EXT-X-ENDLIST
`

// flowRewritten is the expected rewritten body of flowMediaPlaylist for
// one request signature.
func flowRewritten(key string) string {
	suffix := "auth_key=" + key + "&auth_path=%2Fv%2Findex.m3u8"
	return "#EXTM3U\n" +
		"#EXT-X-TARGETDURATION:6\n" +
		"#EXTINF:6.0,\n" +
		"seg/0001.ts?token=abc&" + suffix + "\n" +
		"#EXTINF:6.0,\n" +
		"seg/0002.ts?" + suffix + "\n" +
		"#EXT-X-ENDLIST\n"
}

// flowPlaylistHeaders turns the response headers into a comparable map.
// Date and X-Request-Id change between requests, X-Cache is compared
// separately; everything else must be identical between two answers for
// the same object.
func flowPlaylistHeaders(resp *http.Response) map[string]string {
	out := map[string]string{}
	for k, v := range resp.Header {
		out[k] = strings.Join(v, ", ")
	}
	delete(out, "Date")
	delete(out, "X-Request-Id")
	delete(out, "X-Cache")
	return out
}

// checkFlowPlaylist asserts one signed playlist answer: the rewritten
// body, the exact Content-Length and the pinned header values.
func checkFlowPlaylist(t *testing.T, step, host, key, wantCache string, resp *http.Response, body []byte) map[string]string {
	t.Helper()
	want := flowRewritten(key)
	if string(body) != want {
		t.Fatalf("%s: body =\n%q\nwant\n%q", step, body, want)
	}
	if got := resp.Header.Get("X-Cache"); got != wantCache {
		t.Errorf("%s: X-Cache = %q, want %q", step, got, wantCache)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: status %d, want 200", step, resp.StatusCode)
	}
	if resp.ContentLength != int64(len(want)) {
		t.Errorf("%s: parsed Content-Length %d, want %d (the rewritten length)", step, resp.ContentLength, len(want))
	}
	if len(resp.TransferEncoding) != 0 {
		t.Errorf("%s: Transfer-Encoding %v: the playlist must not be chunked", step, resp.TransferEncoding)
	}
	pinned := map[string]string{
		"Access-Control-Allow-Origin":   "*",
		"Access-Control-Allow-Methods":  "GET, HEAD, OPTIONS",
		"Access-Control-Expose-Headers": "ETag, Content-Length, Content-Range, X-Cache, X-Request-Id",
		"Accept-Ranges":                 "bytes",
		"Cache-Control":                 "private, no-store",
		"Content-Type":                  "application/vnd.apple.mpegurl",
		"Via":                           "openvaas-edge",
		"X-Content-Type-Options":        "nosniff",
		"X-Custom-Header":               "custom-value",
	}
	for k, want := range pinned {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s: %s = %q, want %q", step, k, got, want)
		}
	}
	if resp.Header.Get("Etag") == "" {
		t.Errorf("%s: the answer carries no ETag", step)
	}
	if resp.Header.Get("X-Request-Id") == "" {
		t.Errorf("%s: the answer carries no X-Request-Id", step)
	}
	return flowPlaylistHeaders(resp)
}

// TestFlowPlaylistHeadersAcrossCacheStates: a playlist domain with CORS
// and custom response headers answers MISS, HIT and BYPASS with the same
// header set (apart from X-Cache, Date and X-Request-Id), and the first
// and second answer carry the identical validators.
func TestFlowPlaylistHeadersAcrossCacheStates(t *testing.T) {
	withHeaders := func(name string, ttl int64) edge.Domain {
		d := dtAuthDomain(name, ttl, "a")
		d.Cors = true
		// A custom Cache-Control documents the guard: on a domain with
		// URL auth the answer stays private, no-store whatever the
		// custom header says.
		d.ResponseHeaders = map[string]string{
			"X-Custom-Header": "custom-value",
			"Cache-Control":   "no-cache",
		}
		return d
	}
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		withHeaders("flow-hdr.example.com", 60),
		withHeaders("flow-bypass.example.com", 0),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("v/index.m3u8", flowMediaPlaylist)

	key := dtAuthKeyFor("a", flowScope, time.Now().Unix())
	respMiss, body := e.Get("flow-hdr.example.com", flowScope+"?auth_key="+key+"&auth_path=%2Fv%2Findex.m3u8")
	missHeaders := checkFlowPlaylist(t, "MISS", "flow-hdr.example.com", key, "MISS", respMiss, body)
	missEtag := respMiss.Header.Get("Etag")
	missLM := respMiss.Header.Get("Last-Modified")
	if missEtag == "" {
		t.Fatal("MISS carries no ETag")
	}

	key = dtAuthKeyFor("a", flowScope, time.Now().Unix())
	respHit, body := e.Get("flow-hdr.example.com", flowScope+"?auth_key="+key+"&auth_path=%2Fv%2Findex.m3u8")
	hitHeaders := checkFlowPlaylist(t, "HIT", "flow-hdr.example.com", key, "HIT", respHit, body)

	if len(missHeaders) != len(hitHeaders) {
		t.Fatalf("header keys changed between MISS and HIT:\nMISS %v\nHIT  %v", missHeaders, hitHeaders)
	}
	for k, v := range missHeaders {
		if got, ok := hitHeaders[k]; !ok {
			t.Errorf("header %s disappeared on the HIT (MISS had %q)", k, v)
		} else if got != v {
			t.Errorf("header %s changed between MISS and HIT: %q -> %q", k, v, got)
		}
	}
	if got := respHit.Header.Get("Etag"); got != missEtag {
		t.Errorf("ETag changed between MISS and HIT for the same object: %q -> %q", missEtag, got)
	}
	if got := respHit.Header.Get("Last-Modified"); got != missLM {
		t.Errorf("Last-Modified changed between MISS and HIT: %q -> %q", missLM, got)
	}

	// BYPASS (TTL 0): same headers again, X-Cache BYPASS, exact length.
	key = dtAuthKeyFor("a", flowScope, time.Now().Unix())
	respBypass, body := e.Get("flow-bypass.example.com", flowScope+"?auth_key="+key+"&auth_path=%2Fv%2Findex.m3u8")
	bypassHeaders := checkFlowPlaylist(t, "BYPASS", "flow-bypass.example.com", key, "BYPASS", respBypass, body)
	for k, want := range missHeaders {
		if got, ok := bypassHeaders[k]; !ok {
			t.Errorf("header %s missing on the BYPASS answer", k)
		} else if got != want {
			t.Errorf("BYPASS %s = %q, want the MISS value %q", k, got, want)
		}
	}
}

// TestFlowPlaylistIgnoresQueryString: on a domain that ignores the query
// string the cache key has no query, so two signatures with different
// extra parameters share one cache entry and are each rewritten with
// their own auth parameters.
func TestFlowPlaylistIgnoresQueryString(t *testing.T) {
	d := dtAuthDomain("flow-ignore.example.com", 60, "a")
	d.IgnoreQueryString = true
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("v/index.m3u8", flowMediaPlaylist)

	key1 := dtAuthKeyFor("a", flowScope, time.Now().Unix())
	target1 := flowScope + "?auth_key=" + key1 + "&auth_path=%2Fv%2Findex.m3u8&v=2"
	resp, body := e.Get("flow-ignore.example.com", target1)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "MISS" || string(body) != flowRewritten(key1) {
		t.Fatalf("first: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(body)) {
		t.Errorf("first Content-Length = %q, want %d", cl, len(body))
	}

	key2 := dtAuthKeyFor("a", flowScope, time.Now().Unix()+5)
	target2 := flowScope + "?auth_key=" + key2 + "&auth_path=%2Fv%2Findex.m3u8&v=3"
	resp, body = e.Get("flow-ignore.example.com", target2)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("second (query ignored): status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	if string(body) != flowRewritten(key2) {
		t.Fatalf("second body =\n%q\nwant the rewrite for the second signature\n%q", body, flowRewritten(key2))
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(body)) {
		t.Errorf("second Content-Length = %q, want %d", cl, len(body))
	}
}

// TestFlowPlaylistVariantQueryRewrite: variant URIs that carry their own
// query parameters are rewritten by appending the auth parameters, the
// rewritten URIs are accepted by the edge, absolute URIs stay untouched.
func TestFlowPlaylistVariantQueryRewrite(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtAuthDomain("flow-var.example.com", 60, "a"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	const master = `#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=1280x720
v/720p.m3u8?x=1
#EXT-X-STREAM-INF:BANDWIDTH=400000
v/360p.m3u8
#EXT-X-MAP:URI="init.mp4?k=2"
https://other.example/abs.m3u8
//cdn.other/abs2.m3u8
`
	e.Put("m/index.m3u8", master)
	e.Put("m/v/720p.m3u8", "#EXTM3U\nseg/0001.ts\n")
	e.Put("m/v/360p.m3u8", "#EXTM3U\nseg/0001.ts\n")
	e.Put("m/init.mp4", "init")

	const scope = "/m/index.m3u8"
	key := dtAuthKeyFor("a", scope, time.Now().Unix())
	suffix := "auth_key=" + key + "&auth_path=%2Fm%2Findex.m3u8"
	want := "#EXTM3U\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=1280x720\n" +
		"v/720p.m3u8?x=1&" + suffix + "\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=400000\n" +
		"v/360p.m3u8?" + suffix + "\n" +
		`#EXT-X-MAP:URI="init.mp4?k=2&` + suffix + `"` + "\n" +
		"https://other.example/abs.m3u8\n" +
		"//cdn.other/abs2.m3u8\n"
	resp, body := e.Get("flow-var.example.com", scope+"?"+suffix)
	if resp.StatusCode != 200 || string(body) != want {
		t.Fatalf("rewritten master =\n%q\nwant\n%q (status %d)", body, want, resp.StatusCode)
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(want)) {
		t.Errorf("Content-Length = %q, want %d", cl, len(want))
	}
	// Every rewritten relative URI is accepted, with its own query.
	for _, uri := range []string{
		"/m/v/720p.m3u8?x=1&" + suffix,
		"/m/v/360p.m3u8?" + suffix,
		"/m/init.mp4?k=2&" + suffix,
	} {
		if r, b := e.Get("flow-var.example.com", uri); r.StatusCode != 200 {
			t.Errorf("rewritten URI %q: status %d body %q, want 200", uri, r.StatusCode, b)
		}
	}
}

// TestFlowPlaylistStale: after the TTL, with the origin down, the signed
// playlist is answered from the stale cache entry, rewritten, with the
// exact length and no-store.
func TestFlowPlaylistStale(t *testing.T) {
	origin := newDtOrigin(t)
	ctl := edgetest.NewControl(t)
	d := dtSelfDomain("flow-stale.example.com", 2, origin.srv.URL)
	d.UrlAuth = edge.URLAuth{Enabled: true, Type: "a", Key: dtPlayKey, Timeout: 3600}
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true // the fake origin listens on 127.0.0.1
	e := edgetest.Start(t, cfg, ctl)

	// The fake origin serves /playlist/index.m3u8 as a playlist.
	const scope = "/playlist/index.m3u8"
	rewritten := func(key string) string {
		suffix := "auth_key=" + key + "&auth_path=%2Fplaylist%2Findex.m3u8"
		return "#EXTM3U\nseg/0001.ts?" + suffix + "\nseg/0002.ts?" + suffix + "\n"
	}

	key := dtAuthKeyFor("a", scope, time.Now().Unix())
	resp, body := e.Get("flow-stale.example.com", scope+"?auth_key="+key+"&auth_path=%2Fplaylist%2Findex.m3u8")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "MISS" || string(body) != rewritten(key) {
		t.Fatalf("first: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}
	origin.srv.Close()
	time.Sleep(3500 * time.Millisecond)

	key = dtAuthKeyFor("a", scope, time.Now().Unix())
	resp, body = e.Get("flow-stale.example.com", scope+"?auth_key="+key+"&auth_path=%2Fplaylist%2Findex.m3u8")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "STALE" {
		t.Fatalf("stale: status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	if string(body) != rewritten(key) {
		t.Fatalf("stale body =\n%q\nwant\n%q", body, rewritten(key))
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(body)) {
		t.Errorf("stale Content-Length = %q, want %d", cl, len(body))
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("stale Cache-Control = %q, want no-store", cc)
	}
}

// TestFlowPlaylistAccessLog: a signed playlist request is logged once,
// as the parent request, with the cache status of the subrequest, the
// rewritten byte count and a duration, and never with the query string.
func TestFlowPlaylistAccessLog(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "access.log")
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtAuthDomain("flow-log.example.com", 60, "a"),
	}})
	cfg := edge.Config{}
	cfg.Log.AccessLog = logFile
	e := edgetest.Start(t, cfg, ctl)
	e.Put("v/index.m3u8", flowMediaPlaylist)

	key := dtAuthKeyFor("a", flowScope, time.Now().Unix())
	resp, body := e.Get("flow-log.example.com", flowScope+"?auth_key="+key+"&auth_path=%2Fv%2Findex.m3u8")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("first: status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	key = dtAuthKeyFor("a", flowScope, time.Now().Unix())
	resp, body = e.Get("flow-log.example.com", flowScope+"?auth_key="+key+"&auth_path=%2Fv%2Findex.m3u8")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("second: status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	if string(body) != flowRewritten(key) {
		t.Fatalf("second body =\n%q\nwant\n%q", body, flowRewritten(key))
	}
	wantBytes := len(body)

	lines := e.WaitLogLines(t, 2, 5*time.Second)
	var recs []flowLogRecord
	for _, l := range lines {
		if !strings.Contains(l, `"path":"`+flowScope+`"`) {
			continue
		}
		var rec flowLogRecord
		if err := json.Unmarshal([]byte(l), &rec); err != nil {
			t.Fatalf("log line is not one JSON object: %v (%s)", err, l)
		}
		recs = append(recs, rec)
	}
	if len(recs) != 2 {
		t.Fatalf("got %d playlist log lines, want exactly 2 (the subrequest must not be logged separately): %v", len(recs), lines)
	}
	wantCaches := []string{"MISS", "HIT"}
	for i, rec := range recs {
		if rec.Domain != "flow-log.example.com" || rec.Method != "GET" || rec.Status != 200 {
			t.Errorf("log %d = %+v", i, rec)
		}
		if rec.Path != flowScope || rec.Query != "" {
			t.Errorf("log %d path/query = %q/%q, want the path without the query string", i, rec.Path, rec.Query)
		}
		if rec.Cache != wantCaches[i] {
			t.Errorf("log %d cache = %q, want %q", i, rec.Cache, wantCaches[i])
		}
		if rec.Bytes != int64(wantBytes) {
			t.Errorf("log %d bytes = %d, want %d (the rewritten length)", i, rec.Bytes, wantBytes)
		}
		if rec.DurationMs < 0 {
			t.Errorf("log %d duration = %v", i, rec.DurationMs)
		}
	}
	raw, _ := os.ReadFile(logFile)
	if strings.Contains(string(raw), "auth_key") {
		t.Errorf("the auth parameters leaked into the access log")
	}
}
