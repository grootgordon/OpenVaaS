package edge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/config"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

func TestTasks(t *testing.T) {
	e := newTestEdge(t, &testOptions{domains: []Domain{ossDomain("vod.example.com"), ossDomain("other.example.com")}})
	for _, k := range []string{"video/1/a.ts", "video/1/b.ts", "video/2/c.ts", "video/3/d.ts", "video/4/e.ts"} {
		e.put(k, k)
	}
	for _, h := range []string{"vod.example.com", "other.example.com"} {
		for _, p := range []string{"/video/1/a.ts", "/video/1/b.ts", "/video/2/c.ts", "/video/3/d.ts"} {
			xcache(t, e.get(h, p), cacheMiss)
		}
	}
	eq(t, e.gets(), int64(8))
	eq(t, e.s.cache.count(), 8)

	e.ctl.addTasks(
		Task{Id: 1, Type: "Refresh", DomainName: "vod.example.com", ObjectPath: "/video/1/a.ts"},
		Task{Id: 2, Type: "Dir", DomainName: "vod.example.com", ObjectPath: "/video/1/"},
		Task{Id: 3, Type: "Preload", DomainName: "vod.example.com", ObjectPath: "/video/3/d.ts"},
		Task{Id: 4, Type: "Preload", DomainName: "vod.example.com", ObjectPath: "/missing.ts"},
		Task{Id: 5, Type: "Refresh", DomainName: "*", ObjectPath: "/video/2/c.ts"},
		Task{Id: 6, Type: "Refresh", DomainName: "unknown.example.com", ObjectPath: "/x"},
		Task{Id: 7, Type: "Preload", DomainName: "vod.example.com", ObjectPath: "/video/4/e.ts"},
	)
	e.sync()

	acks, _, _, taskCalls, _, since := e.ctl.snapshot()
	eq(t, acks, []int64{1, 2, 3, 4, 5, 6, 7})
	eq(t, taskCalls, 2) // the initial sync, then this one
	eq(t, since, int64(0))
	// d.ts was still cached (no fetch), the missing object was one
	// failed fetch, e.ts was fetched by the preload.
	eq(t, e.gets(), int64(10))

	// Refresh and Dir dropped their entries, Preload filled e.ts.
	xcache(t, e.get("vod.example.com", "/video/1/a.ts"), cacheMiss)
	xcache(t, e.get("vod.example.com", "/video/1/b.ts"), cacheMiss)
	xcache(t, e.get("vod.example.com", "/video/2/c.ts"), cacheMiss)
	xcache(t, e.get("other.example.com", "/video/2/c.ts"), cacheMiss)
	xcache(t, e.get("vod.example.com", "/video/3/d.ts"), cacheHit)
	xcache(t, e.get("vod.example.com", "/video/4/e.ts"), cacheHit)
	eq(t, e.gets(), int64(14))

	// The cursor is persisted and old tasks are not executed again.
	var st edgeState
	raw, err := os.ReadFile(filepath.Join(e.s.cfg.Cache.Dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	eq(t, st.LastTaskId, int64(7))

	e.sync()
	acks, _, _, taskCalls, _, since = e.ctl.snapshot()
	eq(t, acks, []int64{1, 2, 3, 4, 5, 6, 7})
	eq(t, taskCalls, 3)
	eq(t, since, int64(7))
	eq(t, e.gets(), int64(14))

	e2 := newTestEdge(t, &testOptions{dir: e.dir, domains: []Domain{ossDomain("vod.example.com"), ossDomain("other.example.com")}})
	acks, _, _, _, _, since = e2.ctl.snapshot()
	eq(t, acks, []int64(nil))
	eq(t, since, int64(7))
	xcache(t, e2.get("vod.example.com", "/video/4/e.ts"), cacheHit)

	// A failed acknowledgement leaves the cursor alone and the batch is
	// retried on the next sync. The task itself already ran (tasks are
	// idempotent), so the entry is gone.
	e.ctl.mu.Lock()
	e.ctl.failAck = true
	e.ctl.mu.Unlock()
	e.ctl.addTasks(Task{Id: 8, Type: "Refresh", DomainName: "vod.example.com", ObjectPath: "/video/4/e.ts"})
	if err := e.s.SyncOnce(context.Background()); err == nil {
		t.Error("sync should fail when the acknowledgement fails")
	}
	xcache(t, e.get("vod.example.com", "/video/4/e.ts"), cacheMiss)
	eq(t, e.s.lastTaskID.Load(), int64(7))
	e.ctl.mu.Lock()
	e.ctl.failAck = false
	e.ctl.mu.Unlock()
	e.sync()
	acks, _, _, _, _, since = e.ctl.snapshot()
	eq(t, acks, []int64{1, 2, 3, 4, 5, 6, 7, 8})
	eq(t, since, int64(7)) // the cursor is advanced only after the ack
	eq(t, e.s.lastTaskID.Load(), int64(8))
	xcache(t, e.get("vod.example.com", "/video/4/e.ts"), cacheMiss)

	// A Dir task without a path purges the whole domain.
	e.ctl.addTasks(Task{Id: 9, Type: "Dir", DomainName: "vod.example.com"})
	e.sync()
	eq(t, e.s.cache.count(), 4) // only the entries of other.example.com are left
}

func TestTaskPaging(t *testing.T) {
	e := newTestEdge(t, nil)
	for i := 1; i <= 150; i++ {
		e.ctl.addTasks(Task{Id: int64(i), Type: "Refresh", DomainName: "vod.example.com", ObjectPath: fmt.Sprintf("/p/%d.ts", i)})
	}
	e.sync()
	acks, _, _, taskCalls, _, since := e.ctl.snapshot()
	eq(t, len(acks), 150)
	eq(t, acks[0], int64(1))
	eq(t, acks[149], int64(150))
	eq(t, taskCalls, 3) // the initial sync, then two pages
	eq(t, since, int64(100))
	eq(t, e.s.lastTaskID.Load(), int64(150))
}

func TestUsageReporting(t *testing.T) {
	domains := []Domain{ossDomain("vod.example.com"), ossDomain("other.example.com")}
	e := newTestEdge(t, &testOptions{domains: domains})
	e.put("a.ts", "0123456789")

	xcache(t, e.get("vod.example.com", "/a.ts"), cacheMiss)                      // 10 bytes
	xcache(t, e.get("vod.example.com", "/a.ts"), cacheHit)                       // 10 bytes, hit
	xcache(t, e.get("vod.example.com", "/a.ts", "Range", "bytes=0-3"), cacheHit) // 4 bytes, hit
	status(t, e.get("vod.example.com", "/missing.ts"), 404)                      // 17 bytes
	status(t, e.get("unknown.example.com", "/a.ts"), 404)                        // not counted
	xcache(t, e.get("other.example.com", "/a.ts"), cacheMiss)                    // 10 bytes

	e.report()
	_, usage, _, _, usageCalls, _ := e.ctl.snapshot()
	eq(t, usageCalls, 1)
	hour := e.now.Truncate(time.Hour).Unix()
	eq(t, usage, []UsageRecord{
		{TenantID: 1001, DomainName: "other.example.com", HourTs: hour, TrafficBytes: 10, Requests: 1, HitBytes: 0},
		{TenantID: 1001, DomainName: "vod.example.com", HourTs: hour, TrafficBytes: 41, Requests: 4, HitBytes: 14},
	})

	// Nothing changed: nothing is sent.
	e.report()
	_, usage, _, _, usageCalls, _ = e.ctl.snapshot()
	eq(t, usageCalls, 1)
	eq(t, len(usage), 2)

	// A failed report is retried later with absolute values.
	e.ctl.mu.Lock()
	e.ctl.failUsage = true
	e.ctl.mu.Unlock()
	xcache(t, e.get("vod.example.com", "/a.ts"), cacheHit)
	if err := e.s.ReportUsageOnce(context.Background()); err == nil {
		t.Error("usage report should fail")
	}
	_, usage, _, _, usageCalls, _ = e.ctl.snapshot()
	eq(t, usageCalls, 2)
	eq(t, len(usage), 2)
	e.ctl.mu.Lock()
	e.ctl.failUsage = false
	e.ctl.mu.Unlock()
	e.report()
	_, usage, _, _, _, _ = e.ctl.snapshot()
	eq(t, len(usage), 3)
	eq(t, usage[2], UsageRecord{TenantID: 1001, DomainName: "vod.example.com", HourTs: hour, TrafficBytes: 51, Requests: 5, HitBytes: 24})

	// A new hour starts a new bucket.
	e.advance(time.Hour)
	xcache(t, e.get("vod.example.com", "/a.ts"), cacheRevalidated)
	e.report()
	_, usage, _, _, _, _ = e.ctl.snapshot()
	eq(t, len(usage), 4)
	eq(t, usage[3], UsageRecord{TenantID: 1001, DomainName: "vod.example.com", HourTs: hour + 3600, TrafficBytes: 10, Requests: 1, HitBytes: 10})

	// Counters survive a restart and are reported again. (The usage loop
	// and Close persist them; do it explicitly here.)
	if err := e.s.usage.save(e.now); err != nil {
		t.Fatal(err)
	}
	e2 := newTestEdge(t, &testOptions{dir: e.dir, domains: domains})
	e2.report()
	_, usage, _, _, _, _ = e2.ctl.snapshot()
	eq(t, usage, []UsageRecord{
		{TenantID: 1001, DomainName: "other.example.com", HourTs: hour, TrafficBytes: 10, Requests: 1, HitBytes: 0},
		{TenantID: 1001, DomainName: "vod.example.com", HourTs: hour, TrafficBytes: 51, Requests: 5, HitBytes: 24},
		{TenantID: 1001, DomainName: "vod.example.com", HourTs: hour + 3600, TrafficBytes: 10, Requests: 1, HitBytes: 10},
	})
	e2.report()
	_, _, _, _, usageCalls, _ = e2.ctl.snapshot()
	eq(t, usageCalls, 1)
}

func TestConfigSync(t *testing.T) {
	e := newTestEdge(t, &testOptions{domains: []Domain{ossDomain("a.example.com")}})
	e.put("a.ts", "hello")
	status(t, e.get("a.example.com", "/a.ts"), 200)
	status(t, e.get("b.example.com", "/a.ts"), 404)

	// The domain set is replaced.
	e.ctl.setDomains(domainsResponse{Version: 2, Domains: []Domain{ossDomain("b.example.com")}})
	e.sync()
	eq(t, e.s.domains.Load().version, int64(2))
	status(t, e.get("a.example.com", "/a.ts"), 404)
	status(t, e.get("b.example.com", "/a.ts"), 200)

	// A failing control plane keeps the last configuration.
	e.ctl.mu.Lock()
	e.ctl.failDomains = true
	e.ctl.mu.Unlock()
	if err := e.s.SyncOnce(context.Background()); err == nil {
		t.Error("sync should fail when the control plane returns 500")
	}
	status(t, e.get("b.example.com", "/a.ts"), 200)

	// It recovers on the next sync.
	e.ctl.mu.Lock()
	e.ctl.failDomains = false
	e.ctl.mu.Unlock()
	off := ossDomain("b.example.com")
	off.Status = "Disabled"
	e.ctl.setDomains(domainsResponse{Version: 3, Domains: []Domain{off}})
	e.sync()
	status(t, e.get("b.example.com", "/a.ts"), 403)

	// A restart while the control plane is unreachable serves the
	// persisted configuration.
	e2 := newTestEdge(t, &testOptions{dir: e.dir, noSync: true})
	eq(t, e2.s.domains.Load().version, int64(3))
	status(t, e2.get("b.example.com", "/a.ts"), 403)

	// A rejected token is a sync failure like any other.
	e3 := newTestEdge(t, &testOptions{dir: e.dir, domains: []Domain{ossDomain("a.example.com")}})
	e3.put("a.ts", "hello")
	status(t, e3.get("a.example.com", "/a.ts"), 200)
	e3.s.cp.token = "wrong"
	if err := e3.s.SyncOnce(context.Background()); err == nil {
		t.Error("sync should fail with a wrong internal token")
	}
	status(t, e3.get("a.example.com", "/a.ts"), 200)
}

func TestBootWithoutControlPlane(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.ControlPlane.Endpoint = "http://127.0.0.1:1" // nothing listens there
	cfg.ControlPlane.SyncInterval = 10 * time.Millisecond
	s, err := newEmbeddedServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New must succeed without a control plane: %v", err)
	}
	s.access = &accessLogger{w: io.Discard, enc: json.NewEncoder(io.Discard)}
	req := httptest.NewRequest(http.MethodGet, "http://edge/a.ts", nil)
	req.Host = "vod.example.com"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	status(t, rec, 404)

	ctx, cancel := context.WithCancel(context.Background())
	s.StartBackground(ctx)
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestBackgroundLoopsAndRun(t *testing.T) {
	e := newTestEdge(t, nil)
	e.put("a.ts", "hello")
	e.s.cfg.ControlPlane.SyncInterval = 20 * time.Millisecond
	e.s.cfg.ControlPlane.UsageInterval = 20 * time.Millisecond

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	e.s.cfg.Server.Listen = addr

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.s.Run(ctx) }()

	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("edge did not start serving")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The background loops sync domains and report usage on their own.
	e.get("vod.example.com", "/a.ts")
	deadline = time.Now().Add(5 * time.Second)
	for {
		_, usage, domainCalls, _, usageCalls, _ := e.ctl.snapshot()
		if domainCalls >= 3 && usageCalls >= 1 && len(usage) == 1 && usage[0].Requests == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background loops did not run: domainCalls=%d usageCalls=%d usage=%v", domainCalls, usageCalls, usage)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not shut down")
	}
}

func TestPurgeDuringFill(t *testing.T) {
	var hits atomic.Int64
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	o := &testOptions{
		domains:   []Domain{selfDomain("self.example.com", "")},
		originFor: []string{"self.example.com"},
		origin: func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			_, _ = w.Write([]byte("old content"))
		},
	}
	e := newTestEdge(t, o)

	resCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		resCh <- e.get("self.example.com", "/v/a.ts")
	}()
	<-started
	// The object is purged while it is being fetched: the response is
	// still served, but the in-flight copy must not land in the cache.
	eq(t, e.s.cache.purgePath("self.example.com", "/v/a.ts"), 0)
	close(release)
	rec := <-resCh
	status(t, rec, 200)
	eq(t, rec.Body.String(), "old content")
	eq(t, e.s.cache.count(), 0)
	names, err := os.ReadDir(e.s.cfg.Cache.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if strings.HasPrefix(n.Name(), cacheTempPrefix) {
			t.Errorf("temporary file %q was not removed", n.Name())
		}
	}
}

func TestConfigFile(t *testing.T) {
	var cfg Config
	if err := config.Load(filepath.Join("..", "..", "config", "edge.yaml"), &cfg); err != nil {
		t.Fatal(err)
	}
	eq(t, cfg.Engine, "openresty")
	eq(t, cfg.Server.Listen, ":8082")
	eq(t, cfg.Server.Openresty, "")
	eq(t, cfg.Server.Workers, 0)
	eq(t, cfg.Server.Connections, 65535)
	eq(t, cfg.Server.Limits.RequestsPerSecond, float64(0))
	eq(t, cfg.Server.Limits.Burst, 0)
	eq(t, cfg.Server.Limits.ConnectionsPerIP, 0)
	eq(t, cfg.Cache.Dir, "./data/edge/cache")
	eq(t, cfg.Cache.MaxBytes, int64(2147483648))
	eq(t, cfg.Cache.MaxObjectBytes, int64(1073741824))
	eq(t, cfg.Cache.DefaultTTL, int64(86400))
	eq(t, cfg.Cache.KeysZone, "32m")
	eq(t, cfg.Cache.Inactive, 168*time.Hour)
	if cfg.Cache.ServeStale == nil || !*cfg.Cache.ServeStale {
		t.Error("cache.serve_stale must default to true in the shipped file")
	}
	eq(t, cfg.Storage.Default, "local")
	eq(t, cfg.Storage.Stores["local"].Type, "fs")
	eq(t, cfg.Storage.Stores["local"].Root, "./data/objects")
	eq(t, cfg.ControlPlane.Endpoint, "http://127.0.0.1:8080")
	eq(t, cfg.ControlPlane.InternalToken, "openvaas-internal-token")
	eq(t, cfg.ControlPlane.SyncInterval, 10*time.Second)
	eq(t, cfg.ControlPlane.UsageInterval, 60*time.Second)
	eq(t, cfg.Log.AccessLog, "")
	// The directories of the shipped file are relative; point them at a
	// temporary directory before building a server from it. The shipped
	// engine is openresty and needs its binary: prove the embedded
	// fallback everywhere, and the shipped engine wherever an OpenResty
	// binary is findable (the Makefile exports it when bin/openresty
	// exists).
	cfg.Cache.Dir = t.TempDir()
	cfg.Storage.Stores["local"] = storage.StoreConfig{Type: "fs", Root: t.TempDir()}
	cfg.Engine = EngineEmbedded
	if _, err := newEmbeddedServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("the shipped configuration must be usable: %v", err)
	}
	if bin, err := lookupOpenResty(cfg); err == nil {
		ocfg := cfg
		ocfg.Engine = EngineOpenresty
		ocfg.Server.Openresty = bin
		if _, err := New(ocfg, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
			t.Fatalf("the shipped configuration must start the openresty engine: %v", err)
		}
	}
}

func TestCacheAndMaintenanceFollowOwner(t *testing.T) {
	d := ossDomain("vod.example.com")
	e := newTestEdge(t, &testOptions{domains: []Domain{d}})
	e.put("same.ts", "old")
	xcache(t, e.get(d.DomainName, "/same.ts"), cacheMiss)
	e.put("same.ts", "new")
	d.TenantId = 1002
	e.ctl.setDomains(domainsResponse{Version: 2, Domains: []Domain{d}})
	e.sync()
	result := e.get(d.DomainName, "/same.ts")
	xcache(t, result, cacheMiss)
	eq(t, result.Body.String(), "new")
	e.ctl.addTasks(Task{Id: 1, TenantID: 1001, Type: "Refresh", DomainName: d.DomainName, ObjectPath: "/same.ts"})
	e.sync()
	xcache(t, e.get(d.DomainName, "/same.ts"), cacheHit)
	e.report()
	_, rows, _, _, _, _ := e.ctl.snapshot()
	if len(rows) != 2 || rows[0].TenantID == rows[1].TenantID {
		t.Fatalf("usage counters combined across accounts: %+v", rows)
	}
}
