// Package edgetest starts real openresty edge managers against a fake
// VOD control plane for integration tests. Every test gets its own
// runtime directory under /tmp (unix socket paths are short lived and
// length limited) and its own TCP port.
package edgetest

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
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// TestToken is the internal token the fake control plane accepts.
const TestToken = "test-internal-token"

// TestBucket is the object bucket of the fake tenant.
const TestBucket = "ovod-1001"

// TestTenantID is the tenant of every fake domain.
const TestTenantID = 1001

// FindOpenResty locates an OpenResty executable for tests: the
// OPENVAAS_TEST_OPENRESTY environment variable first, then the lookup
// order of the manager spec (server.openresty is passed by the caller).
// Every candidate must be an nginx with the Lua module, like the
// manager verifies; the test skips when none qualifies.
func FindOpenResty(t *testing.T) string {
	t.Helper()
	var candidates []string
	if p := os.Getenv("OPENVAAS_TEST_OPENRESTY"); p != "" {
		candidates = append(candidates, p)
	}
	if p := os.Getenv("OPENVAAS_OPENRESTY"); p != "" {
		candidates = append(candidates, p)
	}
	for _, name := range []string{"openresty", "nginx"} {
		if p, err := exec.LookPath(name); err == nil && p != "" {
			candidates = append(candidates, p)
		}
	}
	candidates = append(candidates,
		"/usr/local/openresty/bin/openresty",
		"/opt/openresty/bin/openresty",
		filepath.Join(".", "bin", "openresty", "bin", "openresty"),
	)
	for i, p := range candidates {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			continue
		}
		out, err := exec.Command(p, "-V").CombinedOutput()
		if err != nil {
			if i == 0 && os.Getenv("OPENVAAS_TEST_OPENRESTY") == p {
				t.Fatalf("OPENVAAS_TEST_OPENRESTY=%s is not runnable: %v", p, err)
			}
			continue
		}
		text := strings.ToLower(string(out))
		if strings.Contains(text, "openresty") || strings.Contains(string(out), "ngx_lua") {
			return p
		}
	}
	t.Skip("OpenResty not found: set OPENVAAS_TEST_OPENRESTY")
	return ""
}

// ---------------------------------------------------------------- control

// DomainsResponse is the reply of GET /internal/edge/domains.
type DomainsResponse struct {
	Version int64         `json:"Version"`
	Domains []edge.Domain `json:"Domains"`
}

// Control is a minimal fake VOD control plane implementing the internal
// edge API, including the node identity behaviors (X-OpenVaaS-Node,
// 304 answers, usage NodeId).
type Control struct {
	mu          sync.Mutex
	domains     DomainsResponse
	tasks       []edge.Task
	acks        []int64
	usage       []edge.UsageRecord
	failDomains bool
	failTasks   bool
	failAck     bool
	failUsage   bool
	domainCalls int
	taskCalls   int
	usageCalls  int
	lastSince   int64
	lastLimit   int
	nodes       []string
	notModified int
	srv         *httptest.Server
}

// NewControl starts the fake control plane.
func NewControl(t *testing.T) *Control {
	t.Helper()
	c := &Control{domains: DomainsResponse{Version: 1}}
	c.srv = httptest.NewServer(http.HandlerFunc(c.serve))
	t.Cleanup(c.srv.Close)
	return c
}

// URL is the endpoint the manager config points at.
func (c *Control) URL() string { return c.srv.URL }

func (c *Control) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Internal-Token") != TestToken {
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
	case "/internal/edge/domains":
		c.domainCalls++
		if c.failDomains {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		// A node that sends its identity and version gets a 304 while
		// the configuration is unchanged.
		if r.Header.Get("X-OpenVaaS-Node") != "" {
			c.nodes = append(c.nodes, r.Header.Get("X-OpenVaaS-Node"))
			if v, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64); err == nil && v != 0 && v == c.domains.Version {
				c.notModified++
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		writeJSON(c.domains)
	case "/internal/edge/tasks":
		c.taskCalls++
		if r.Header.Get("X-OpenVaaS-Node") != "" {
			c.nodes = append(c.nodes, r.Header.Get("X-OpenVaaS-Node"))
		}
		if c.failTasks {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		c.lastSince, c.lastLimit = since, limit
		out := struct {
			Tasks []edge.Task `json:"Tasks"`
			MaxId int64       `json:"MaxId"`
		}{Tasks: []edge.Task{}}
		for _, tk := range c.tasks {
			if tk.Id > since && (limit <= 0 || len(out.Tasks) < limit) {
				out.Tasks = append(out.Tasks, tk)
			}
		}
		writeJSON(out)
	case "/internal/edge/tasks/ack":
		if c.failAck {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		var req struct {
			Ids []int64 `json:"Ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		c.acks = append(c.acks, req.Ids...)
		writeJSON(map[string]bool{"ok": true})
	case "/internal/edge/usage":
		c.usageCalls++
		if c.failUsage {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		var req struct {
			Usage []edge.UsageRecord `json:"Usage"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		c.usage = append(c.usage, req.Usage...)
		writeJSON(map[string]bool{"ok": true})
	default:
		http.NotFound(w, r)
	}
}

// SetDomains replaces the domain configuration.
func (c *Control) SetDomains(resp DomainsResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.domains = resp
}

// AddTasks queues maintenance tasks.
func (c *Control) AddTasks(tasks ...edge.Task) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tasks = append(c.tasks, tasks...)
}

// SetFailDomains toggles a failing domains endpoint.
func (c *Control) SetFailDomains(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failDomains = v
}

// SetFailTasks toggles a failing tasks endpoint.
func (c *Control) SetFailTasks(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failTasks = v
}

// SetFailAck toggles a failing acknowledgement endpoint.
func (c *Control) SetFailAck(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failAck = v
}

// SetFailUsage toggles a failing usage endpoint.
func (c *Control) SetFailUsage(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failUsage = v
}

// Snapshot copies what the fake has recorded.
func (c *Control) Snapshot() (acks []int64, usage []edge.UsageRecord, domainCalls, taskCalls, usageCalls int, since int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]int64(nil), c.acks...), append([]edge.UsageRecord(nil), c.usage...),
		c.domainCalls, c.taskCalls, c.usageCalls, c.lastSince
}

// DomainCount is the number of configured domains.
func (c *Control) DomainCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.domains.Domains)
}

// NodeHeadersSeen returns the X-OpenVaaS-Node values the fake received
// on the internal routes.
func (c *Control) NodeHeadersSeen() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.nodes...)
}

// NotModifiedCount is the number of 304 answers the fake gave.
func (c *Control) NotModifiedCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.notModified
}

// ------------------------------------------------------------------ start

// OssDomain is an enabled oss domain on the local fs store with the
// default TTL rules (all 60 s).
func OssDomain(name string) edge.Domain {
	return edge.Domain{
		DomainName:   name,
		TenantId:     TestTenantID,
		Status:       "Enabled",
		Bucket:       TestBucket,
		Store:        "local",
		OriginType:   "oss",
		CacheExpired: []edge.CacheRule{{Type: "all", TTL: 60}},
	}
}

// Edge is one running openresty manager under test.
type Edge struct {
	t      *testing.T
	Node   edge.Node
	Ctl    *Control
	Store  *storage.FSStore
	cfg    edge.Config
	runDir string
	base   string
	cancel context.CancelFunc
}

// Start launches one manager against ctl with a temporary runtime
// directory, waits for /healthz and registers the cleanup that stops it
// and asserts that no nginx process of this instance survives.
func Start(t *testing.T, cfg edge.Config, ctl *Control) *Edge {
	t.Helper()
	bin := FindOpenResty(t)
	dir, err := os.MkdirTemp("/tmp", "ov-edge-")
	if err != nil {
		t.Fatal(err)
	}
	// Removal runs after the stop check below (cleanups run LIFO).
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	if ctl == nil {
		ctl = NewControl(t)
	}
	if cfg.Engine == "" {
		cfg.Engine = edge.EngineOpenresty
	}
	if len(cfg.Storage.Stores) == 0 {
		root := filepath.Join(dir, "objects")
		cfg.Storage.Stores = map[string]storage.StoreConfig{
			"local": {Type: "fs", Root: root},
		}
		cfg.Storage.Default = "local"
	}
	cfg.Server.Openresty = bin
	cfg.Server.Workers = 1
	if cfg.Cache.Dir == "" {
		cfg.Cache.Dir = filepath.Join(dir, "cache")
	}
	cfg.ControlPlane.Endpoint = ctl.URL()
	cfg.ControlPlane.InternalToken = TestToken
	if cfg.ControlPlane.SyncInterval <= 0 {
		cfg.ControlPlane.SyncInterval = 200 * time.Millisecond
	}
	if cfg.ControlPlane.UsageInterval <= 0 {
		cfg.ControlPlane.UsageInterval = 300 * time.Millisecond
	}
	// The port must be reserved before edge.New: applyDefaults would
	// fill an empty listen with :8082 and every instance would fight
	// over that port.
	if cfg.Server.Listen == "" {
		cfg.Server.Listen = freePort(t)
	}
	if cfg.NodeID == "" {
		cfg.NodeID = "test-node"
	}

	fsRoot := cfg.Storage.Stores[cfg.Storage.Default].Root
	store, err := storage.NewFSStore(cfg.Storage.Default, fsRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureBucket(context.Background(), TestBucket); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	node, err := edge.New(cfg, logger)
	if err != nil {
		t.Fatalf("edge.New: %v", err)
	}
	e := &Edge{
		t:      t,
		Node:   node,
		Ctl:    ctl,
		Store:  store,
		cfg:    cfg,
		runDir: filepath.Join(filepath.Dir(cfg.Cache.Dir), "run"),
		base:   "http://" + cfg.Server.Listen,
	}

	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	done := make(chan error, 1)
	go func() { done <- node.Run(ctx) }()
	t.Cleanup(func() {
		e.Stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Errorf("edge Run did not return within 10s")
		}
		e.assertNoNginx()
	})
	e.waitHealthy()
	e.assertOwnsListenPort()
	// The manager serves persisted state first; make the domain
	// configuration of the fake control plane deterministic before the
	// test body runs.
	if err := node.SyncOnce(context.Background()); err != nil {
		logs, _ := os.ReadFile(filepath.Join(filepath.Dir(cfg.Cache.Dir), "run", "error.log"))
		t.Fatalf("initial sync: %v; openresty error log tail: %s", err, tail(string(logs)))
	}
	e.waitDomains()
	return e
}

// waitDomains polls /healthz until the state mirror holds the domains
// of the fake control plane.
func (e *Edge) waitDomains() {
	e.t.Helper()
	want := fmt.Sprintf(`"domains":%d`, e.Ctl.DomainCount())
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := http.Get(e.base + "/healthz")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if strings.Contains(string(body), want) {
				return
			}
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("state mirror never held %s", want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Stop stops the manager before the test ends (idempotent; the cleanup
// repeats it).
func (e *Edge) Stop() {
	if e.cancel != nil {
		e.cancel()
	}
	_ = e.Node.Close()
}

// FreePort reserves and releases a loopback port. Tests and external
// callers (internal/e2e) use it for listeners they configure themselves.
func FreePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

// freePort is the internal alias of FreePort.
func freePort(t *testing.T) string {
	t.Helper()
	return FreePort(t)
}

// AddrOf reserves a loopback address for a listener a test configures
// itself (the TLS listener of the openresty engine).
func AddrOf(t *testing.T) string {
	t.Helper()
	return FreePort(t)
}

func (e *Edge) waitHealthy() {
	e.t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, err := client.Get(e.base + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			logs, _ := os.ReadFile(filepath.Join(e.runDir, "error.log"))
			e.t.Fatalf("edge did not become healthy: %v; error.log tail: %s", err, tail(string(logs)))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// assertOwnsListenPort fails the test when the nginx of this instance does
// not listen on its port. The port is picked as free and bound by nginx a
// moment later; a test of another package that runs in parallel can take
// it in between, and its answers would then look like ours. Without this
// check such a collision shows up as unrelated assertions failing.
// lsof is optional: where it is not installed nothing is checked.
func (e *Edge) assertOwnsListenPort() {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join(e.runDir, "nginx.pid"))
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return
	}
	_, port, err := net.SplitHostPort(e.cfg.Server.Listen)
	if err != nil {
		return
	}
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		return
	}
	out, _ := exec.Command(lsof, "-nP", "-a", "-p", strconv.Itoa(pid), "-iTCP:"+port, "-sTCP:LISTEN").Output()
	if len(strings.TrimSpace(string(out))) == 0 {
		e.t.Fatalf("the nginx of this instance (pid %d) does not listen on %s: another process took the port between its allocation and the start", pid, e.cfg.Server.Listen)
	}
}

// assertNoNginx polls the pid file of this instance for up to 5 s and
// fails the test while an nginx process is still alive.
func (e *Edge) assertNoNginx() {
	e.t.Helper()
	pidFile := filepath.Join(e.runDir, "nginx.pid")
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return // gone: the data plane shut down
		}
		pid, perr := strconv.Atoi(strings.TrimSpace(string(raw)))
		if perr == nil && !processAlive(pid) {
			return // pid file lingers but the process is dead
		}
		if time.Now().After(deadline) {
			e.t.Errorf("nginx pid %v is still alive after Close", strings.TrimSpace(string(raw)))
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// BaseURL is the http address the manager listens on.
func (e *Edge) BaseURL() string { return e.base }

// Addr is the listen address.
func (e *Edge) Addr() string { return e.cfg.Server.Listen }

// RunDir is the runtime directory of this instance.
func (e *Edge) RunDir() string { return e.runDir }

// Get issues a GET with a custom Host header.
func (e *Edge) Get(host, target string, headers ...map[string]string) (*http.Response, []byte) {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.base+target, nil)
	if err != nil {
		e.t.Fatalf("build request: %v", err)
	}
	req.Host = host
	if len(headers) > 0 {
		for k, v := range headers[0] {
			req.Header.Set(k, v)
		}
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("GET %s (host %s): %v", target, host, err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read body: %v", err)
	}
	resp.Body.Close()
	return resp, body
}

// Put writes an object into the bucket of the fs store.
func (e *Edge) Put(key, body string) {
	e.t.Helper()
	_, err := e.Store.Put(context.Background(), TestBucket, key, strings.NewReader(body), int64(len(body)), storage.PutOptions{})
	if err != nil {
		e.t.Fatal(err)
	}
}

// Sync runs one domain and task sync.
func (e *Edge) Sync() {
	e.t.Helper()
	if err := e.Node.SyncOnce(context.Background()); err != nil {
		e.t.Fatalf("sync: %v", err)
	}
}

// Report runs one usage report.
func (e *Edge) Report() {
	e.t.Helper()
	if err := e.Node.ReportUsageOnce(context.Background()); err != nil {
		e.t.Fatalf("report usage: %v", err)
	}
}

// Config returns the effective configuration of this instance (a
// restart on the same directories reuses Cache.Dir and the storage).
func (e *Edge) Config() edge.Config { return e.cfg }

// tail keeps the last lines of a log.
func tail(s string) string {
	if len(s) > 2000 {
		s = s[len(s)-2000:]
	}
	return strings.TrimSpace(s)
}

// ------------------------------------------------------------------ extras

// Dirs are the on-disk directories of a running instance, handed to
// StartAt so a restart on the same directories can be tested.
type Dirs struct {
	// Cache is the nginx proxy cache directory (its sibling "run" is
	// the runtime directory).
	Cache string
	// Run is the runtime directory of the previous instance.
	Run string
}

// Dirs returns the directories of this instance.
func (e *Edge) Dirs() Dirs {
	return Dirs{Cache: e.cfg.Cache.Dir, Run: e.runDir}
}

// StartAt launches a manager on the directories of a previous instance
// (dirs comes from Edge.Dirs()), so a restart on the same cache and
// runtime directories can be tested. cfg must already carry the storage
// and everything else the restart should keep (Edge.Config() of the
// previous instance). With ctl == nil the configured control plane
// endpoint of cfg is kept untouched and the boot sync is skipped: the
// manager then serves its persisted domains.json, like a control plane
// outage.
func StartAt(t *testing.T, cfg edge.Config, ctl *Control, dirs Dirs) *Edge {
	t.Helper()
	bin := FindOpenResty(t)
	if ctl == nil {
		if cfg.ControlPlane.Endpoint == "" {
			t.Fatal("StartAt without ctl needs cfg.ControlPlane.Endpoint")
		}
	} else {
		cfg.ControlPlane.Endpoint = ctl.URL()
		cfg.ControlPlane.InternalToken = TestToken
	}
	if cfg.Engine == "" {
		cfg.Engine = edge.EngineOpenresty
	}
	if len(cfg.Storage.Stores) == 0 {
		t.Fatal("StartAt needs cfg.Storage configured (reuse Edge.Config())")
	}
	if dirs.Cache == "" {
		t.Fatal("StartAt needs dirs.Cache")
	}
	cfg.Server.Openresty = bin
	cfg.Server.Workers = 1
	cfg.Cache.Dir = dirs.Cache
	if cfg.ControlPlane.SyncInterval <= 0 {
		cfg.ControlPlane.SyncInterval = 200 * time.Millisecond
	}
	if cfg.ControlPlane.UsageInterval <= 0 {
		cfg.ControlPlane.UsageInterval = 300 * time.Millisecond
	}
	// As in Start: the port is reserved before edge.New, whose
	// applyDefaults would otherwise fill an empty listen with :8082.
	if cfg.Server.Listen == "" {
		cfg.Server.Listen = freePort(t)
	}
	if cfg.NodeID == "" {
		cfg.NodeID = "test-node"
	}

	fsRoot := cfg.Storage.Stores[cfg.Storage.Default].Root
	store, err := storage.NewFSStore(cfg.Storage.Default, fsRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureBucket(context.Background(), TestBucket); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	node, err := edge.New(cfg, logger)
	if err != nil {
		t.Fatalf("edge.New: %v", err)
	}
	e := &Edge{
		t:      t,
		Node:   node,
		Ctl:    ctl,
		Store:  store,
		cfg:    cfg,
		runDir: filepath.Join(filepath.Dir(cfg.Cache.Dir), "run"),
		base:   "http://" + cfg.Server.Listen,
	}

	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	done := make(chan error, 1)
	go func() { done <- node.Run(ctx) }()
	t.Cleanup(func() {
		e.Stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Errorf("edge Run did not return within 10s")
		}
		e.assertNoNginx()
	})
	e.waitHealthy()
	e.assertOwnsListenPort()
	if ctl != nil {
		if err := node.SyncOnce(context.Background()); err != nil {
			logs, _ := os.ReadFile(filepath.Join(e.runDir, "error.log"))
			t.Fatalf("initial sync: %v; openresty error log tail: %s", err, tail(string(logs)))
		}
		e.waitDomains()
	}
	return e
}

// Do issues any method with a custom Host header. The target is sent as
// is: no path cleaning, so "/v/../../etc/passwd" and "%2e%2e" reach
// nginx unchanged. headers may be nil.
func (e *Edge) Do(method, host, target string, headers map[string]string) (*http.Response, []byte) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.base+target, nil)
	if err != nil {
		e.t.Fatalf("build %s request %s: %v", method, target, err)
	}
	req.Host = host
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s (host %s): %v", method, target, host, err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read body: %v", err)
	}
	resp.Body.Close()
	return resp, body
}

// Remove deletes an object of the fs store, like the origin object
// disappearing.
func (e *Edge) Remove(key string) {
	e.t.Helper()
	if err := e.Store.Delete(context.Background(), TestBucket, key); err != nil {
		e.t.Fatal(err)
	}
}

// PutBucket writes an object into another bucket of the fs store.
func (e *Edge) PutBucket(bucket, key, body string) {
	e.t.Helper()
	if err := e.Store.EnsureBucket(context.Background(), bucket); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.Store.Put(context.Background(), bucket, key, strings.NewReader(body), int64(len(body)), storage.PutOptions{}); err != nil {
		e.t.Fatal(err)
	}
}

// LogLines returns the access log lines written so far. It requires
// cfg.Log.AccessLog to point at a file (empty means the child writes
// the raw lines to the manager stdout, which the harness cannot read).
func (e *Edge) LogLines() []string {
	if e.cfg.Log.AccessLog == "" {
		return nil
	}
	raw, err := os.ReadFile(e.cfg.Log.AccessLog)
	if err != nil {
		return nil
	}
	var lines []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// WaitLogLines polls the access log file until at least min lines have
// arrived (the access log is flushed once a second) and returns them.
func (e *Edge) WaitLogLines(t *testing.T, min int, timeout time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		lines := e.LogLines()
		if len(lines) >= min {
			return lines
		}
		if time.Now().After(deadline) {
			t.Fatalf("access log never reached %d lines (has %d): %v", min, len(lines), lines)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
