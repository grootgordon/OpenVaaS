package edge_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// TestManagerOpenrestySmoke is the walking skeleton: one manager on the
// openresty engine serves an fs store object through the full stack
// (decision in Lua, origin tier, proxy cache), reports usage and
// applies a refresh task, and a restart on the same directories keeps
// the cache warm.
func TestManagerOpenrestySmoke(t *testing.T) {
	ctl := edgetest.NewControl(t)
	off := edgetest.OssDomain("off.example.com")
	off.Status = "Disabled"
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
		edgetest.OssDomain("other.example.com"),
		off,
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello world")

	// MISS then HIT.
	resp, body := e.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200 (body %q)", resp.StatusCode, body)
	}
	if got := resp.Header.Get("X-Cache"); got != "MISS" {
		t.Errorf("X-Cache = %q, want MISS", got)
	}
	if string(body) != "hello world" {
		t.Errorf("body = %q", body)
	}
	if got := resp.Header.Get("Content-Type"); got != "video/mp2t" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "public, max-age=60" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := resp.Header.Get("Via"); got != "openvaas-edge" {
		t.Errorf("Via = %q", got)
	}
	if etag := resp.Header.Get("ETag"); etag == "" || etag[0] != '"' {
		t.Errorf("ETag = %q, want a quoted value", etag)
	}
	if resp.Header.Get("X-Request-Id") == "" {
		t.Error("X-Request-Id is missing")
	}
	resp, body = e.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "HIT" || string(body) != "hello world" {
		t.Fatalf("second GET: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}

	// Routing: unknown host, disabled domain, plain text error bodies.
	resp, body = e.Get("unknown.example.com", "/a.ts")
	if resp.StatusCode != 404 || !strings.Contains(string(body), "domain not found") {
		t.Errorf("unknown host: status %d body %q", resp.StatusCode, body)
	}
	resp, body = e.Get("off.example.com", "/a.ts")
	if resp.StatusCode != 403 || !strings.Contains(string(body), "domain disabled") {
		t.Errorf("disabled domain: status %d body %q", resp.StatusCode, body)
	}

	// Health and metrics bypass domain routing.
	resp, body = e.Get("anything", "/healthz")
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"service":"edge"`) {
		t.Errorf("healthz: status %d body %q", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"domains":3`) {
		t.Errorf("healthz domains = %q, want the 3 configured domains", body)
	}

	// The usage loop collects and reports on its own interval.
	waitForUsage(t, ctl, 2, 22, 11)

	// A refresh task bumps the generation: the next request is a MISS
	// and the task is acknowledged.
	resp, body = e.Get("anything", "/metrics")
	if resp.StatusCode != 200 {
		t.Fatalf("metrics status %d", resp.StatusCode)
	}
	for _, want := range []string{
		"# HELP openvaas_edge_requests_total",
		"# HELP openvaas_edge_bytes_total",
		"# HELP openvaas_edge_cache_lookups_total",
		"# HELP openvaas_edge_tasks_total",
		"# HELP openvaas_edge_cache_bytes",
		`openvaas_edge_requests_total{domain="vod.example.com",status="200"} 2`,
		`openvaas_edge_cache_lookups_total{result="hit"} 1`,
		`openvaas_edge_cache_lookups_total{result="miss"} 1`,
		`openvaas_edge_bytes_total{domain="vod.example.com"}`,
		"openvaas_edge_cache_bytes ",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics do not contain %q", want)
		}
	}

	ctl.AddTasks(edge.Task{Id: 1, Type: "Refresh", DomainName: "vod.example.com", ObjectPath: "/a.ts"})
	e.Sync()
	acks, _, _, _, _, since := ctl.Snapshot()
	// The cursor of the last poll stays 0 until a full page fills the
	// batch (the page had one task), exactly like the embedded engine.
	if len(acks) != 1 || acks[0] != 1 || since != 0 {
		t.Fatalf("acks = %v since = %d", acks, since)
	}
	resp, body = e.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "MISS" || string(body) != "hello world" {
		t.Fatalf("after refresh: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}

	// Stop and restart on the same directories: the persisted domains
	// and the nginx cache survive, the object is a HIT.
	cfg := e.Config()
	e.Stop()
	e2 := edgetest.Start(t, cfg, ctl)
	resp, body = e2.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "HIT" || string(body) != "hello world" {
		t.Fatalf("after restart: status %d X-Cache %q body %q", resp.StatusCode, resp.Header.Get("X-Cache"), body)
	}
}

// TestManagerNodeIdentityAnd304 verifies the node side of the wire
// contract: every internal call carries X-OpenVaaS-Node, the domain
// poll sends ?version= and treats a 304 as unchanged, and a real
// configuration change is picked up again.
func TestManagerNodeIdentityAnd304(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")

	// The second sync hits the 304 path: no error, no configuration
	// change.
	e.Sync()
	e.Sync()
	if ctl.NotModifiedCount() < 1 {
		t.Fatal("the domain sync never got a 304 for an unchanged version")
	}
	resp, body := e.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 200 || string(body) != "hello" {
		t.Fatalf("after 304 syncs: status %d body %q", resp.StatusCode, body)
	}
	seen := false
	for _, n := range ctl.NodeHeadersSeen() {
		if n == "test-node" {
			seen = true
		}
	}
	if !seen {
		t.Errorf("node header never reached the control plane: %v", ctl.NodeHeadersSeen())
	}

	// A configuration change ends the 304s.
	ctl.SetDomains(edgetest.DomainsResponse{Version: 2, Domains: []edge.Domain{
		edgetest.OssDomain("other.example.com"),
	}})
	before := ctl.NotModifiedCount()
	e.Sync()
	if ctl.NotModifiedCount() != before {
		t.Error("a changed configuration must not be answered 304")
	}
	resp, _ = e.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 404 {
		t.Errorf("removed domain: status %d, want 404", resp.StatusCode)
	}
	resp, _ = e.Get("other.example.com", "/a.ts")
	if resp.StatusCode != 200 {
		t.Errorf("new domain: status %d, want 200", resp.StatusCode)
	}
}

// TestManagerSupervisesRestarts kills the OpenResty process group and
// expects the manager to restart it with a new pid and keep serving.
func TestManagerSupervisesRestarts(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")
	resp, _ := e.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}

	raw, err := os.ReadFile(filepath.Join(e.RunDir(), "nginx.pid"))
	if err != nil {
		t.Fatal(err)
	}
	oldPid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	// The whole process group dies (master and workers), like a crash.
	if err := syscall.Kill(-oldPid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}

	// The supervisor restarts OpenResty (first backoff is 1 s) and
	// pushes the state again; the cache on disk keeps serving.
	deadline := time.Now().Add(15 * time.Second)
	for {
		raw, err := os.ReadFile(filepath.Join(e.RunDir(), "nginx.pid"))
		if err == nil {
			if newPid, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && newPid != oldPid {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("openresty was not restarted after SIGKILL")
		}
		time.Sleep(100 * time.Millisecond)
	}
	deadline = time.Now().Add(15 * time.Second)
	for {
		resp, body := e.Get("vod.example.com", "/a.ts")
		if resp.StatusCode == 200 && string(body) == "hello" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no service after restart: status %d body %q", resp.StatusCode, body)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestManagerUsageAcrossRestart serves a few requests, kills the whole
// OpenResty process group and serves more requests after the supervised
// restart. The usage counters of the data plane drop to zero on the
// restart, so the manager must clear its poll baseline when the start
// succeeds: the reported total must be exactly pre-restart + post-restart,
// never an undercount against the stale baseline.
func TestManagerUsageAcrossRestart(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "0123456789")
	e.Get("vod.example.com", "/a.ts")
	e.Get("vod.example.com", "/a.ts")
	// A first usage poll collected and reported the baseline of 2.
	waitForUsageTotal(t, ctl, 2)

	raw, err := os.ReadFile(filepath.Join(e.RunDir(), "nginx.pid"))
	if err != nil {
		t.Fatal(err)
	}
	oldPid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	// The whole process group dies (master and workers), like a crash;
	// the counters of the replacement start at zero.
	if err := syscall.Kill(-oldPid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		raw, err := os.ReadFile(filepath.Join(e.RunDir(), "nginx.pid"))
		if err == nil {
			if newPid, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && newPid != oldPid {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("openresty was not restarted after SIGKILL")
		}
		time.Sleep(100 * time.Millisecond)
	}
	deadline = time.Now().Add(15 * time.Second)
	for {
		resp, body := e.Get("vod.example.com", "/a.ts")
		if resp.StatusCode == 200 && string(body) == "0123456789" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no service after restart: status %d body %q", resp.StatusCode, body)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Five more requests after the restart: the total must be exactly 8,
	// the 2 before the restart, the readiness probe above (which the data
	// plane counts like any request) and these 5 - whatever poll lands
	// where. The old baseline must not subtract from them.
	for i := 0; i < 5; i++ {
		e.Get("vod.example.com", "/a.ts")
	}
	waitForUsageTotal(t, ctl, 8)
}

// waitForUsageTotal waits until the latest cumulative report for
// vod.example.com carries exactly want requests.
func waitForUsageTotal(t *testing.T, ctl *edgetest.Control, want int64) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	best := int64(0)
	for {
		_, usage, _, _, _, _ := ctl.Snapshot()
		best = 0
		for _, r := range usage {
			if r.DomainName == "vod.example.com" && r.Requests > best {
				best = r.Requests
			}
		}
		if best == want {
			return
		}
		if best > want {
			t.Fatalf("usage overshot: got %d, want exactly %d", best, want)
		}
		if time.Now().After(deadline) {
			t.Fatalf("usage never reached exactly %d requests (last %d)", want, best)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestManagerCloseStopsWhatItStarted proves Close owns the shutdown even
// without a running Run: the loops of a StartBackground-only manager stop
// (part A), a running child is stopped by Close itself (part B), and
// Close is safe to call twice.
func TestManagerCloseStopsWhatItStarted(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Part A: StartBackground without Run. Close must stop the loops.
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	bin := edgetest.FindOpenResty(t)
	dir, err := os.MkdirTemp("/tmp", "ov-edge-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	var cfg edge.Config
	cfg.Engine = edge.EngineOpenresty
	cfg.Server.Openresty = bin
	cfg.Server.Workers = 1
	cfg.Server.Listen = "127.0.0.1:0" // no child starts in part A
	cfg.Cache.Dir = filepath.Join(dir, "cache")
	cfg.Storage.Stores = map[string]storage.StoreConfig{
		"local": {Type: "fs", Root: filepath.Join(dir, "objects")},
	}
	cfg.Storage.Default = "local"
	cfg.ControlPlane.Endpoint = ctl.URL()
	cfg.ControlPlane.InternalToken = edgetest.TestToken
	cfg.ControlPlane.SyncInterval = 100 * time.Millisecond
	cfg.NodeID = "test-node"
	node, err := edge.New(cfg, logger)
	if err != nil {
		t.Fatalf("edge.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	node.StartBackground(ctx)
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, _, domainCalls, _, _, _ := ctl.Snapshot()
		if domainCalls >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the sync loop never polled the control plane")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := node.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_, _, before, _, _, _ := ctl.Snapshot()
	time.Sleep(600 * time.Millisecond)
	_, _, after, _, _, _ := ctl.Snapshot()
	if after != before {
		t.Errorf("the loops still ran after Close: %d -> %d domain calls", before, after)
	}
	done := make(chan error, 1)
	go func() { done <- node.Close() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("the second Close did not return within 10s")
	}
	waitPidGone(t, filepath.Join(filepath.Dir(cfg.Cache.Dir), "run", "nginx.pid"))

	// Part B: a child started through Run is stopped by Close itself,
	// without cancelling the caller's context.
	ctl2 := edgetest.NewControl(t)
	ctl2.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl2)
	e.Put("a.ts", "hello")
	resp, _ := e.Get("vod.example.com", "/a.ts")
	if resp.StatusCode != 200 {
		t.Fatalf("part B: status %d", resp.StatusCode)
	}
	e.Node.Close()
	waitPidGone(t, filepath.Join(e.RunDir(), "nginx.pid"))
}

// waitPidGone polls a pid file until it is gone or its process is dead.
func waitPidGone(t *testing.T, pidFile string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		pid, perr := strconv.Atoi(strings.TrimSpace(string(raw)))
		if perr == nil {
			if p, ferr := os.FindProcess(pid); ferr == nil && p.Signal(syscall.Signal(0)) != nil {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("process from %s is still alive", pidFile)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// waitForUsage waits for the usage loop to collect and report and
// checks the record of vod.example.com.
func waitForUsage(t *testing.T, ctl *edgetest.Control, requests, traffic, hit int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, usage, _, _, _, _ := ctl.Snapshot()
		for _, r := range usage {
			if r.DomainName == "vod.example.com" {
				if r.TenantID != edgetest.TestTenantID || r.NodeID != "test-node" {
					t.Fatalf("usage record = %+v", r)
				}
				if r.Requests >= requests && r.TrafficBytes >= traffic && r.HitBytes >= hit {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			_, usage, _, _, _, _ = ctl.Snapshot()
			t.Fatalf("usage for vod.example.com did not reach %d/%d/%d: %+v", requests, traffic, hit, usage)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestManagerUsageDeltaIsAbsolute checks that a failed report is
// retried with absolute values and that the NodeId rides on every
// record.
func TestManagerUsageDeltaIsAbsolute(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "0123456789")
	e.Get("vod.example.com", "/a.ts")
	e.Get("vod.example.com", "/a.ts")

	// The collection loop polls the data plane and hands the delta to
	// the usage tracker; the report fails while the control plane does.
	ctl.SetFailUsage(true)
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, _, _, _, usageCalls, _ := ctl.Snapshot()
		if usageCalls >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no usage collection happened")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The collected delta is still pending: an explicit report fails.
	if err := e.Node.ReportUsageOnce(context.Background()); err == nil {
		t.Error("usage report should fail while the control plane fails")
	}
	ctl.SetFailUsage(false)
	// The retry carries the same absolute values.
	deadline = time.Now().Add(5 * time.Second)
	for {
		_, usage, _, _, _, _ := ctl.Snapshot()
		if len(usage) >= 1 {
			if usage[0].Requests != 2 || usage[0].TrafficBytes != 20 || usage[0].HitBytes != 10 {
				t.Errorf("usage = %+v, want 2 requests, 20 traffic, 10 hit", usage[0])
			}
			if usage[0].NodeID != "test-node" {
				t.Errorf("usage NodeId = %q", usage[0].NodeID)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no usage was reported")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
