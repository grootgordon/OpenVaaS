package edge

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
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

	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// ---------------------------------------------------------------------------
// helpers: a manager without a running OpenResty process. newManager only
// needs a binary that answers -V with an OpenResty version string and a
// runtime directory; the data plane itself is faked by a Go HTTP server on
// the admin unix socket, like TestAdminClient does.

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeRestyBin writes an executable that satisfies verifyBinary.
func fakeRestyBin(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ov-bin-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	p := filepath.Join(dir, "openresty")
	script := "#!/bin/sh\nif [ \"$1\" = \"-V\" ]; then echo 'nginx version: openresty/1.31.9.1'; fi\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// unitDirs creates the temporary tree of a manager that never starts
// OpenResty: <dir>/cache and <dir>/run. The unix socket paths stay short.
func unitDirs(t *testing.T) (dir, runDir string) {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "ov-unit-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	r := filepath.Join(d, "run")
	if err := os.MkdirAll(filepath.Join(r, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	return d, r
}

// unitConfig is the configuration of a unit manager; the caller passes the
// control plane endpoint of its fake.
func unitConfig(t *testing.T, dir, cpURL string) Config {
	t.Helper()
	var cfg Config
	cfg.Engine = EngineOpenresty
	cfg.Cache.Dir = filepath.Join(dir, "cache")
	cfg.Server.Openresty = fakeRestyBin(t)
	cfg.Storage.Stores = map[string]storage.StoreConfig{
		"local": {Type: "fs", Root: filepath.Join(dir, "objects")},
	}
	cfg.Storage.Default = "local"
	cfg.ControlPlane.Endpoint = cpURL
	cfg.ControlPlane.InternalToken = "unit-internal-token"
	cfg.NodeID = "unit-node"
	return cfg
}

// eventLog records labeled events from the fake admin server and the fake
// control plane in one shared order, so tests can assert that a push
// happened before an acknowledgement.
type eventLog struct {
	mu     sync.Mutex
	events []string
}

func (l *eventLog) add(event string) {
	l.mu.Lock()
	l.events = append(l.events, event)
	l.mu.Unlock()
}

func (l *eventLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func (l *eventLog) has(event string) bool { return l.first(event) >= 0 }

func (l *eventLog) first(event string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return evFirst(l.events, event)
}

func evHas(events []string, event string) bool { return evFirst(events, event) >= 0 }

func evFirst(events []string, event string) int {
	for i, e := range events {
		if e == event {
			return i
		}
	}
	return -1
}

// fakeAdmin is the Go side of the admin unix socket.
type fakeAdmin struct {
	events     *eventLog
	mu         sync.Mutex
	domFails   int
	genFails   int
	cacheFails int
	cacheBytes []int64
	usage      []UsageRecord
	usageDelay time.Duration
	flushDelay time.Duration
}

func startFakeAdmin(t *testing.T, runDir string, events *eventLog) *fakeAdmin {
	t.Helper()
	f := &fakeAdmin{events: events}
	mux := http.NewServeMux()
	mux.HandleFunc("/state/domains", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		fail := f.domFails > 0
		if fail {
			f.domFails--
		}
		f.mu.Unlock()
		if fail {
			f.events.add("domains-fail")
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		f.events.add("domains-ok")
		_, _ = w.Write([]byte(`{"Stored":true}`))
	})
	mux.HandleFunc("/state/generations", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		fail := f.genFails > 0
		if fail {
			f.genFails--
		}
		f.mu.Unlock()
		if fail {
			f.events.add("gen-fail")
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		f.events.add("gen-ok")
		_, _ = w.Write([]byte(`{"Stored":true}`))
	})
	mux.HandleFunc("/stats/cache_bytes", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		fail := f.cacheFails > 0
		if fail {
			f.cacheFails--
		}
		f.mu.Unlock()
		if fail {
			http.Error(w, "not deployed yet", http.StatusNotFound)
			return
		}
		var req struct {
			CacheBytes int64 `json:"CacheBytes"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.cacheBytes = append(f.cacheBytes, req.CacheBytes)
		f.mu.Unlock()
		_, _ = w.Write([]byte(`{"Stored":true}`))
	})
	mux.HandleFunc("/usage", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		delay, recs := f.usageDelay, f.usage
		f.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(recs)
	})
	mux.HandleFunc("/flush", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		delay := f.flushDelay
		f.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		_, _ = w.Write([]byte(`{"Flushed":true}`))
	})
	mux.HandleFunc("/preload", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Status":200,"Cache":"MISS"}`))
	})
	mux.HandleFunc("/state", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"StateVersion":1,"Domains":1,"OpenResty":"1.31.9.1","Started":100}`))
	})
	sock := filepath.Join(runDir, "admin.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = os.Remove(sock)
	})
	return f
}

func (f *fakeAdmin) failDomains(n int) { f.mu.Lock(); f.domFails = n; f.mu.Unlock() }

func (f *fakeAdmin) failGenerations(n int) { f.mu.Lock(); f.genFails = n; f.mu.Unlock() }

func (f *fakeAdmin) failCacheBytes(n int) { f.mu.Lock(); f.cacheFails = n; f.mu.Unlock() }

func (f *fakeAdmin) setUsage(recs []UsageRecord) { f.mu.Lock(); f.usage = recs; f.mu.Unlock() }

func (f *fakeAdmin) cacheBytesSeen() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.cacheBytes...)
}

// fakeControlPlane is the VOD internal API: domains (with 304), tasks and
// acknowledgement.
type fakeControlPlane struct {
	events      *eventLog
	mu          sync.Mutex
	domains     domainsResponse
	tasks       []Task
	acks        []int64
	usage       []UsageRecord
	notModified int
	srv         *httptest.Server
}

func startFakeControlPlane(t *testing.T, events *eventLog) *fakeControlPlane {
	t.Helper()
	c := &fakeControlPlane{events: events, domains: domainsResponse{Version: 1}}
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/edge/domains", func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if r.Header.Get("X-OpenVaaS-Node") != "" {
			if v, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64); err == nil && v != 0 && v == c.domains.Version {
				c.notModified++
				c.events.add("304")
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(c.domains)
	})
	mux.HandleFunc("/internal/edge/tasks", func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		out := struct {
			Tasks []Task `json:"Tasks"`
			MaxId int64  `json:"MaxId"`
		}{Tasks: []Task{}}
		for _, tk := range c.tasks {
			if tk.Id > since {
				out.Tasks = append(out.Tasks, tk)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/internal/edge/tasks/ack", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Ids []int64 `json:"Ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		c.mu.Lock()
		c.acks = append(c.acks, req.Ids...)
		c.mu.Unlock()
		c.events.add("ack")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/internal/edge/usage", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Usage []UsageRecord `json:"Usage"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		c.mu.Lock()
		c.usage = append(c.usage, req.Usage...)
		c.mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	c.srv = httptest.NewServer(mux)
	t.Cleanup(c.srv.Close)
	return c
}

func (c *fakeControlPlane) setDomains(resp domainsResponse) {
	c.mu.Lock()
	c.domains = resp
	c.mu.Unlock()
}

func (c *fakeControlPlane) addTasks(tasks ...Task) {
	c.mu.Lock()
	c.tasks = append(c.tasks, tasks...)
	c.mu.Unlock()
}

func (c *fakeControlPlane) ackIDs() []int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]int64(nil), c.acks...)
}

func (c *fakeControlPlane) usageRecords() []UsageRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]UsageRecord(nil), c.usage...)
}

func (c *fakeControlPlane) gotNotModified() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.notModified
}

func unitOssDomain(name string) Domain {
	return Domain{
		DomainName:   name,
		TenantId:     1001,
		Status:       "Enabled",
		Bucket:       "ovod-1001",
		Store:        "local",
		OriginType:   "oss",
		CacheExpired: []CacheRule{{Type: "all", TTL: 60}},
	}
}

// ---------------------------------------------------------------------------
// C1: pushes to the data plane must not be lost.

// TestGenerationsPushFailureBlocksAck runs the review scenario: the fake
// admin fails the first PUT /state/generations. The page must abort (no
// acknowledgement, the cursor stays), the dirty generations must be pushed
// again on the next sync even though the domain poll answers 304 there, and
// the acknowledgement must arrive only after a successful push.
func TestGenerationsPushFailureBlocksAck(t *testing.T) {
	events := &eventLog{}
	dir, runDir := unitDirs(t)
	admin := startFakeAdmin(t, runDir, events)
	admin.failGenerations(1)
	cp := startFakeControlPlane(t, events)
	cp.setDomains(domainsResponse{Version: 1, Domains: []Domain{unitOssDomain("vod.example.com")}})
	cp.addTasks(Task{Id: 1, Type: "Refresh", DomainName: "vod.example.com", ObjectPath: "/a.ts"})
	m, err := newManager(unitConfig(t, dir, cp.srv.URL), testLogger())
	if err != nil {
		t.Fatalf("newManager: %v", err)
	}

	ctx := context.Background()
	// First sync: the generations push fails, the page must abort.
	_ = m.SyncOnce(ctx)
	ev := events.all()
	if !evHas(ev, "gen-fail") {
		t.Fatalf("the failed generations push is missing from the events: %v", ev)
	}
	if evHas(ev, "ack") {
		t.Fatalf("the task was acknowledged although the generations push failed: %v", ev)
	}
	if acks := cp.ackIDs(); len(acks) != 0 {
		t.Fatalf("the control plane received acks %v without a successful push", acks)
	}

	// Second sync: the domain poll answers 304, the dirty generations are
	// pushed again and must succeed before the acknowledgement.
	_ = m.SyncOnce(ctx)
	ev = events.all()
	if cp.gotNotModified() < 1 {
		t.Fatalf("the second domain poll never hit the 304 path: %v", ev)
	}
	genOK := evFirst(ev, "gen-ok")
	if genOK < 0 {
		t.Fatalf("the generations push was never retried after the failure: %v", ev)
	}
	ackAt := evFirst(ev, "ack")
	if ackAt < 0 {
		t.Fatalf("the task was never acknowledged: %v", ev)
	}
	if genOK > ackAt {
		t.Fatalf("ack at %d happened before the successful generations push at %d: %v", ackAt, genOK, ev)
	}
	if acks := cp.ackIDs(); len(acks) != 1 || acks[0] != 1 {
		t.Fatalf("acks = %v, want [1] exactly once", acks)
	}
}

// TestDomainPushRetriedAfter304 fails the first two PUT /state/domains
// calls: the failed push of the first sync must be retried on the second
// sync even though the control plane answers 304 there.
func TestDomainPushRetriedAfter304(t *testing.T) {
	events := &eventLog{}
	dir, runDir := unitDirs(t)
	admin := startFakeAdmin(t, runDir, events)
	admin.failDomains(2)
	cp := startFakeControlPlane(t, events)
	cp.setDomains(domainsResponse{Version: 1, Domains: []Domain{unitOssDomain("vod.example.com")}})
	m, err := newManager(unitConfig(t, dir, cp.srv.URL), testLogger())
	if err != nil {
		t.Fatalf("newManager: %v", err)
	}

	ctx := context.Background()
	_ = m.SyncOnce(ctx) // both pushes fail
	if evHas(events.all(), "domains-ok") {
		t.Fatal("a domain push succeeded although the fake failed the first two")
	}
	_ = m.SyncOnce(ctx) // 304; the dirty domains must be pushed now
	ev := events.all()
	if cp.gotNotModified() < 1 {
		t.Fatalf("the second domain poll never hit the 304 path: %v", ev)
	}
	if !evHas(ev, "domains-ok") {
		t.Fatalf("the domain configuration was never pushed after the 304: %v", ev)
	}
	if evFirst(ev, "domains-ok") < evFirst(ev, "304") {
		t.Fatalf("the successful push did not follow the 304: %v", ev)
	}
}

// ---------------------------------------------------------------------------
// C2: usage deltas across a restart.

// TestUsageBaselineResetOnStart polls the counters, simulates a successful
// OpenResty start (counters drop to a smaller value) and verifies that the
// first poll after the start adds the fresh series in full: 5 before the
// start, 2 after it, then 5 more - 12 in total, never 5 + (7 - 5) = 10.
func TestUsageBaselineResetOnStart(t *testing.T) {
	events := &eventLog{}
	dir, runDir := unitDirs(t)
	admin := startFakeAdmin(t, runDir, events)
	cp := startFakeControlPlane(t, events)
	m, err := newManager(unitConfig(t, dir, cp.srv.URL), testLogger())
	if err != nil {
		t.Fatalf("newManager: %v", err)
	}

	ctx := context.Background()
	const hour = 1000
	series := func(requests, traffic, hit int64) []UsageRecord {
		return []UsageRecord{{
			TenantID: 1001, DomainName: "restart.example.com", HourTs: hour,
			Requests: requests, TrafficBytes: traffic, HitBytes: hit,
		}}
	}

	admin.setUsage(series(5, 50, 25))
	m.collectUsage(ctx)
	if got := m.usage.pending(); len(got) != 1 || got[0].Requests != 5 {
		t.Fatalf("first poll: pending = %+v, want 5 requests", got)
	}

	// startProc calls resetUsageBaseline whenever the data plane becomes
	// ready (initial start and supervised restarts).
	m.resetUsageBaseline()
	admin.setUsage(series(2, 20, 10))
	m.collectUsage(ctx)
	if got := m.usage.pending(); len(got) != 1 || got[0].Requests != 7 {
		t.Fatalf("poll after restart: pending = %+v, want the fresh series added in full (7)", got)
	}

	admin.setUsage(series(7, 70, 35))
	m.collectUsage(ctx)
	got := m.usage.pending()
	if len(got) != 1 || got[0].Requests != 12 || got[0].TrafficBytes != 120 || got[0].HitBytes != 60 {
		t.Fatalf("final pending = %+v, want 12 requests, 120 traffic, 60 hit", got)
	}
}

// TestUsageCollectConcurrent calls collectUsage from several goroutines at
// once; run with -race. The baseline map is swapped in once, so concurrent
// polls neither race on it nor lose each other's series.
func TestUsageCollectConcurrent(t *testing.T) {
	events := &eventLog{}
	dir, runDir := unitDirs(t)
	admin := startFakeAdmin(t, runDir, events)
	cp := startFakeControlPlane(t, events)
	m, err := newManager(unitConfig(t, dir, cp.srv.URL), testLogger())
	if err != nil {
		t.Fatalf("newManager: %v", err)
	}

	admin.setUsage([]UsageRecord{{
		TenantID: 1001, DomainName: "race.example.com", HourTs: 1000,
		Requests: 5, TrafficBytes: 50, HitBytes: 25,
	}})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				m.collectUsage(context.Background())
			}
		}()
	}
	wg.Wait()
	if len(m.usage.pending()) == 0 {
		t.Fatal("concurrent polls produced no usage at all")
	}
}

// ---------------------------------------------------------------------------
// C4: cache size comes from the manager.

// TestCacheSizePushedToDataPlane writes files of known size into the cache
// directory and expects the manager to walk it and push the byte count on
// its own interval. The fake answers 404 once first (a data plane without
// the endpoint yet) and the loop must keep going.
func TestCacheSizePushedToDataPlane(t *testing.T) {
	events := &eventLog{}
	dir, runDir := unitDirs(t)
	admin := startFakeAdmin(t, runDir, events)
	admin.failCacheBytes(1)
	cp := startFakeControlPlane(t, events)

	cfg := unitConfig(t, dir, cp.srv.URL)
	cfg.Cache.SizeInterval = 25 * time.Millisecond
	m, err := newManager(cfg, testLogger())
	if err != nil {
		t.Fatalf("newManager: %v", err)
	}

	write := func(name string, size int) {
		t.Helper()
		p := filepath.Join(cfg.Cache.Dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("f1", 1000)
	write(filepath.Join("sub", "f2"), 300)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.StartBackground(ctx)
	defer m.StopBackground()

	waitCacheBytes := func(want int64) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if seen := admin.cacheBytesSeen(); len(seen) > 0 && seen[len(seen)-1] == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("cache_bytes never reached %d, seen %v", want, admin.cacheBytesSeen())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitCacheBytes(1300)
	write("f3", 500)
	waitCacheBytes(1800)
	if len(admin.cacheBytesSeen()) < 2 {
		t.Fatalf("the size loop stopped after the first answers: %v", admin.cacheBytesSeen())
	}
}

// ---------------------------------------------------------------------------
// C5: shutdown ordering.

// TestShutdownCollectsUsageWithFullTimeout makes the flush slow (6s of the
// flush context's 10s) and the usage answer slower than what would remain
// of a context created before the 1.5s sleep (10 - 6 - 1.5 = 2.5s < 4s).
// The final collection must still get its full timeout and the collected
// counters must be reported to the control plane.
func TestShutdownCollectsUsageWithFullTimeout(t *testing.T) {
	events := &eventLog{}
	dir, runDir := unitDirs(t)
	admin := startFakeAdmin(t, runDir, events)
	admin.flushDelay = 6 * time.Second
	admin.usageDelay = 4 * time.Second
	admin.setUsage([]UsageRecord{{
		TenantID: 1001, DomainName: "shutdown.example.com", HourTs: 1000,
		Requests: 42, TrafficBytes: 420, HitBytes: 210,
	}})
	cp := startFakeControlPlane(t, events)
	m, err := newManager(unitConfig(t, dir, cp.srv.URL), testLogger())
	if err != nil {
		t.Fatalf("newManager: %v", err)
	}

	m.shutdown()
	recs := cp.usageRecords()
	found := false
	for _, r := range recs {
		if r.DomainName == "shutdown.example.com" {
			if r.Requests != 42 {
				t.Fatalf("shutdown usage = %+v, want the 42 requests collected after the flush", r)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("the final usage collection never reached the control plane: %+v", recs)
	}
}

// ---------------------------------------------------------------------------
// C4: configuration key.

func TestCacheSizeIntervalConfig(t *testing.T) {
	def := DefaultConfig(t.TempDir())
	if def.Cache.SizeInterval != 60*time.Second {
		t.Errorf("DefaultConfig size_interval = %v, want 60s", def.Cache.SizeInterval)
	}
	var c Config
	c.applyDefaults()
	if c.Cache.SizeInterval != 60*time.Second {
		t.Errorf("zero size_interval must default to 60s, got %v", c.Cache.SizeInterval)
	}
	c.Cache.SizeInterval = 5 * time.Second
	if err := c.validate(); err != nil {
		t.Errorf("5s must be valid: %v", err)
	}
	c.Cache.SizeInterval = -time.Second
	err := c.validate()
	if err == nil || !strings.Contains(err.Error(), "size_interval") {
		t.Errorf("negative size_interval must be rejected, got %v", err)
	}
}
