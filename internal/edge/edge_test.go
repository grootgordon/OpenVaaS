package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

const (
	testToken  = "test-internal-token"
	testBucket = "ovod-1001"
)

// ---------------------------------------------------------------- harness

// fakeControl is a minimal VOD control plane implementing the internal
// edge API.
type fakeControl struct {
	mu          sync.Mutex
	domains     domainsResponse
	tasks       []Task
	acks        []int64
	usage       []UsageRecord
	failDomains bool
	failTasks   bool
	failAck     bool
	failUsage   bool
	domainCalls int
	taskCalls   int
	usageCalls  int
	lastSince   int64
	lastLimit   int
	srv         *httptest.Server
}

func newFakeControl(t *testing.T) *fakeControl {
	t.Helper()
	c := &fakeControl{domains: domainsResponse{Version: 1}}
	c.srv = httptest.NewServer(http.HandlerFunc(c.serve))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *fakeControl) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Internal-Token") != testToken {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	writeJSON := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	switch r.URL.Path {
	case domainsPath:
		c.domainCalls++
		if c.failDomains {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		writeJSON(c.domains)
	case tasksPath:
		c.taskCalls++
		if c.failTasks {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		c.lastSince, c.lastLimit = since, limit
		out := tasksResponse{Tasks: []Task{}}
		for _, t := range c.tasks {
			if t.Id > since && (limit <= 0 || len(out.Tasks) < limit) {
				out.Tasks = append(out.Tasks, t)
			}
		}
		writeJSON(out)
	case tasksAckPath:
		if c.failAck {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		var req ackRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		c.acks = append(c.acks, req.Ids...)
		writeJSON(map[string]bool{"ok": true})
	case usagePath:
		c.usageCalls++
		if c.failUsage {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		var req usageRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		c.usage = append(c.usage, req.Usage...)
		writeJSON(map[string]bool{"ok": true})
	default:
		http.NotFound(w, r)
	}
}

func (c *fakeControl) setDomains(resp domainsResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.domains = resp
}

func (c *fakeControl) addTasks(tasks ...Task) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tasks = append(c.tasks, tasks...)
}

func (c *fakeControl) snapshot() (acks []int64, usage []UsageRecord, domainCalls, taskCalls, usageCalls int, since int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]int64(nil), c.acks...), append([]UsageRecord(nil), c.usage...), c.domainCalls, c.taskCalls, c.usageCalls, c.lastSince
}

// countingStore counts origin reads.
type countingStore struct {
	storage.Store
	gets  atomic.Int64
	heads atomic.Int64
}

func (c *countingStore) Get(ctx context.Context, bucket, key string, opts storage.GetOptions) (io.ReadCloser, storage.ObjectInfo, error) {
	c.gets.Add(1)
	return c.Store.Get(ctx, bucket, key, opts)
}

func (c *countingStore) Head(ctx context.Context, bucket, key string) (storage.ObjectInfo, error) {
	c.heads.Add(1)
	return c.Store.Head(ctx, bucket, key)
}

type testOptions struct {
	domains        []Domain
	setup          func(*fakeControl)
	maxBytes       int64
	maxObjectBytes int64
	dir            string // reuse an existing data directory
	origin         http.HandlerFunc
	originFor      []string // domains whose self origin points at the test origin
	noSync         bool
}

type testEdge struct {
	t      *testing.T
	s      *Server
	ctl    *fakeControl
	fs     *storage.FSStore
	store  *countingStore
	origin *httptest.Server
	now    time.Time
	dir    string
}

func ossDomain(name string) Domain {
	return Domain{
		DomainName:   name,
		TenantId:     1001,
		Status:       "Enabled",
		Bucket:       testBucket,
		Store:        "local",
		OriginType:   "oss",
		CacheExpired: []CacheRule{{Type: "all", TTL: 60}},
	}
}

func newTestEdge(t *testing.T, o *testOptions) *testEdge {
	t.Helper()
	if o == nil {
		o = &testOptions{}
	}
	dir := o.dir
	if dir == "" {
		dir = t.TempDir()
	}
	ctl := newFakeControl(t)
	if o.domains == nil {
		o.domains = []Domain{ossDomain("vod.example.com")}
	}
	var originSrv *httptest.Server
	if o.origin != nil {
		originSrv = httptest.NewServer(o.origin)
		t.Cleanup(originSrv.Close)
		for i := range o.domains {
			for _, name := range o.originFor {
				if strings.EqualFold(o.domains[i].DomainName, name) {
					o.domains[i].OriginAddress = originSrv.URL
				}
			}
		}
	}
	ctl.setDomains(domainsResponse{Version: 1, Domains: o.domains})
	if o.setup != nil {
		o.setup(ctl)
	}
	fsStore, err := storage.NewFSStore("local", filepath.Join(dir, "objects"))
	if err != nil {
		t.Fatal(err)
	}
	if err := fsStore.EnsureBucket(context.Background(), testBucket); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig(dir)
	cfg.AllowPrivateOrigins = true
	cfg.Cache.Dir = filepath.Join(dir, "cache")
	if o.maxBytes > 0 {
		cfg.Cache.MaxBytes = o.maxBytes
	}
	if o.maxObjectBytes > 0 {
		cfg.Cache.MaxObjectBytes = o.maxObjectBytes
	}
	cfg.ControlPlane.Endpoint = ctl.srv.URL
	cfg.ControlPlane.InternalToken = testToken
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := newEmbeddedServer(cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	cs := &countingStore{Store: fsStore}
	reg, err := storage.NewRegistry(map[string]storage.Store{"local": cs}, "local")
	if err != nil {
		t.Fatal(err)
	}
	s.stores = reg
	e := &testEdge{t: t, s: s, ctl: ctl, fs: fsStore, store: cs, now: time.Now().UTC().Truncate(time.Second), dir: dir}
	s.now = func() time.Time { return e.now }
	// Keep the access log out of the test output unless a test installs
	// its own writer.
	s.access = &accessLogger{w: io.Discard, enc: json.NewEncoder(io.Discard)}
	e.origin = originSrv
	t.Cleanup(func() { _ = s.Close() })
	if !o.noSync {
		if err := s.SyncOnce(context.Background()); err != nil {
			t.Fatalf("initial sync: %v", err)
		}
	}
	return e
}

func (e *testEdge) put(key, body string) {
	e.t.Helper()
	_, err := e.fs.Put(context.Background(), testBucket, key, strings.NewReader(body), int64(len(body)), storage.PutOptions{})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEdge) remove(key string) {
	e.t.Helper()
	if err := e.fs.Delete(context.Background(), testBucket, key); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEdge) do(method, host, target string, hdr ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	if len(hdr)%2 != 0 {
		e.t.Fatal("headers must be key/value pairs")
	}
	req := httptest.NewRequest(method, "http://edge"+target, nil)
	req.Host = host
	req.RemoteAddr = "203.0.113.7:1234"
	for i := 0; i < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	e.s.Handler().ServeHTTP(rec, req)
	return rec
}

func (e *testEdge) get(host, target string, hdr ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodGet, host, target, hdr...)
}

func (e *testEdge) advance(d time.Duration) { e.now = e.now.Add(d) }

func (e *testEdge) sync() {
	e.t.Helper()
	if err := e.s.SyncOnce(context.Background()); err != nil {
		e.t.Fatalf("sync: %v", err)
	}
}

func (e *testEdge) report() {
	e.t.Helper()
	if err := e.s.ReportUsageOnce(context.Background()); err != nil {
		e.t.Fatalf("usage report: %v", err)
	}
}

func (e *testEdge) gets() int64 { return e.store.gets.Load() }

func eq(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

func status(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, want, rec.Body.String())
	}
}

func xcache(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	if got := rec.Header().Get("X-Cache"); got != want {
		t.Fatalf("X-Cache = %q, want %q (status %d)", got, want, rec.Code)
	}
}

// ------------------------------------------------------------------ cache

func TestCacheMissThenHit(t *testing.T) {
	e := newTestEdge(t, nil)
	e.put("video/1/a.ts", "hello world")

	r := e.get("vod.example.com", "/video/1/a.ts")
	status(t, r, 200)
	xcache(t, r, cacheMiss)
	eq(t, r.Body.String(), "hello world")
	eq(t, r.Header().Get("Content-Type"), "video/mp2t")
	eq(t, r.Header().Get("Content-Length"), "11")
	eq(t, r.Header().Get("Accept-Ranges"), "bytes")
	eq(t, r.Header().Get("Cache-Control"), "public, max-age=60")
	eq(t, r.Header().Get("Via"), "openvaas-edge")
	if etag := r.Header().Get("ETag"); len(etag) < 3 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		t.Errorf("ETag = %q, want a quoted value", etag)
	}
	if r.Header().Get("Last-Modified") == "" {
		t.Error("Last-Modified is missing")
	}
	if r.Header().Get("X-Request-Id") == "" {
		t.Error("X-Request-Id is missing")
	}

	r = e.get("vod.example.com", "/video/1/a.ts")
	status(t, r, 200)
	xcache(t, r, cacheHit)
	eq(t, r.Body.String(), "hello world")
	eq(t, e.gets(), int64(1))

	r = e.do(http.MethodHead, "vod.example.com", "/video/1/a.ts")
	status(t, r, 200)
	xcache(t, r, cacheHit)
	eq(t, r.Body.Len(), 0)
	eq(t, r.Header().Get("Content-Length"), "11")
	eq(t, e.gets(), int64(1))

	// The object is in the disk cache and the index knows it.
	eq(t, e.s.cache.count(), 1)
	eq(t, e.s.cache.bytes(), int64(11))
}

func TestTTLExpiryAndRevalidation(t *testing.T) {
	o := &testOptions{domains: []Domain{ossDomain("vod.example.com")}}
	o.domains[0].CacheExpired = []CacheRule{{Type: "all", TTL: 1}}
	e := newTestEdge(t, o)
	e.put("a.ts", "v1")

	xcache(t, e.get("vod.example.com", "/a.ts"), cacheMiss)
	xcache(t, e.get("vod.example.com", "/a.ts"), cacheHit)
	eq(t, e.gets(), int64(1))

	// Stale but unchanged at the origin: conditional fetch, 304.
	e.advance(2 * time.Second)
	r := e.get("vod.example.com", "/a.ts")
	xcache(t, r, cacheRevalidated)
	eq(t, r.Body.String(), "v1")
	eq(t, e.gets(), int64(2))

	// The revalidation pushed the expiry forward.
	e.advance(500 * time.Millisecond)
	xcache(t, e.get("vod.example.com", "/a.ts"), cacheHit)

	// Changed at the origin: fetched again.
	e.advance(2 * time.Second)
	e.put("a.ts", "version-two")
	r = e.get("vod.example.com", "/a.ts")
	xcache(t, r, cacheExpired)
	eq(t, r.Body.String(), "version-two")
	eq(t, e.gets(), int64(3))

	// A stale entry whose object disappeared is dropped.
	e.advance(2 * time.Second)
	e.remove("a.ts")
	status(t, e.get("vod.example.com", "/a.ts"), 404)
	eq(t, e.s.cache.count(), 0)
}

func TestRangeRequests(t *testing.T) {
	e := newTestEdge(t, nil)
	body := strings.Repeat("0123456789", 100) // 1000 bytes
	e.put("v/a.ts", body)

	cases := []struct {
		hdr       string
		status    int
		crange    string
		want      string
		clen      string
		wantBytes int
	}{
		{"bytes=0-99", 206, "bytes 0-99/1000", body[:100], "100", 100},
		{"bytes=-50", 206, "bytes 950-999/1000", body[950:], "50", 50},
		{"bytes=900-", 206, "bytes 900-999/1000", body[900:], "100", 100},
		{"bytes=500-2000", 206, "bytes 500-999/1000", body[500:], "500", 500},
		{"bytes=999-999", 206, "bytes 999-999/1000", body[999:], "1", 1},
		{"bytes=1000-2000", 416, "bytes */1000", "range not satisfiable\n", "", 0},
		{"bytes=-0", 416, "bytes */1000", "range not satisfiable\n", "", 0},
		{"bytes=abc", 200, "", body, "1000", 1000},
		{"bytes=50-10", 200, "", body, "1000", 1000},
		{"bytes=0-10,20-30", 200, "", body, "1000", 1000},
		{"items=0-10", 200, "", body, "1000", 1000},
	}
	for i, c := range cases {
		t.Run(fmt.Sprintf("%d_%s", i, c.hdr), func(t *testing.T) {
			r := e.get("vod.example.com", "/v/a.ts", "Range", c.hdr)
			status(t, r, c.status)
			eq(t, r.Header().Get("Content-Range"), c.crange)
			if c.clen != "" {
				eq(t, r.Header().Get("Content-Length"), c.clen)
			}
			eq(t, r.Body.String(), c.want)
		})
	}
	// The first ranged request was a miss: the whole object was fetched
	// into the cache once and sliced from there.
	eq(t, e.gets(), int64(1))
	xcache(t, e.get("vod.example.com", "/v/a.ts", "Range", "bytes=0-9"), cacheHit)

	r := e.do(http.MethodHead, "vod.example.com", "/v/a.ts", "Range", "bytes=0-99")
	status(t, r, 206)
	eq(t, r.Body.Len(), 0)
	eq(t, r.Header().Get("Content-Length"), "100")

	// Suffix range on a cold object.
	e.put("v/b.ts", "abcdefghij")
	r = e.get("vod.example.com", "/v/b.ts", "Range", "bytes=-4")
	status(t, r, 206)
	xcache(t, r, cacheMiss)
	eq(t, r.Header().Get("Content-Range"), "bytes 6-9/10")
	eq(t, r.Body.String(), "ghij")
	eq(t, e.gets(), int64(2))

	// A range against an empty object cannot be satisfied.
	e.put("v/empty.ts", "")
	r = e.get("vod.example.com", "/v/empty.ts", "Range", "bytes=0-0")
	status(t, r, 416)
	eq(t, r.Header().Get("Content-Range"), "bytes */0")
}

func TestConditionalRequests(t *testing.T) {
	e := newTestEdge(t, nil)
	e.put("a.ts", "hello")
	r := e.get("vod.example.com", "/a.ts")
	etag := r.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}

	r = e.get("vod.example.com", "/a.ts", "If-None-Match", etag)
	status(t, r, 304)
	eq(t, r.Body.Len(), 0)
	eq(t, r.Header().Get("ETag"), etag)
	xcache(t, r, cacheHit)

	status(t, e.get("vod.example.com", "/a.ts", "If-None-Match", `W/`+etag), 304)
	status(t, e.get("vod.example.com", "/a.ts", "If-None-Match", "*"), 304)
	status(t, e.get("vod.example.com", "/a.ts", "If-None-Match", `"other", `+etag), 304)
	r = e.get("vod.example.com", "/a.ts", "If-None-Match", `"other"`)
	status(t, r, 200)
	eq(t, r.Body.String(), "hello")
	eq(t, e.gets(), int64(1))
}

func TestDomainRouting(t *testing.T) {
	off := ossDomain("off.example.com")
	off.Status = "Disabled"
	e := newTestEdge(t, &testOptions{domains: []Domain{ossDomain("vod.example.com"), off}})
	e.put("a.ts", "hello")

	status(t, e.get("unknown.example.com", "/a.ts"), 404)
	status(t, e.get("vod.example.com:8080", "/a.ts"), 200)
	status(t, e.get("VOD.Example.COM", "/a.ts"), 200)
	status(t, e.get("off.example.com", "/a.ts"), 403)
	status(t, e.get("vod.example.com", "/missing.ts"), 404)

	r := e.do(http.MethodPost, "vod.example.com", "/a.ts")
	status(t, r, 405)
	eq(t, r.Header().Get("Allow"), "GET, HEAD, OPTIONS")
	status(t, e.do(http.MethodPut, "unknown.example.com", "/a.ts"), 405)

	// Health and metrics bypass domain routing.
	r = e.get("unknown.example.com", "/healthz")
	status(t, r, 200)
	if !strings.Contains(r.Body.String(), `"service":"edge"`) {
		t.Errorf("healthz body = %q", r.Body.String())
	}
	r = e.get("anything", "/metrics")
	status(t, r, 200)
	// NOTE: pkg/httpx currently renders sample lines without the metric
	// name ("{labels} value"), so only the HELP lines and the series are
	// checked here.
	for _, want := range []string{
		`# HELP openvaas_edge_cache_bytes `,
		`# HELP openvaas_edge_requests_total `,
		`# HELP openvaas_edge_bytes_total `,
		`# HELP openvaas_edge_cache_lookups_total `,
		`{domain="vod.example.com",status="200"} 2`,
		`{result="hit"} 1`,
		`{result="miss"} 1`,
		`{domain="vod.example.com"} 46`, // 2 x 5 body bytes + the 405 and 404 error bodies
	} {
		if !strings.Contains(r.Body.String(), want) {
			t.Errorf("metrics do not contain %q", want)
		}
	}
}

func TestCacheKeyAndTTLRules(t *testing.T) {
	iq := ossDomain("iq.example.com")
	iq.IgnoreQueryString = true
	rules := ossDomain("rules.example.com")
	rules.CacheExpired = []CacheRule{
		{Type: "suffix", Content: ".TS", TTL: 10},
		{Type: "suffix", Content: "m3u8", TTL: 0},
		{Type: "path", Content: "/v/", TTL: 20},
		{Type: "all", TTL: 30},
	}
	e := newTestEdge(t, &testOptions{domains: []Domain{ossDomain("vod.example.com"), iq, rules}})
	e.put("v/a.ts", "hello")
	e.put("v/a.mp4", "hello")
	e.put("a.ts", "hello")
	e.put("x/a.mp4", "hello")
	e.put("x/a.m3u8", "#EXTM3U")

	xcache(t, e.get("vod.example.com", "/v/a.ts?b=2&a=1"), cacheMiss)
	xcache(t, e.get("vod.example.com", "/v/a.ts?a=1&b=2"), cacheHit)
	xcache(t, e.get("vod.example.com", "/v/a.ts?auth_key=abc&auth_path=%2Fx&a=1&b=2"), cacheHit)
	xcache(t, e.get("vod.example.com", "/v/a.ts?a=9&b=2"), cacheMiss)
	eq(t, e.gets(), int64(2))

	xcache(t, e.get("iq.example.com", "/v/a.ts?a=1"), cacheMiss)
	xcache(t, e.get("iq.example.com", "/v/a.ts?a=2"), cacheHit)

	eq(t, e.get("rules.example.com", "/a.ts").Header().Get("Cache-Control"), "public, max-age=10")
	eq(t, e.get("rules.example.com", "/v/a.mp4").Header().Get("Cache-Control"), "public, max-age=20")
	eq(t, e.get("rules.example.com", "/x/a.mp4").Header().Get("Cache-Control"), "public, max-age=30")
	xcache(t, e.get("rules.example.com", "/x/a.m3u8"), cacheBypass)

	// Path traversal cannot escape the bucket.
	status(t, e.get("vod.example.com", "/v/../../etc/passwd"), 404)
	status(t, e.get("vod.example.com", "/"), 404)
}

func TestBypassAndLargeObjects(t *testing.T) {
	nocache := ossDomain("nocache.example.com")
	nocache.CacheExpired = []CacheRule{{Type: "all", TTL: 0}}
	big := ossDomain("big.example.com")
	e := newTestEdge(t, &testOptions{domains: []Domain{nocache, big}, maxObjectBytes: 10})
	e.put("a.ts", "0123456789")
	e.put("big.ts", strings.Repeat("x", 20))

	xcache(t, e.get("nocache.example.com", "/a.ts"), cacheBypass)
	xcache(t, e.get("nocache.example.com", "/a.ts"), cacheBypass)
	eq(t, e.gets(), int64(2))

	xcache(t, e.get("big.example.com", "/big.ts"), cacheBypass)
	r := e.get("big.example.com", "/big.ts", "Range", "bytes=0-4")
	status(t, r, 206)
	xcache(t, r, cacheBypass)
	eq(t, r.Header().Get("Content-Range"), "bytes 0-4/20")
	eq(t, r.Body.String(), "xxxxx")
	r = e.get("big.example.com", "/big.ts", "Range", "bytes=-3")
	status(t, r, 206)
	eq(t, r.Header().Get("Content-Range"), "bytes 17-19/20")
	eq(t, r.Body.String(), "xxx")
	status(t, e.get("big.example.com", "/big.ts", "Range", "bytes=50-60"), 416)

	// Small objects of the same domain are still cached.
	xcache(t, e.get("big.example.com", "/a.ts"), cacheMiss)
	xcache(t, e.get("big.example.com", "/a.ts"), cacheHit)
	eq(t, e.s.cache.count(), 1)
}

func TestSingleflightCollapsesMisses(t *testing.T) {
	var hits atomic.Int64
	o := &testOptions{
		domains:   []Domain{selfDomain("self.example.com", "")},
		originFor: []string{"self.example.com"},
		origin: func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			time.Sleep(80 * time.Millisecond)
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("segment"))
		},
	}
	e := newTestEdge(t, o)

	const n = 24
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = e.get("self.example.com", "/v/a.ts")
		}(i)
	}
	wg.Wait()
	for _, r := range results {
		status(t, r, 200)
		eq(t, r.Body.String(), "segment")
		xcache(t, r, cacheMiss)
	}
	eq(t, hits.Load(), int64(1))
	eq(t, e.s.cache.count(), 1)
}

func TestLRUEviction(t *testing.T) {
	e := newTestEdge(t, &testOptions{maxBytes: 300})
	body := strings.Repeat("x", 100)
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		e.put(k+".ts", body)
	}
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		xcache(t, e.get("vod.example.com", "/"+k+".ts"), cacheMiss)
		if e.s.cache.bytes() > 300 {
			t.Fatalf("cache holds %d bytes, over budget", e.s.cache.bytes())
		}
	}
	eq(t, e.s.cache.count(), 3)
	// a and b were evicted; fetching a again evicts c.
	xcache(t, e.get("vod.example.com", "/a.ts"), cacheMiss)
	xcache(t, e.get("vod.example.com", "/c.ts"), cacheMiss)
	xcache(t, e.get("vod.example.com", "/e.ts"), cacheHit)
	xcache(t, e.get("vod.example.com", "/a.ts"), cacheHit)
	eq(t, e.s.cache.bytes(), int64(300))
}

func TestCacheIndexRebuild(t *testing.T) {
	e := newTestEdge(t, nil)
	e.put("a.ts", "hello")
	e.put("b.ts", "world")
	xcache(t, e.get("vod.example.com", "/a.ts?x=1"), cacheMiss)
	xcache(t, e.get("vod.example.com", "/b.ts"), cacheMiss)

	// Restart on the same directory without talking to the control plane.
	e2 := newTestEdge(t, &testOptions{dir: e.dir, noSync: true})
	eq(t, e2.s.domains.Load().version, int64(1))
	r := e2.get("vod.example.com", "/a.ts?x=1")
	status(t, r, 200)
	xcache(t, r, cacheHit)
	eq(t, r.Body.String(), "hello")
	xcache(t, e2.get("vod.example.com", "/b.ts"), cacheHit)
	eq(t, e2.gets(), int64(0))
	eq(t, e2.s.cache.bytes(), int64(10))

	// A truncated data file invalidates the entry.
	data := filepath.Join(e2.s.cfg.Cache.Dir, e2.s.lookupDomain("vod.example.com").cacheKey("/b.ts").key()+cacheDataSuffix)
	if err := os.Truncate(data, 2); err != nil {
		t.Fatal(err)
	}
	e3 := newTestEdge(t, &testOptions{dir: e.dir, noSync: true})
	eq(t, e3.s.cache.count(), 1)
	xcache(t, e3.get("vod.example.com", "/b.ts"), cacheMiss)
}

func TestSelfOrigin(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []string
		hosts    []string
		body     = "first"
		etag     = `"e1"`
	)
	origin := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.RequestURI()+" inm="+r.Header.Get("If-None-Match")+" range="+r.Header.Get("Range"))
		hosts = append(hosts, r.Host)
		curBody, curETag := body, etag
		mu.Unlock()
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
	}
	o := &testOptions{domains: []Domain{selfDomain("self.example.com", "")}, origin: origin, originFor: []string{"self.example.com"}}
	e := newTestEdge(t, o)
	originHost := e.origin.Listener.Addr().String()

	r := e.get("self.example.com", "/v/a.ts?x=1&auth_key=z")
	status(t, r, 200)
	xcache(t, r, cacheMiss)
	eq(t, r.Body.String(), "first")
	eq(t, r.Header().Get("ETag"), `"e1"`)
	xcache(t, e.get("self.example.com", "/v/a.ts?x=1&auth_key=other"), cacheHit)

	mu.Lock()
	eq(t, requests, []string{"GET /v/a.ts?x=1&auth_key=z inm= range="})
	eq(t, hosts, []string{originHost})
	mu.Unlock()

	e.advance(2 * time.Minute)
	r = e.get("self.example.com", "/v/a.ts?x=1")
	xcache(t, r, cacheRevalidated)
	eq(t, r.Body.String(), "first")

	mu.Lock()
	body, etag = "second", `"e2"`
	mu.Unlock()
	e.advance(2 * time.Minute)
	r = e.get("self.example.com", "/v/a.ts?x=1")
	xcache(t, r, cacheExpired)
	eq(t, r.Body.String(), "second")
	eq(t, r.Header().Get("ETag"), `"e2"`)

	mu.Lock()
	last := requests[len(requests)-1]
	mu.Unlock()
	eq(t, last, "GET /v/a.ts?x=1 inm=\"e1\" range=") // stale entry revalidated against the old ETag

	status(t, e.get("self.example.com", "/missing.ts"), 404)
	status(t, e.get("self.example.com", "/boom.ts"), 502)

	// A conditional client request is answered by the edge.
	status(t, e.get("self.example.com", "/v/a.ts?x=1", "If-None-Match", `"e2"`), 304)
}

func selfDomain(name, address string) Domain {
	d := ossDomain(name)
	d.OriginType = "self"
	d.OriginAddress = address
	return d
}

func TestCORSAndResponseHeaders(t *testing.T) {
	d := ossDomain("vod.example.com")
	d.Cors = true
	d.ResponseHeaders = map[string]string{"X-Foo": "bar", "Content-Type": "text/plain"}
	plain := ossDomain("plain.example.com")
	e := newTestEdge(t, &testOptions{domains: []Domain{d, plain}})
	e.put("a.ts", "hello")

	r := e.get("vod.example.com", "/a.ts")
	status(t, r, 200)
	eq(t, r.Header().Get("Access-Control-Allow-Origin"), "*")
	eq(t, r.Header().Get("Access-Control-Allow-Methods"), "GET, HEAD, OPTIONS")
	eq(t, r.Header().Get("Access-Control-Expose-Headers"), "ETag, Content-Length, Content-Range, X-Cache, X-Request-Id")
	eq(t, r.Header().Get("X-Foo"), "bar")
	eq(t, r.Header().Get("Content-Type"), "text/plain")

	r = e.do(http.MethodOptions, "vod.example.com", "/a.ts")
	status(t, r, 204)
	eq(t, r.Body.Len(), 0)
	eq(t, r.Header().Get("Access-Control-Allow-Origin"), "*")

	r = e.get("plain.example.com", "/a.ts")
	status(t, r, 200)
	eq(t, r.Header().Get("Access-Control-Allow-Origin"), "")
	eq(t, r.Header().Get("X-Foo"), "")
	status(t, e.do(http.MethodOptions, "plain.example.com", "/a.ts"), 204)
}

func TestAccessLog(t *testing.T) {
	e := newTestEdge(t, nil)
	var buf bytes.Buffer
	e.s.access = &accessLogger{w: &buf, enc: json.NewEncoder(&buf)}
	e.put("a.ts", "hello")
	e.get("vod.example.com", "/a.ts?x=1")
	e.get("vod.example.com", "/a.ts?x=1&auth_key=private-signature", "User-Agent", "test-agent", "Referer", "http://ref.example.com/p?playauth=private-token", "Range", "bytes=0-2")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	eq(t, len(lines), 2)
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &rec); err != nil {
		t.Fatalf("access log is not one JSON object: %v (%q)", err, buf.String())
	}
	eq(t, rec["domain"], "vod.example.com")
	eq(t, rec["method"], "GET")
	eq(t, rec["path"], "/a.ts")
	eq(t, rec["query"], "")
	if strings.Contains(buf.String(), "private-") {
		t.Error("access log leaked credentials")
	}
	eq(t, rec["status"], float64(206))
	eq(t, rec["bytes"], float64(3))
	eq(t, rec["cache"], "HIT")
	eq(t, rec["client_ip"], "203.0.113.7")
	eq(t, rec["user_agent"], "test-agent")
	eq(t, rec["referer"], "http://ref.example.com/p")
	eq(t, rec["range"], "bytes=0-2")
	for _, k := range []string{"time", "request_id", "duration_ms"} {
		if rec[k] == nil {
			t.Errorf("access log field %q is missing", k)
		}
	}
}
