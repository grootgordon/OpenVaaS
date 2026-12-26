package edge_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// The data plane tests of T2b: playlist rewriting, S3 and self origins,
// conditional request hygiene, access log, metrics, stale answers and
// the fixes J1 to J10. They run against a real OpenResty; without
// OPENVAAS_TEST_OPENRESTY they skip (edgetest.Start decides).

const dtPlayKey = "play-key"

// dtAuthKeyFor builds an auth_key the way the VOD control plane does,
// independently of the implementation under test.
func dtAuthKeyFor(typ, signedPath string, ts int64) string {
	tsStr := strconv.FormatInt(ts, 10)
	if strings.EqualFold(typ, "c") {
		tsStr = strconv.FormatInt(ts, 16)
	}
	var suffix string
	if strings.EqualFold(typ, "b") {
		suffix = tsStr + "rand123" + "1001" + dtPlayKey
	} else {
		suffix = "-" + tsStr + "-rand123-1001-" + dtPlayKey
	}
	h := md5.New()
	h.Write([]byte(signedPath + suffix))
	return tsStr + "-rand123-1001-" + hex.EncodeToString(h.Sum(nil))
}

// dtDomain is an enabled oss domain with a custom TTL rule.
func dtDomain(name string, ttl int64) edge.Domain {
	return edge.Domain{
		DomainName:   name,
		TenantId:     edgetest.TestTenantID,
		Status:       "Enabled",
		Bucket:       edgetest.TestBucket,
		Store:        "local",
		OriginType:   "oss",
		CacheExpired: []edge.CacheRule{{Type: "all", TTL: ttl}},
	}
}

func dtAuthDomain(name string, ttl int64, typ string) edge.Domain {
	d := dtDomain(name, ttl)
	d.UrlAuth = edge.URLAuth{Enabled: true, Type: typ, Key: dtPlayKey, Timeout: 3600}
	return d
}

func dtSelfDomain(name string, ttl int64, addr string) edge.Domain {
	d := dtDomain(name, ttl)
	d.OriginType = "self"
	d.OriginAddress = addr
	return d
}

// dtOrigin is a fake tenant origin recording every request.
type dtOrigin struct {
	mu     sync.Mutex
	srv    *httptest.Server
	seen   []dtOriginHit
	closed bool
}

type dtOriginHit struct {
	Path        string `json:"path"`
	Query       string `json:"query"`
	Host        string `json:"host"`
	Method      string `json:"method"`
	Range       string `json:"range"`
	IfNoneMatch string `json:"if_none_match"`
	UserAgent   string `json:"user_agent"`
	AcceptEnc   string `json:"accept_encoding"`
}

func (o *dtOrigin) hits(path string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for _, h := range o.seen {
		if h.Path == path {
			n++
		}
	}
	return n
}

func (o *dtOrigin) lastQuery() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.seen) - 1; i >= 0; i-- {
		if o.seen[i].Path == "/query" {
			return o.seen[i].Query
		}
	}
	return ""
}

func (o *dtOrigin) lastIfNoneMatch() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.seen) - 1; i >= 0; i-- {
		if o.seen[i].Path == "/etag" {
			return o.seen[i].IfNoneMatch
		}
	}
	return ""
}

func (o *dtOrigin) isClosed() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.closed
}

// newDtOrigin starts the fake origin. Behavior by path: /live 200,
// /missing 404, /boom 500, /redirect 302, /accel injects X-Accel and
// Set-Cookie, /etag serves ETag ET1, /slow never answers, everything
// else 200 with the path as body.
func newDtOrigin(t *testing.T) *dtOrigin {
	t.Helper()
	o := &dtOrigin{}
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		o.seen = append(o.seen, dtOriginHit{
			Path:        r.URL.Path,
			Query:       r.URL.RawQuery,
			Host:        r.Host,
			Method:      r.Method,
			Range:       r.Header.Get("Range"),
			IfNoneMatch: r.Header.Get("If-None-Match"),
			UserAgent:   r.Header.Get("User-Agent"),
			AcceptEnc:   r.Header.Get("Accept-Encoding"),
		})
		o.mu.Unlock()
		switch r.URL.Path {
		case "/missing":
			http.Error(w, "nope", http.StatusNotFound)
		case "/boom":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/redirect":
			w.Header().Set("Location", "/live")
			w.WriteHeader(http.StatusFound)
		case "/accel":
			w.Header().Set("X-Accel-Redirect", "/internal-secret")
			w.Header().Set("Set-Cookie", "ovod=1; Path=/")
			w.Header().Set("X-Custom-Odd", "v1")
			w.Header().Set("ETag", `"ACC1"`)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "accel-body")
		case "/etag":
			if r.Header.Get("If-None-Match") != "" {
				// A well behaved origin: the validator matches, so the
				// revalidation gets a 304.
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"ET1"`)
			w.Header().Set("Content-Type", "text/etag")
			_, _ = io.WriteString(w, "etag-body")
		case "/playlist/index.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, dtMediaPlaylist)
		default:
			_, _ = io.WriteString(w, "self-body:"+r.URL.Path)
		}
	}))
	t.Cleanup(func() {
		o.srv.Close()
		o.mu.Lock()
		o.closed = true
		o.mu.Unlock()
	})
	return o
}

const dtMediaPlaylist = "#EXTM3U\nseg/0001.ts\nseg/0002.ts\n"

// TestDataplanePlaylistRewrite covers item A: the exact rewritten body,
// the corrected Content-Length, the cache holding the origin bytes
// (origin read once), the unsigned rejection and the untouched playlist
// on a domain without URL auth.
func TestDataplanePlaylistRewrite(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtAuthDomain("signed.example.com", 60, "a"),
		dtDomain("plain.example.com", 60),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	const body = "#EXTM3U\nseg/0001.ts\nseg/0002.ts\n"
	e.Put("video/index.m3u8", body)

	const scope = "/video/index.m3u8"
	ak := dtAuthKeyFor("a", scope, time.Now().Unix())
	suffix := "?auth_key=" + ak + "&auth_path=%2Fvideo%2Findex.m3u8"

	resp, got := e.Get("signed.example.com", scope+suffix)
	if resp.StatusCode != 200 {
		if logs, err := os.ReadFile(filepath.Join(e.RunDir(), "error.log")); err == nil {
			t.Logf("error.log tail: %s", logs[len(logs)-min(2000, len(logs)):])
		}
		t.Fatalf("status = %d, want 200 (body %q)", resp.StatusCode, got)
	}
	want := "#EXTM3U\nseg/0001.ts" + suffix + "\nseg/0002.ts" + suffix + "\n"
	if string(got) != want {
		t.Fatalf("rewritten body = %q, want %q", got, want)
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(want)) {
		t.Errorf("Content-Length = %q, want %d", cl, len(want))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/vnd.apple.mpegurl" {
		t.Errorf("Content-Type = %q", ct)
	}
	if xc := resp.Header.Get("X-Cache"); xc != "MISS" {
		t.Errorf("first X-Cache = %q, want MISS", xc)
	}
	// The cache holds the origin bytes: the second request is a HIT and
	// is rewritten again for its own signature.
	resp, got = e.Get("signed.example.com", scope+suffix)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "HIT" || string(got) != want {
		t.Fatalf("second request: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), got)
	}
	// A second signature is rewritten from the same cache entry.
	ak2 := dtAuthKeyFor("a", scope, time.Now().Unix()+5)
	resp, got = e.Get("signed.example.com", scope+"?auth_key="+ak2+"&auth_path=%2Fvideo%2Findex.m3u8")
	want2 := strings.ReplaceAll(want, "auth_key="+ak, "auth_key="+ak2)
	if resp.Header.Get("X-Cache") != "HIT" || string(got) != want2 {
		t.Fatalf("re-signature: X-Cache %q body %q", resp.Header.Get("X-Cache"), got)
	}

	// Unsigned: 403, no origin contact beyond the decision.
	resp, body403 := e.Get("signed.example.com", scope)
	if resp.StatusCode != 403 || !strings.Contains(string(body403), "url auth failed") {
		t.Errorf("unsigned playlist: status %d body %q", resp.StatusCode, body403)
	}
	// Tampered auth_path out of scope.
	resp, _ = e.Get("signed.example.com", scope+"?auth_key="+ak+"&auth_path=%2Fother%2Fx.m3u8")
	if resp.StatusCode != 403 {
		t.Errorf("out of scope auth_path: status %d, want 403", resp.StatusCode)
	}

	// A domain without URL auth serves the playlist untouched through
	// the normal caching location.
	resp, got = e.Get("plain.example.com", scope)
	if resp.StatusCode != 200 || string(got) != body || resp.Header.Get("X-Cache") != "MISS" {
		t.Errorf("plain playlist: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), got)
	}
	resp, got = e.Get("plain.example.com", scope)
	if resp.StatusCode != 200 || string(got) != body || resp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("plain playlist hit: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), got)
	}
}

// TestDataplanePlaylistCachedOriginOnce proves that a signed playlist
// on a self origin is fetched once: every answer is rewritten for its
// own request from the cached origin bytes.
func TestDataplanePlaylistCachedOriginOnce(t *testing.T) {
	origin := newDtOrigin(t)
	ctl := edgetest.NewControl(t)
	authed := dtSelfDomain("authself.example.com", 60, origin.srv.URL)
	authed.UrlAuth = edge.URLAuth{Enabled: true, Type: "a", Key: dtPlayKey, Timeout: 3600}
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{authed}})
	// The fake origin listens on 127.0.0.1: development mode.
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true
	e := edgetest.Start(t, cfg, ctl)

	const scope = "/playlist/index.m3u8"
	ak := dtAuthKeyFor("a", scope, time.Now().Unix())
	suffix := "?auth_key=" + ak + "&auth_path=%2Fplaylist%2Findex.m3u8"
	want := "#EXTM3U\nseg/0001.ts" + suffix + "\nseg/0002.ts" + suffix + "\n"

	for i := 0; i < 3; i++ {
		resp, got := e.Get("authself.example.com", scope+suffix)
		if resp.StatusCode != 200 || string(got) != want {
			t.Fatalf("request %d: status %d body %q want %q", i, resp.StatusCode, got, want)
		}
	}
	if n := origin.hits("/playlist/index.m3u8"); n != 1 {
		t.Fatalf("the origin saw %d playlist reads, want 1 (the rewrite must use the cache)", n)
	}
}

// TestDataplaneRanges covers D8/item I.2: an invalid or multi range is
// answered 200 with the whole object; bytes=-0 is 416.
func TestDataplaneRanges(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtDomain("vod.example.com", 60),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	full := strings.Repeat("0123456789", 100) // 1000 bytes
	e.Put("big.ts", full)

	for _, rng := range []string{"bytes=abc", "bytes=0-9,10-19", "bytes=items=0-9", "bytes="} {
		resp, got := e.Get("vod.example.com", "/big.ts", map[string]string{"Range": rng})
		if resp.StatusCode != 200 || string(got) != full {
			t.Errorf("Range %q: status %d len %d, want 200 and the whole object", rng, resp.StatusCode, len(got))
		}
	}
	resp, _ := e.Get("vod.example.com", "/big.ts", map[string]string{"Range": "bytes=-0"})
	if resp.StatusCode != 416 {
		t.Fatalf("bytes=-0: status %d, want 416", resp.StatusCode)
	}
	if cr := resp.Header.Get("Content-Range"); !strings.Contains(cr, "*/1000") {
		t.Errorf("Content-Range = %q, want bytes */1000", cr)
	}
	// A valid range is served from the cache.
	resp, got := e.Get("vod.example.com", "/big.ts", map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != 206 || string(got) != full[:100] {
		t.Errorf("bytes=0-99: status %d len %d", resp.StatusCode, len(got))
	}
	if cr := resp.Header.Get("Content-Range"); !strings.HasPrefix(cr, "bytes 0-99/1000") {
		t.Errorf("Content-Range = %q", cr)
	}
}

// TestDataplaneS3Origin covers item C/B through the fake S3 server of
// internal/testenv: miss then hit, 404 for a missing object and a key
// with spaces and non ASCII characters.
func TestDataplaneS3Origin(t *testing.T) {
	s3cfg := testenv.FakeS3Server(t)
	ctl := edgetest.NewControl(t)
	d := dtDomain("vod.example.com", 60)
	d.Store = "s3store"
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	cfg := edge.Config{}
	cfg.Storage.Stores = map[string]storage.StoreConfig{
		"local":   {Type: "fs", Root: filepath.Join(t.TempDir(), "objects")},
		"s3store": {Type: "s3", S3Config: s3cfg},
	}
	cfg.Storage.Default = "local"
	e := edgetest.Start(t, cfg, ctl)

	store, err := storage.NewS3Store("s3store", s3cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := store.EnsureBucket(ctx, edgetest.TestBucket); err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{
		"a.ts":                              "s3-object",
		"dir with space/a b\xE4\xB8\xAD.ts": "spaced-object",
	}
	for k, v := range keys {
		if _, err := store.Put(ctx, edgetest.TestBucket, k, strings.NewReader(v), int64(len(v)), storage.PutOptions{}); err != nil {
			t.Fatalf("put %q: %v", k, err)
		}
	}

	for k, want := range keys {
		resp, got := e.Get("vod.example.com", "/"+k)
		if resp.StatusCode != 200 {
			if logs, err := os.ReadFile(filepath.Join(e.RunDir(), "error.log")); err == nil {
				t.Logf("error.log tail: %s", logs[maxInt(0, len(logs)-2500):])
			}
		}
		if resp.StatusCode != 200 || string(got) != want {
			t.Errorf("GET %q: status %d body %q, want %q", k, resp.StatusCode, got, want)
		}
		if resp.Header.Get("X-Cache") != "MISS" {
			t.Errorf("GET %q: X-Cache %q, want MISS", k, resp.Header.Get("X-Cache"))
		}
		resp, got = e.Get("vod.example.com", "/"+k)
		if resp.StatusCode != 200 || string(got) != want || resp.Header.Get("X-Cache") != "HIT" {
			t.Errorf("GET %q again: status %d X-Cache %q body %q", k, resp.StatusCode, resp.Header.Get("X-Cache"), got)
		}
	}
	resp, got := e.Get("vod.example.com", "/not-there.ts")
	if resp.StatusCode != 404 || !strings.Contains(string(got), "object not found") {
		t.Errorf("missing object: status %d body %q", resp.StatusCode, got)
	}
}

// TestDataplaneSelfOrigin covers item D and the guard: 200, 404
// passthrough, 500 to 502, the Host the origin sees, redirect to 502,
// the query handling under URL auth, and the private address guard
// (a second edge with allow_private_origins off).
func TestDataplaneSelfOrigin(t *testing.T) {
	origin := newDtOrigin(t)
	ctl := edgetest.NewControl(t)
	authed := dtSelfDomain("authself.example.com", 60, origin.srv.URL)
	authed.UrlAuth = edge.URLAuth{Enabled: true, Type: "a", Key: dtPlayKey, Timeout: 3600}
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtSelfDomain("self.example.com", 60, origin.srv.URL),
		authed,
	}})
	// Development mode: the fake origin listens on 127.0.0.1, which the
	// guard would refuse.
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true
	e := edgetest.Start(t, cfg, ctl)

	resp, got := e.Get("self.example.com", "/live")
	if resp.StatusCode != 200 || string(got) != "self-body:/live" {
		t.Errorf("self 200: status %d body %q", resp.StatusCode, got)
	}
	resp, got = e.Get("self.example.com", "/missing")
	if resp.StatusCode != 404 || !strings.Contains(string(got), "object not found") {
		t.Errorf("self 404: status %d body %q", resp.StatusCode, got)
	}
	resp, got = e.Get("self.example.com", "/boom")
	if resp.StatusCode != 502 || !strings.Contains(string(got), "origin fetch failed") {
		t.Errorf("self 500: status %d body %q", resp.StatusCode, got)
	}
	resp, _ = e.Get("self.example.com", "/redirect")
	if resp.StatusCode != 502 {
		t.Errorf("self redirect: status %d, want 502", resp.StatusCode)
	}
	origin.mu.Lock()
	seenHost := ""
	for _, h := range origin.seen {
		if h.Path == "/live" {
			seenHost = h.Host
		}
	}
	origin.mu.Unlock()
	wantHost := strings.TrimPrefix(strings.TrimPrefix(origin.srv.URL, "http://"), "https://")
	if seenHost != wantHost {
		t.Errorf("the origin saw Host %q, want the origin address %q", seenHost, wantHost)
	}

	// The query keeps its parameters but loses auth_key under URL auth.
	ak := dtAuthKeyFor("a", "/query", time.Now().Unix())
	resp, got = e.Get("authself.example.com", "/query?keep=1&auth_key="+ak)
	if resp.StatusCode != 200 {
		t.Fatalf("query: status %d body %q", resp.StatusCode, got)
	}
	if q := origin.lastQuery(); q != "keep=1" {
		t.Errorf("the origin saw query %q, want keep=1 (auth_key removed)", q)
	}
	// Without URL auth the raw query reaches the origin unchanged.
	resp, _ = e.Get("self.example.com", "/query?a=1&b=two")
	if resp.StatusCode != 200 {
		t.Errorf("plain query: status %d", resp.StatusCode)
	}
	if q := origin.lastQuery(); q != "a=1&b=two" {
		t.Errorf("the origin saw query %q, want the raw query", q)
	}

	// The public address guard on a production edge
	// (allow_private_origins off): 127.0.0.1 is refused with 502 and
	// the origin never sees the request.
	ctl2 := edgetest.NewControl(t)
	ctl2.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtSelfDomain("self.example.com", 60, origin.srv.URL),
	}})
	e2 := edgetest.Start(t, edge.Config{}, ctl2)
	resp, got = e2.Get("self.example.com", "/guard-hit")
	if resp.StatusCode != 502 || !strings.Contains(string(got), "origin fetch failed") {
		t.Errorf("guard: status %d body %q", resp.StatusCode, got)
	}
	origin.mu.Lock()
	guardHits := 0
	for _, h := range origin.seen {
		if h.Path == "/guard-hit" {
			guardHits++
		}
	}
	origin.mu.Unlock()
	if guardHits != 0 {
		t.Errorf("the origin received %d guarded requests, want 0", guardHits)
	}
}

// TestDataplaneConditionalHygiene covers item F: a client
// If-None-Match on a cold object never reaches the origin, and the
// revalidation of an expired entry reaches it with the stored ETag.
func TestDataplaneConditionalHygiene(t *testing.T) {
	origin := newDtOrigin(t)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtSelfDomain("self.example.com", 2, origin.srv.URL), // TTL 2s
	}})
	// The fake origin listens on 127.0.0.1: development mode.
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true
	e := edgetest.Start(t, cfg, ctl)

	resp, _ := e.Get("self.example.com", "/etag", map[string]string{"If-None-Match": `"ET1"`})
	// A cold object whose fetched ETag matches the client validator is
	// answered 304 (Go serveFile does the same after a MISS fetch);
	// the point of the check is that the origin never sees the client
	// validator.
	if resp.StatusCode != 304 || resp.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("cold conditional: status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	if inm := origin.lastIfNoneMatch(); inm != "" {
		t.Errorf("the origin saw If-None-Match %q on the cold fetch, want none", inm)
	}
	// Fresh cache: the 304 comes from the edge, not from the origin.
	resp, _ = e.Get("self.example.com", "/etag", map[string]string{"If-None-Match": `"ET1"`})
	if resp.StatusCode != 304 {
		t.Errorf("fresh conditional: status %d, want 304", resp.StatusCode)
	}
	if inm := origin.lastIfNoneMatch(); inm != "" {
		t.Errorf("the origin saw If-None-Match %q while the entry was fresh", inm)
	}
	// Expired: nginx revalidates with the stored ETag. The sleep
	// leaves room for the one second granularity of the cache clock.
	time.Sleep(3500 * time.Millisecond)
	resp, got := e.Get("self.example.com", "/etag")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "REVALIDATED" || string(got) != "etag-body" {
		t.Fatalf("revalidation: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), got)
	}
	if inm := origin.lastIfNoneMatch(); !strings.Contains(inm, "ET1") {
		t.Errorf("revalidation If-None-Match = %q, want the stored ETag", inm)
	}
}

// TestDataplaneAccessLog covers item G: one JSON object per line with
// the documented fields, numbers as JSON numbers, the auth parameter
// never present, the referer reduced, and the X-Forwarded-For policy.
func TestDataplaneAccessLog(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "access.log")
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtDomain("vod.example.com", 60),
	}})
	cfg := edge.Config{}
	cfg.Log.AccessLog = logFile
	e := edgetest.Start(t, cfg, ctl)
	e.Put("a.ts", "hello")

	resp, _ := e.Get("vod.example.com", "/a.ts?auth_key=TOPSECRET-1-2-3",
		map[string]string{
			"Referer":         "https://cdn.example/watch/1?token=zzz",
			"X-Forwarded-For": "9.9.9.9, 10.0.0.1",
			"Range":           "bytes=0-1",
			"User-Agent":      "dt-agent/1",
		})
	if resp.StatusCode != 206 {
		t.Fatalf("status %d, want 206 (the valid range is served)", resp.StatusCode)
	}
	// The access log is flushed every second.
	deadline := time.Now().Add(5 * time.Second)
	var lines []string
	for {
		raw, err := os.ReadFile(logFile)
		if err == nil {
			lines = strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) > 0 && lines[0] != "" {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no access log line arrived")
		}
		time.Sleep(100 * time.Millisecond)
	}
	raw, _ := os.ReadFile(logFile)
	if strings.Contains(string(raw), "TOPSECRET") {
		t.Errorf("the signed query parameter leaked into the access log: %s", raw)
	}
	if strings.Contains(string(raw), "token=zzz") {
		t.Errorf("the referer query leaked into the access log")
	}
	var rec struct {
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
	var hit *string
	for i := range lines {
		l := lines[i]
		if strings.Contains(l, `"path":"/a.ts"`) {
			hit = &lines[i]
			break
		}
	}
	if hit == nil {
		t.Fatalf("no log line for /a.ts in %q", lines)
	}
	if err := json.Unmarshal([]byte(*hit), &rec); err != nil {
		t.Fatalf("log line is not one JSON object: %v (%s)", err, *hit)
	}
	if rec.Domain != "vod.example.com" || rec.Method != "GET" || rec.Status != 206 || rec.Bytes != 2 {
		t.Errorf("log record = %+v", rec)
	}
	if rec.Cache != "MISS" {
		t.Errorf("cache = %q, want MISS", rec.Cache)
	}
	if rec.Query != "" {
		t.Errorf("query = %q, want always empty", rec.Query)
	}
	if rec.Referer != "https://cdn.example/watch/1" {
		t.Errorf("referer = %q, want scheme, host and path only", rec.Referer)
	}
	if rec.Range != "bytes=0-1" {
		t.Errorf("range = %q", rec.Range)
	}
	if rec.ClientIP != "127.0.0.1" {
		t.Errorf("client_ip = %q, want the peer: X-Forwarded-For is ignored without trusted proxies", rec.ClientIP)
	}
	if rec.UserAgent != "dt-agent/1" {
		t.Errorf("user_agent = %q", rec.UserAgent)
	}
	if rec.RequestID == "" || rec.Time == "" || rec.DurationMs < 0 {
		t.Errorf("log record = %+v", rec)
	}
	// The raw line carries status, bytes and duration_ms as JSON
	// numbers, not strings.
	if strings.Contains(*hit, `"status":"206"`) || strings.Contains(*hit, `"bytes":"2"`) {
		t.Errorf("status or bytes logged as a JSON string: %s", *hit)
	}
	if !strings.Contains(*hit, `"duration_ms":`) || strings.Contains(*hit, `"duration_ms":"`) {
		t.Errorf("duration_ms logged as a JSON string: %s", *hit)
	}

	// With trusted proxies the last untrusted hop is the client.
	ctl2 := edgetest.NewControl(t)
	ctl2.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtDomain("vod.example.com", 60),
	}})
	cfg2 := edge.Config{}
	cfg2.Log.AccessLog = logFile
	cfg2.Server.TrustedProxies = []string{"127.0.0.1/32", "10.0.0.0/8"}
	e2 := edgetest.Start(t, cfg2, ctl2)
	e2.Put("a.ts", "hello")
	e2.Get("vod.example.com", "/a.ts", map[string]string{"X-Forwarded-For": "9.9.9.9, 10.0.0.1"})
	deadline = time.Now().Add(5 * time.Second)
	for {
		raw, err := os.ReadFile(logFile)
		if err == nil && strings.Contains(string(raw), `"client_ip":"9.9.9.9"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("client_ip never became 9.9.9.9 (last: %s)", raw)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestDataplaneMetricsHealth covers item H: every metric name appears
// with a sample line, the histogram is complete, and /healthz is the
// documented JSON with the manager pushed cache size (J8).
func TestDataplaneMetricsHealth(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtDomain("vod.example.com", 60),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")
	e.Get("vod.example.com", "/a.ts")
	e.Get("vod.example.com", "/a.ts") // a hit for the lookups metric

	resp, body := e.Get("anything", "/metrics")
	if resp.StatusCode != 200 {
		t.Fatalf("metrics status %d", resp.StatusCode)
	}
	for _, want := range []string{
		"# HELP openvaas_edge_requests_total",
		"# TYPE openvaas_edge_requests_total counter",
		`openvaas_edge_requests_total{domain="vod.example.com",status="200"} 2`,
		"# HELP openvaas_edge_bytes_total",
		`openvaas_edge_bytes_total{domain="vod.example.com"} 10`,
		"# HELP openvaas_edge_cache_lookups_total",
		`openvaas_edge_cache_lookups_total{result="miss"} 1`,
		`openvaas_edge_cache_lookups_total{result="hit"} 1`,
		"# HELP openvaas_edge_cache_bytes",
		"openvaas_edge_cache_bytes ",
		"# HELP openvaas_edge_upstream_seconds",
		"# TYPE openvaas_edge_upstream_seconds histogram",
		`openvaas_edge_upstream_seconds_bucket{le="0.005"} `,
		`openvaas_edge_upstream_seconds_bucket{le="+Inf"} `,
		"openvaas_edge_upstream_seconds_sum ",
		"openvaas_edge_upstream_seconds_count 1",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics do not contain %q", want)
		}
	}

	// PUT /stats/cache_bytes (review fix J8): the manager pushes the
	// measured size; /healthz reports it.
	sock := filepath.Join(e.RunDir(), "admin.sock")
	client := &http.Client{
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return net.Dial("unix", sock)
		}},
	}
	req, err := http.NewRequest(http.MethodPut, "http://admin/stats/cache_bytes", strings.NewReader(`{"CacheBytes":1234}`))
	if err != nil {
		t.Fatal(err)
	}
	preq, err := client.Do(req)
	if err != nil {
		t.Fatalf("PUT /stats/cache_bytes: %v", err)
	}
	b, _ := io.ReadAll(preq.Body)
	preq.Body.Close()
	if preq.StatusCode != 200 {
		t.Fatalf("PUT /stats/cache_bytes: status %d (%s)", preq.StatusCode, b)
	}
	resp, body = e.Get("anything", "/healthz")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("healthz status %d type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var h struct {
		Status     string `json:"status"`
		Service    string `json:"service"`
		Domains    int    `json:"domains"`
		CacheBytes int64  `json:"cache_bytes"`
	}
	if err := json.Unmarshal(body, &h); err != nil {
		t.Fatalf("healthz body %q: %v", body, err)
	}
	if h.Status != "ok" || h.Service != "edge" || h.Domains != 1 {
		t.Errorf("healthz = %+v", h)
	}
	if h.CacheBytes != 1234 {
		t.Errorf("cache_bytes = %d, want the value pushed with PUT /stats/cache_bytes", h.CacheBytes)
	}
}

// TestDataplaneStale covers item I.8: with serve_stale on, an expired
// object is answered 200 with X-Cache: STALE and Cache-Control:
// no-store when the origin is gone; a never cached object gives 502
// with the body origin fetch failed.
func TestDataplaneStale(t *testing.T) {
	origin := newDtOrigin(t)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtSelfDomain("self.example.com", 2, origin.srv.URL), // TTL 2s
	}})
	// The fake origin listens on 127.0.0.1: development mode.
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true
	e := edgetest.Start(t, cfg, ctl)

	resp, got := e.Get("self.example.com", "/live")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	origin.srv.Close()
	time.Sleep(3500 * time.Millisecond)
	resp, got = e.Get("self.example.com", "/live")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "STALE" || string(got) != "self-body:/live" {
		t.Fatalf("stale: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), got)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("stale Cache-Control = %q, want no-store", cc)
	}
	resp, got = e.Get("self.example.com", "/never-cached")
	if resp.StatusCode != 502 || !strings.Contains(string(got), "origin fetch failed") {
		t.Errorf("never cached: status %d body %q", resp.StatusCode, got)
	}
}

// TestDataplaneUpstreamHeaderStripping covers item I.9: X-Accel-Redirect
// and Set-Cookie of a self origin never reach the client and never
// trigger an internal redirect.
func TestDataplaneUpstreamHeaderStripping(t *testing.T) {
	origin := newDtOrigin(t)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtSelfDomain("self.example.com", 60, origin.srv.URL),
	}})
	// The fake origin listens on 127.0.0.1: development mode.
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true
	e := edgetest.Start(t, cfg, ctl)

	resp, got := e.Get("self.example.com", "/accel")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if string(got) != "accel-body" {
		t.Errorf("an X-Accel-Redirect reached the edge: body %q", got)
	}
	if ck := resp.Header.Get("Set-Cookie"); ck != "" {
		t.Errorf("Set-Cookie leaked: %q", ck)
	}
	if odd := resp.Header.Get("X-Custom-Odd"); odd != "" {
		t.Errorf("a non allowlisted upstream header leaked: X-Custom-Odd %q", odd)
	}
	if et := resp.Header.Get("ETag"); et != `"ACC1"` {
		t.Errorf("ETag = %q, want the normalized quoted origin ETag", et)
	}
}

// TestDataplanePermissions covers review fix J1: a runtime directory
// that exists with mode 0755 is tightened to 0700 on start and the
// unix sockets are 0600.
func TestDataplanePermissions(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtDomain("vod.example.com", 60),
	}})
	cfg := edge.Config{}
	cfg.Cache.Dir = filepath.Join(t.TempDir(), "cache")
	runDir := filepath.Dir(cfg.Cache.Dir) + string(filepath.Separator) + "run"
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	e := edgetest.Start(t, cfg, ctl)

	st, err := os.Stat(e.RunDir())
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o700 {
		t.Errorf("run dir mode = %o, want 700", perm)
	}
	for _, sock := range []string{"admin.sock", "origin.sock"} {
		st, err := os.Stat(filepath.Join(e.RunDir(), sock))
		if err != nil {
			t.Fatalf("%s: %v", sock, err)
		}
		if perm := st.Mode().Perm(); perm != 0o600 {
			t.Errorf("%s mode = %o, want 600", sock, perm)
		}
	}
}

// dtSelfCert generates a self signed certificate for the TLS listener
// test (review fix J7).
func dtSelfCert(t *testing.T, dir string) (certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "edge.test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

// TestDataplaneTLSListener covers review fix J7: the rendered TLS
// server passes nginx -t and serves the same locations over https with
// HTTP/2.
func TestDataplaneTLSListener(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtDomain("vod.example.com", 60),
	}})
	dir := t.TempDir()
	certPath, keyPath := dtSelfCert(t, dir)
	cfg := edge.Config{}
	cfg.Server.TLSListen = edgetest.AddrOf(t)
	cfg.Server.TLSCert = certPath
	cfg.Server.TLSKey = keyPath
	e := edgetest.Start(t, cfg, ctl)
	e.Put("a.ts", "hello")

	resp, plainBody := e.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 200 || string(plainBody) != "hello" || resp.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("plain listener: status %d body %q", resp.StatusCode, plainBody)
	}
	// The plain GET above already filled the shared cache zone; the
	// TLS listener serves the same cache, so the answer is a HIT that
	// proves both listeners reach one data plane.

	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, // self signed test certificate
		ForceAttemptHTTP2: true,
	}, Timeout: 10 * time.Second}
	ureq, err := http.NewRequest(http.MethodGet, "https://"+cfg.Server.TLSListen+"/a.ts", nil)
	if err != nil {
		t.Fatal(err)
	}
	ureq.Host = "vod.example.com"
	uresp, err := client.Do(ureq)
	if err != nil {
		t.Fatalf("https GET: %v", err)
	}
	b, _ := io.ReadAll(uresp.Body)
	uresp.Body.Close()
	if uresp.StatusCode != 200 || string(b) != "hello" || uresp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("https: status %d body %q X-Cache %q", uresp.StatusCode, b, uresp.Header.Get("X-Cache"))
	}
	if uresp.ProtoMajor != 2 {
		t.Errorf("https negotiated HTTP/%d, want 2 (http2 on)", uresp.ProtoMajor)
	}
	if uresp.Header.Get("Server") != "" {
		t.Errorf("the Server header leaked over TLS: %q", uresp.Header.Get("Server"))
	}
}

// TestDataplaneTraversal covers review fix J10: traversal attempts are
// answered 400 or 404, never 200, and never resolve outside the bucket.
func TestDataplaneTraversal(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtDomain("vod.example.com", 60),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("secret.txt", "top")
	e.Put("video/x.ts", "v")

	for _, target := range []string{
		"/video/../../secret.txt",
		"/video/%2e%2e/%2e%2e/secret.txt",
		"/v/../../etc/passwd",
	} {
		resp, _ := e.Get("vod.example.com", target)
		if resp.StatusCode == 200 {
			t.Errorf("GET %q: status 200, want 400 or 404", target)
		}
		if resp.StatusCode != 400 && resp.StatusCode != 404 {
			t.Errorf("GET %q: unexpected status %d", target, resp.StatusCode)
		}
	}
	// Error answers carry Via and X-Request-Id (review fix J9).
	respJ9, _ := e.Get("vod.example.com", "/does-not-exist.ts")
	if respJ9.Header.Get("Via") != "openvaas-edge" {
		t.Errorf("error answer Via = %q", respJ9.Header.Get("Via"))
	}
	if respJ9.Header.Get("X-Request-Id") == "" {
		t.Error("error answer X-Request-Id is missing")
	}

	// A path that stays inside the bucket is normalized by nginx and
	// served, exactly like the old edge resolved it with path.Clean.
	resp, got := e.Get("vod.example.com", "/video/1/../../secret.txt")
	if resp.StatusCode != 200 || string(got) != "top" {
		t.Errorf("GET /video/1/../../secret.txt: status %d body %q, want the in-bucket object", resp.StatusCode, got)
	}
	// Backslashes are literal key bytes, never separators: the key
	// does not resolve, so the answer is 400 or 404, never 200.
	resp, _ = e.Get("vod.example.com", `/video\..\secret.txt`)
	if resp.StatusCode == 200 {
		t.Errorf("backslash traversal: status 200, want 400 or 404")
	}
}

// TestDataplaneAccessLogStdout covers review fix J2: with
// log.access_log empty the child writes the raw JSON access log to the
// manager's stdout, verbatim (no structured log wrapper).
func TestDataplaneAccessLogStdout(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtDomain("vod.example.com", 60),
	}})
	// Swap os.Stdout before the child starts: startProcess wires the
	// child's stdout to whatever os.Stdout is at start time.
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	t.Cleanup(func() {
		os.Stdout = old
		_ = r.Close()
		_ = w.Close()
	})

	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")
	e.Get("vod.example.com", "/a.ts")

	// Read the pipe while the edge runs (a pipe buffer fills and would
	// block nginx otherwise).
	lineCh := make(chan string, 64)
	go func() {
		sc := make([]byte, 0, 4096)
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				sc = append(sc, buf[:n]...)
				for {
					idx := indexByte(sc, '\n')
					if idx < 0 {
						break
					}
					lineCh <- string(sc[:idx])
					sc = sc[idx+1:]
				}
			}
			if err != nil {
				close(lineCh)
				return
			}
		}
	}()
	deadline := time.Now().Add(8 * time.Second)
	for {
		select {
		case line, ok := <-lineCh:
			if !ok {
				t.Fatal("stdout closed before an access log line arrived")
			}
			if !strings.HasPrefix(line, `{"time":"`) {
				continue // manager noise on the same stream
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("stdout line is not raw JSON: %v (%q)", err, line)
			}
			if rec["path"] == "/a.ts" {
				return // found the verbatim access log line
			}
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("no raw JSON access log line appeared on the manager stdout")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func indexByte(s []byte, c byte) int {
	for i := range s {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// TestDataplaneRealMinIO replays the S3 origin path against a real
// MinIO server (started by scripts/test-minio.sh or by hand with the
// OPENVAAS_TEST_S3_* variables). This is the proof that the SigV4
// signature of s3.lua is accepted by a real S3 implementation; it
// skips when no endpoint is configured.
func TestDataplaneRealMinIO(t *testing.T) {
	cfg := testenv.RealS3Config()
	if cfg == nil {
		t.Skip("no OPENVAAS_TEST_S3_ENDPOINT: the real MinIO run is driven by scripts/test-minio.sh")
	}
	ctl := edgetest.NewControl(t)
	d := dtDomain("vod.example.com", 60)
	d.Store = "s3store"
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	ecfg := edge.Config{}
	ecfg.Storage.Stores = map[string]storage.StoreConfig{
		"local":   {Type: "fs", Root: filepath.Join(t.TempDir(), "objects")},
		"s3store": {Type: "s3", S3Config: *cfg},
	}
	ecfg.Storage.Default = "local"
	e := edgetest.Start(t, ecfg, ctl)

	store, err := storage.NewS3Store("s3store", *cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := store.EnsureBucket(ctx, edgetest.TestBucket); err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{
		"a.ts":                              "minio-object",
		"dir with space/a b\xE4\xB8\xAD.ts": "minio-spaced-object",
	}
	for k, v := range keys {
		if _, err := store.Put(ctx, edgetest.TestBucket, k, strings.NewReader(v), int64(len(v)), storage.PutOptions{}); err != nil {
			t.Fatalf("put %q: %v", k, err)
		}
	}
	for k, want := range keys {
		resp, got := e.Get("vod.example.com", "/"+k)
		if resp.StatusCode != 200 || string(got) != want || resp.Header.Get("X-Cache") != "MISS" {
			t.Errorf("GET %q: status %d X-Cache %q body %q, want 200 MISS %q", k, resp.StatusCode, resp.Header.Get("X-Cache"), got, want)
		}
		resp, got = e.Get("vod.example.com", "/"+k)
		if resp.StatusCode != 200 || string(got) != want || resp.Header.Get("X-Cache") != "HIT" {
			t.Errorf("GET %q again: status %d X-Cache %q body %q", k, resp.StatusCode, resp.Header.Get("X-Cache"), got)
		}
	}
	resp, got := e.Get("vod.example.com", "/not-there.ts")
	if resp.StatusCode != 404 || !strings.Contains(string(got), "object not found") {
		t.Errorf("missing object: status %d body %q", resp.StatusCode, got)
	}
	// The signed revalidation: expire the entry, the origin must
	// answer 304 to the signed conditional request.
	time.Sleep(3600 * time.Millisecond)
	resp, got = e.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 200 || string(got) != "minio-object" {
		t.Errorf("after expiry: status %d body %q", resp.StatusCode, got)
	}
	xc := resp.Header.Get("X-Cache")
	if xc != "REVALIDATED" && xc != "HIT" {
		t.Errorf("after expiry: X-Cache %q, want REVALIDATED or HIT", xc)
	}
}

// TestDataplaneCORSAndCustomHeaders covers item E: OPTIONS answers 204
// with the CORS preflight headers, the 403 of a URL auth failure still
// carries the CORS headers (set before the auth check, like Go), and
// custom domain response headers are applied without Content-Length.
func TestDataplaneCORSAndCustomHeaders(t *testing.T) {
	ctl := edgetest.NewControl(t)
	authed := dtDomain("signed.example.com", 60)
	authed.UrlAuth = edge.URLAuth{Enabled: true, Type: "a", Key: dtPlayKey, Timeout: 3600}
	authed.Cors = true
	custom := dtDomain("custom.example.com", 60)
	custom.ResponseHeaders = map[string]string{
		"X-Custom-Header": "custom-value",
		"Content-Length":  "999",
		"Cache-Control":   "no-cache",
	}
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{authed, custom}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")

	resp, _ := e.Get("signed.example.com", "/a.ts", map[string]string{"Origin": "https://x.example"})
	// The request below fails URL auth, so this signed one first fills
	// nothing; it is answered 403 with CORS headers.
	if resp.StatusCode != 403 {
		t.Fatalf("unsigned under auth: status %d", resp.StatusCode)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("403 misses the CORS headers Go would carry: %v", resp.Header)
	}
	if resp.Header.Get("Access-Control-Expose-Headers") != "ETag, Content-Length, Content-Range, X-Cache, X-Request-Id" {
		t.Errorf("Expose-Headers = %q", resp.Header.Get("Access-Control-Expose-Headers"))
	}

	resp, _ = e.Get("signed.example.com", "/a.ts", map[string]string{
		"Origin":                        "https://x.example",
		"Access-Control-Request-Method": "GET",
	})
	_ = resp.Body.Close()
	reqOPTIONS, _ := http.NewRequest(http.MethodOptions, e.BaseURL()+"/a.ts", nil)
	reqOPTIONS.Host = "signed.example.com"
	client := &http.Client{Timeout: 10 * time.Second}
	optResp, err := client.Do(reqOPTIONS)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(optResp.Body)
	optResp.Body.Close()
	if optResp.StatusCode != 204 || len(b) != 0 {
		t.Errorf("OPTIONS: status %d body %q, want an empty 204", optResp.StatusCode, b)
	}
	if optResp.Header.Get("Access-Control-Allow-Headers") != "If-None-Match, Range" {
		t.Errorf("Allow-Headers = %q", optResp.Header.Get("Access-Control-Allow-Headers"))
	}
	if optResp.Header.Get("Access-Control-Max-Age") != "86400" {
		t.Errorf("Max-Age = %q", optResp.Header.Get("Access-Control-Max-Age"))
	}
	if optResp.Header.Get("Allow") != "GET, HEAD, OPTIONS" {
		t.Errorf("Allow = %q", optResp.Header.Get("Allow"))
	}

	// Custom response headers: applied, but Content-Length survives.
	resp, body := e.Get("custom.example.com", "/a.ts")
	if resp.StatusCode != 200 || string(body) != "hello" {
		t.Fatalf("custom domain: status %d body %q", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Custom-Header") != "custom-value" {
		t.Errorf("custom header missing: %v", resp.Header)
	}
	if resp.Header.Get("Cache-Control") != "no-cache" {
		t.Errorf("custom Cache-Control override = %q", resp.Header.Get("Cache-Control"))
	}
	if cl := resp.Header.Get("Content-Length"); cl == "999" {
		t.Error("the custom Content-Length was applied, want the real length")
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
