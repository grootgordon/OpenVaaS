package edge_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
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
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// The control plane tests of the Go edge (control_test.go), ported one
// to one to the openresty manager: tasks with generations and preloads,
// paging, usage reporting with absolute retries, the configuration sync,
// the boot and the background loops without a control plane, a purge
// during an in-flight fill and the ownership of cache namespaces,
// maintenance tasks and usage counters.

// t4SequencedConfig keeps the background sync and usage loops quiet:
// these tests drive the loops explicitly, and a background sync racing
// an explicit one would ack the same task twice. Tests that want live
// loops set their own intervals.
func t4SequencedConfig() edge.Config {
	var cfg edge.Config
	cfg.ControlPlane.SyncInterval = 30 * time.Second
	cfg.ControlPlane.UsageInterval = 30 * time.Second
	return cfg
}

// t4WaitUsageRecord polls the fake until a report carries exactly the
// wanted counters for domain (the manager reports absolute values, so a
// later report can only repeat or grow them) and fails when the
// counters overshoot. hour is the lower bound for the bucket.
func t4WaitUsageRecord(t *testing.T, ctl *edgetest.Control, domain string, requests, traffic, hit int64, hour int64, timeout time.Duration) edge.UsageRecord {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var best edge.UsageRecord
	for {
		_, usage, _, _, _, _ := ctl.Snapshot()
		best = edge.UsageRecord{}
		for _, r := range usage {
			if r.DomainName != domain || r.HourTs < hour {
				continue
			}
			if r.Requests == requests && r.TrafficBytes == traffic && r.HitBytes == hit {
				return r
			}
			if r.Requests > best.Requests {
				best = r
			}
		}
		if best.Requests > requests {
			t.Fatalf("usage for %s overshot: %+v, want requests=%d traffic=%d hit=%d", domain, best, requests, traffic, hit)
		}
		if time.Now().After(deadline) {
			t.Fatalf("usage for %s never reached requests=%d traffic=%d hit=%d (last %+v)", domain, requests, traffic, hit, best)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// t4NoUsageGrowth asserts that the fake receives no further successful
// usage reports while nothing is served (the pending set is empty).
func t4NoUsageGrowth(t *testing.T, ctl *edgetest.Control, quiet time.Duration) {
	t.Helper()
	_, usage, _, _, calls, _ := ctl.Snapshot()
	time.Sleep(quiet)
	_, usage2, _, _, calls2, _ := ctl.Snapshot()
	if calls2 != calls || len(usage2) != len(usage) {
		t.Fatalf("usage was reported without traffic: calls %d -> %d, records %d -> %d", calls, calls2, len(usage), len(usage2))
	}
}

// t4WaitBootSyncs waits until the manager's two boot syncs ran: the
// harness's own SyncOnce and the immediate sync Run's StartBackground
// performs before its (here 30 s) ticker. With both done, an explicit
// sync below cannot race a boot sync on the same task page.
func t4WaitBootSyncs(t *testing.T, ctl *edgetest.Control) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, _, domainCalls, _, _, _ := ctl.Snapshot()
		if domainCalls >= 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the boot syncs never ran (domainCalls=%d)", domainCalls)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestTasksOpenresty is control_test.go TestTasks: refresh and dir tasks
// drop their cache entries through the purge generations, a preload
// warms the cache (the next request is a hit) and a missing object
// makes the preload fail silently, "*" applies to every domain, the
// cursor is persisted and old tasks are not executed again, a failed
// acknowledgement leaves the cursor alone with the batch retried, and a
// dir task without a path purges the whole domain.
func TestTasksOpenresty(t *testing.T) {
	t.Parallel()
	ctl := edgetest.NewControl(t)
	domains := []edge.Domain{edgetest.OssDomain("vod.example.com"), edgetest.OssDomain("other.example.com")}
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: domains})
	e := edgetest.Start(t, t4SequencedConfig(), ctl)
	for _, k := range []string{"video/1/a.ts", "video/1/b.ts", "video/2/c.ts", "video/3/d.ts", "video/4/e.ts"} {
		e.Put(k, k)
	}
	// The legacy test counted the origin reads (gets == 8); every
	// answer being a MISS is the observation the new engine offers.
	for _, h := range []string{"vod.example.com", "other.example.com"} {
		for _, p := range []string{"/video/1/a.ts", "/video/1/b.ts", "/video/2/c.ts", "/video/3/d.ts"} {
			resp, _ := e.Do(http.MethodGet, h, p, nil)
			if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "MISS" {
				t.Fatalf("warm up %s%s: status %d X-Cache %q, want 200 MISS", h, p, resp.StatusCode, resp.Header.Get("X-Cache"))
			}
		}
	}

	t4WaitBootSyncs(t, ctl)
	ctl.AddTasks(
		edge.Task{Id: 1, Type: "Refresh", DomainName: "vod.example.com", ObjectPath: "/video/1/a.ts"},
		edge.Task{Id: 2, Type: "Dir", DomainName: "vod.example.com", ObjectPath: "/video/1/"},
		edge.Task{Id: 3, Type: "Preload", DomainName: "vod.example.com", ObjectPath: "/video/3/d.ts"},
		edge.Task{Id: 4, Type: "Preload", DomainName: "vod.example.com", ObjectPath: "/missing.ts"},
		edge.Task{Id: 5, Type: "Refresh", DomainName: "*", ObjectPath: "/video/2/c.ts"},
		edge.Task{Id: 6, Type: "Refresh", DomainName: "unknown.example.com", ObjectPath: "/x"},
		edge.Task{Id: 7, Type: "Preload", DomainName: "vod.example.com", ObjectPath: "/video/4/e.ts"},
	)
	e.Sync()
	acks, _, _, taskCalls, _, since := ctl.Snapshot()
	wantAcks := []int64{1, 2, 3, 4, 5, 6, 7}
	if len(acks) != len(wantAcks) {
		t.Fatalf("acks = %v, want %v", acks, wantAcks)
	}
	for i := range wantAcks {
		if acks[i] != wantAcks[i] {
			t.Fatalf("acks = %v, want %v", acks, wantAcks)
		}
	}
	// The two boot syncs (the harness's and StartBackground's immediate
	// one; the ticker is held back by t4SequencedConfig), then this one.
	if taskCalls != 3 {
		t.Errorf("taskCalls = %d, want 3", taskCalls)
	}
	if since != 0 {
		t.Errorf("since = %d, want 0", since)
	}

	// Refresh and Dir dropped their entries, the "*" refresh dropped c.ts
	// on both domains.
	for _, c := range []struct{ host, path string }{
		{"vod.example.com", "/video/1/a.ts"},
		{"vod.example.com", "/video/1/b.ts"},
		{"vod.example.com", "/video/2/c.ts"},
		{"other.example.com", "/video/2/c.ts"},
	} {
		resp, _ := e.Do(http.MethodGet, c.host, c.path, nil)
		if resp.Header.Get("X-Cache") != "MISS" {
			t.Errorf("purged %s%s: X-Cache %q, want MISS", c.host, c.path, resp.Header.Get("X-Cache"))
		}
	}
	// d.ts was still cached (no fetch), e.ts was fetched by the preload:
	// the next request for each is a HIT. The missing object of task 4
	// made the preload fail silently: task 4 is acked like the others
	// (the legacy e.gets() == 10 counted the one failed fetch and the
	// preload fill; the HITs here are the observation in its place).
	for _, p := range []string{"/video/3/d.ts", "/video/4/e.ts"} {
		resp, _ := e.Do(http.MethodGet, "vod.example.com", p, nil)
		if resp.Header.Get("X-Cache") != "HIT" {
			t.Errorf("preloaded %s: X-Cache %q, want HIT", p, resp.Header.Get("X-Cache"))
		}
	}

	// The cursor is persisted.
	raw, err := os.ReadFile(filepath.Join(e.RunDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		LastTaskId int64 `json:"last_task_id"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st.LastTaskId != 7 {
		t.Errorf("state.json last_task_id = %d, want 7", st.LastTaskId)
	}

	e.Sync()
	acks, _, _, taskCalls, _, since = ctl.Snapshot()
	if len(acks) != 7 {
		t.Errorf("acks after the second sync = %v, want no re-acknowledgements", acks)
	}
	if taskCalls != 4 {
		t.Errorf("taskCalls = %d, want 4", taskCalls)
	}
	if since != 7 {
		t.Errorf("since = %d, want 7", since)
	}

	// A restart on the same directories keeps the cursor and the cache.
	cfg := e.Config()
	dirs := e.Dirs()
	e.Stop()
	ctl2 := edgetest.NewControl(t)
	ctl2.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: domains})
	e2 := edgetest.StartAt(t, cfg, ctl2, dirs)
	acks2, _, _, _, _, since2 := ctl2.Snapshot()
	if len(acks2) != 0 {
		t.Errorf("acks of the fresh control plane = %v, want none", acks2)
	}
	if since2 != 7 {
		t.Errorf("since of the fresh control plane = %d, want the persisted cursor 7", since2)
	}
	resp, _ := e2.Do(http.MethodGet, "vod.example.com", "/video/4/e.ts", nil)
	if resp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("after restart: X-Cache %q, want HIT", resp.Header.Get("X-Cache"))
	}
	e2.Stop()

	// A failed acknowledgement leaves the cursor alone and the batch is
	// retried on the next sync. The task itself already ran (tasks are
	// idempotent), so the entry is gone.
	e3 := edgetest.StartAt(t, cfg, ctl, dirs)
	ctl.SetFailAck(true)
	ctl.AddTasks(edge.Task{Id: 8, Type: "Refresh", DomainName: "vod.example.com", ObjectPath: "/video/4/e.ts"})
	if err := e3.Node.SyncOnce(context.Background()); err == nil {
		t.Error("sync should fail when the acknowledgement fails")
	}
	resp, _ = e3.Do(http.MethodGet, "vod.example.com", "/video/4/e.ts", nil)
	if resp.Header.Get("X-Cache") != "MISS" {
		t.Errorf("after the failed ack: X-Cache %q, want MISS (the task ran)", resp.Header.Get("X-Cache"))
	}
	ctl.SetFailAck(false)
	e3.Sync()
	acks, _, _, _, _, since = ctl.Snapshot()
	if len(acks) != 8 || acks[7] != 8 {
		t.Errorf("acks = %v, want %v", acks, append(wantAcks, 8))
	}
	if since != 7 {
		t.Errorf("since = %d, want 7 (the cursor is advanced only after the ack)", since)
	}
	resp, _ = e3.Do(http.MethodGet, "vod.example.com", "/video/4/e.ts", nil)
	if resp.Header.Get("X-Cache") != "MISS" {
		t.Errorf("after the retried refresh: X-Cache %q, want MISS", resp.Header.Get("X-Cache"))
	}
	e3.Sync()
	_, _, _, _, _, since = ctl.Snapshot()
	if since != 8 {
		t.Errorf("since = %d, want 8 (the cursor moved to the retried task)", since)
	}

	// A Dir task without a path purges the whole domain (the legacy
	// cache.count() == 4, the entries of other.example.com, observed as
	// a vod MISS next to an other HIT).
	ctl.AddTasks(edge.Task{Id: 9, Type: "Dir", DomainName: "vod.example.com"})
	e3.Sync()
	resp, _ = e3.Do(http.MethodGet, "vod.example.com", "/video/3/d.ts", nil)
	if resp.Header.Get("X-Cache") != "MISS" {
		t.Errorf("domain wide dir: X-Cache %q, want MISS", resp.Header.Get("X-Cache"))
	}
	resp, _ = e3.Do(http.MethodGet, "other.example.com", "/video/1/a.ts", nil)
	if resp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("other domain after the vod dir: X-Cache %q, want HIT", resp.Header.Get("X-Cache"))
	}
}

// TestTaskPagingOpenresty is control_test.go TestTaskPaging: 150 tasks
// are pulled, executed and acknowledged over two pages, the poll
// cursors follow the page boundaries and the persisted cursor ends at
// the last task.
func TestTaskPagingOpenresty(t *testing.T) {
	t.Parallel()
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
	}})
	e := edgetest.Start(t, t4SequencedConfig(), ctl)
	for i := 1; i <= 150; i++ {
		ctl.AddTasks(edge.Task{Id: int64(i), Type: "Refresh", DomainName: "vod.example.com", ObjectPath: "/p/" + strconv.Itoa(i) + ".ts"})
	}
	t4WaitBootSyncs(t, ctl)
	e.Sync()
	acks, _, _, taskCalls, _, since := ctl.Snapshot()
	if len(acks) != 150 {
		t.Fatalf("len(acks) = %d, want 150", len(acks))
	}
	if acks[0] != 1 || acks[149] != 150 {
		t.Errorf("acks = [%d ... %d], want [1 ... 150]", acks[0], acks[149])
	}
	// The two boot syncs, then two pages.
	if taskCalls != 4 {
		t.Errorf("taskCalls = %d, want 4", taskCalls)
	}
	if since != 100 {
		t.Errorf("since = %d, want the page boundary 100", since)
	}
	// The persisted cursor replaced lastTaskID: the next poll starts
	// behind the last task.
	e.Sync()
	_, _, _, _, _, since = ctl.Snapshot()
	if since != 150 {
		t.Errorf("since = %d, want 150", since)
	}
}

// TestUsageReportingOpenresty is control_test.go TestUsageReporting:
// per tenant and domain counters with body bytes and hit bytes, nothing
// reported without traffic, a failed report retried with absolute
// values, a revalidated answer counting as hit bytes (the legacy new
// hour bucket needs a fake clock and is replaced by the same bucket
// here), and counters surviving a restart through usage.json.
func TestUsageReportingOpenresty(t *testing.T) {
	t.Parallel()
	hour := time.Now().UTC().Truncate(time.Hour).Unix()
	vod := dtDomain("vod.example.com", 2) // TTL 2s for the revalidation
	other := dtDomain("other.example.com", 60)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{vod, other}})
	var cfg edge.Config
	cfg.ControlPlane.SyncInterval = 30 * time.Second
	cfg.ControlPlane.UsageInterval = 300 * time.Millisecond
	e := edgetest.Start(t, cfg, ctl)
	e.Put("a.ts", "0123456789")

	// MISS 10 bytes, HIT 10, ranged HIT 4, a 404 body of 17 bytes
	// travels chunked and counts its 11 framing bytes (28 on the wire,
	// see TestDomainRoutingOpenresty), an unknown domain is not counted,
	// other.example.com MISS 10.
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts", nil); resp.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("first GET: X-Cache %q", resp.Header.Get("X-Cache"))
	}
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts", nil); resp.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("second GET: X-Cache %q", resp.Header.Get("X-Cache"))
	}
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts", map[string]string{"Range": "bytes=0-3"}); resp.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("ranged GET: X-Cache %q", resp.Header.Get("X-Cache"))
	}
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/missing.ts", nil); resp.StatusCode != 404 {
		t.Fatalf("missing: status %d", resp.StatusCode)
	}
	if resp, _ := e.Do(http.MethodGet, "unknown.example.com", "/a.ts", nil); resp.StatusCode != 404 {
		t.Fatalf("unknown domain: status %d", resp.StatusCode)
	}
	if resp, _ := e.Do(http.MethodGet, "other.example.com", "/a.ts", nil); resp.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("other domain: X-Cache %q", resp.Header.Get("X-Cache"))
	}

	// The usage loop collects and reports on its own interval.
	r := t4WaitUsageRecord(t, ctl, "other.example.com", 1, 10, 0, hour, 8*time.Second)
	if r.TenantID != edgetest.TestTenantID {
		t.Errorf("other tenant = %d", r.TenantID)
	}
	r = t4WaitUsageRecord(t, ctl, "vod.example.com", 4, 52, 14, hour, 8*time.Second)
	if r.TenantID != edgetest.TestTenantID {
		t.Errorf("vod tenant = %d", r.TenantID)
	}

	// Nothing changed: nothing is sent.
	t4NoUsageGrowth(t, ctl, 1200*time.Millisecond)

	// A failed report is retried later with absolute values.
	ctl.SetFailUsage(true)
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts", nil); resp.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("fifth GET: X-Cache %q", resp.Header.Get("X-Cache"))
	}
	_, _, _, _, usageCalls, _ := ctl.Snapshot()
	deadline := time.Now().Add(8 * time.Second)
	for {
		_, _, _, _, calls, _ := ctl.Snapshot()
		if calls > usageCalls {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the failing report was never attempted")
		}
		time.Sleep(50 * time.Millisecond)
	}
	ctl.SetFailUsage(false)
	r = t4WaitUsageRecord(t, ctl, "vod.example.com", 5, 62, 24, hour, 8*time.Second)
	if r.TrafficBytes != 62 || r.HitBytes != 24 {
		t.Errorf("retry record = %+v, want the absolute values 5/62/24", r)
	}

	// A revalidated answer counts as hit bytes (the legacy advanced the
	// fake clock into a new hour bucket, which a real clock cannot do:
	// the same bucket receives the revalidated request here).
	time.Sleep(poTTLWait)
	resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts", nil)
	if resp.Header.Get("X-Cache") != "REVALIDATED" {
		t.Fatalf("revalidation: X-Cache %q, want REVALIDATED", resp.Header.Get("X-Cache"))
	}
	r = t4WaitUsageRecord(t, ctl, "vod.example.com", 6, 72, 34, hour, 8*time.Second)
	if r.HourTs < hour {
		t.Errorf("HourTs = %d, want the current hour bucket", r.HourTs)
	}

	// Counters survive a restart and are reported again (usage.json in
	// the runtime directory; the legacy report() calls are the loop of
	// the restarted manager here).
	cfg2 := e.Config()
	dirs := e.Dirs()
	e.Stop()
	ctl2 := edgetest.NewControl(t)
	// The same domain configuration: the restarted manager answers its
	// first poll with the persisted version and keeps serving it.
	ctl2.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{vod, other}})
	e2 := edgetest.StartAt(t, cfg2, ctl2, dirs)
	deadline = time.Now().Add(8 * time.Second)
	for {
		_, usage, _, _, _, _ := ctl2.Snapshot()
		if len(usage) == 2 {
			ok := (usage[0].DomainName == "other.example.com" && usage[0].Requests == 1 && usage[0].TrafficBytes == 10 && usage[0].HitBytes == 0 &&
				usage[1].DomainName == "vod.example.com" && usage[1].Requests == 6 && usage[1].TrafficBytes == 72 && usage[1].HitBytes == 34) ||
				(usage[1].DomainName == "other.example.com" && usage[1].Requests == 1 && usage[1].TrafficBytes == 10 && usage[1].HitBytes == 0 &&
					usage[0].DomainName == "vod.example.com" && usage[0].Requests == 6 && usage[0].TrafficBytes == 72 && usage[0].HitBytes == 34)
			if ok {
				break
			}
			t.Fatalf("restart usage = %+v, want other 1/10/0 and vod 6/72/34", usage)
		}
		if time.Now().After(deadline) {
			t.Fatalf("restart usage never arrived: %+v", func() []edge.UsageRecord {
				_, u, _, _, _, _ := ctl2.Snapshot()
				return u
			}())
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Nothing new is served: nothing new is reported.
	t4NoUsageGrowth(t, ctl2, 1200*time.Millisecond)
	e2.Stop()
}

// TestConfigSyncOpenresty is control_test.go TestConfigSync: the domain
// set is replaced, a failing control plane keeps the last
// configuration, the edge recovers on the next sync, a restart while
// the control plane is unreachable serves the persisted configuration,
// and a rejected internal token is a sync failure like any other.
func TestConfigSyncOpenresty(t *testing.T) {
	t.Parallel()
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("a.example.com"),
	}})
	e := edgetest.Start(t, t4SequencedConfig(), ctl)
	e.Put("a.ts", "hello")
	e.Put("b.ts", "hello")
	if resp, _ := e.Do(http.MethodGet, "a.example.com", "/a.ts", nil); resp.StatusCode != 200 {
		t.Fatalf("a.example.com: status %d", resp.StatusCode)
	}
	if resp, _ := e.Do(http.MethodGet, "b.example.com", "/a.ts", nil); resp.StatusCode != 404 {
		t.Fatalf("b.example.com before the sync: status %d, want 404", resp.StatusCode)
	}

	// The domain set is replaced (the legacy asserted the in process
	// table version; the routing below is the observation the new
	// engine offers).
	ctl.SetDomains(edgetest.DomainsResponse{Version: 2, Domains: []edge.Domain{
		edgetest.OssDomain("b.example.com"),
	}})
	e.Sync()
	if resp, _ := e.Do(http.MethodGet, "a.example.com", "/a.ts", nil); resp.StatusCode != 404 {
		t.Errorf("removed domain: status %d, want 404", resp.StatusCode)
	}
	if resp, _ := e.Do(http.MethodGet, "b.example.com", "/a.ts", nil); resp.StatusCode != 200 {
		t.Errorf("new domain: status %d, want 200", resp.StatusCode)
	}

	// A failing control plane keeps the last configuration.
	ctl.SetFailDomains(true)
	if err := e.Node.SyncOnce(context.Background()); err == nil {
		t.Error("sync should fail when the control plane returns 500")
	}
	if resp, _ := e.Do(http.MethodGet, "b.example.com", "/a.ts", nil); resp.StatusCode != 200 {
		t.Errorf("failing control plane: status %d, want the last configuration 200", resp.StatusCode)
	}

	// It recovers on the next sync.
	ctl.SetFailDomains(false)
	off := edgetest.OssDomain("b.example.com")
	off.Status = "Disabled"
	ctl.SetDomains(edgetest.DomainsResponse{Version: 3, Domains: []edge.Domain{off}})
	e.Sync()
	if resp, body := e.Do(http.MethodGet, "b.example.com", "/a.ts", nil); resp.StatusCode != 403 {
		t.Errorf("disabled domain: status %d body %q, want 403", resp.StatusCode, body)
	}

	// A restart while the control plane is unreachable serves the
	// persisted configuration.
	cfg := e.Config()
	cfg.ControlPlane.Endpoint = "http://127.0.0.1:1" // nothing listens there
	dirs := e.Dirs()
	e.Stop()
	e2 := edgetest.StartAt(t, cfg, nil, dirs)
	if resp, _ := e2.Do(http.MethodGet, "b.example.com", "/a.ts", nil); resp.StatusCode != 403 {
		t.Errorf("restart without a control plane: status %d, want the persisted configuration 403", resp.StatusCode)
	}
	e2.Stop()

	// A rejected token is a sync failure like any other: an instance
	// with a wrong token cannot sync and keeps serving the persisted
	// configuration (the legacy flipped the token of a running edge,
	// which the manager builds once at start; a restart with the wrong
	// token is the same observable state).
	ctl3 := edgetest.NewControl(t)
	ctl3.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("a.example.com"),
	}})
	eA := edgetest.Start(t, t4SequencedConfig(), ctl3)
	eA.Put("a.ts", "hello")
	if resp, _ := eA.Do(http.MethodGet, "a.example.com", "/a.ts", nil); resp.StatusCode != 200 {
		t.Fatalf("token scenario: status %d", resp.StatusCode)
	}
	wrongCfg := eA.Config()
	wrongCfg.ControlPlane.InternalToken = "wrong-token"
	dirsA := eA.Dirs()
	eA.Stop()
	eB := edgetest.StartAt(t, wrongCfg, nil, dirsA)
	if err := eB.Node.SyncOnce(context.Background()); err == nil {
		t.Error("sync should fail with a wrong internal token")
	}
	if resp, _ := eB.Do(http.MethodGet, "a.example.com", "/a.ts", nil); resp.StatusCode != 200 {
		t.Errorf("wrong token: status %d, want the last configuration 200", resp.StatusCode)
	}
}

// TestBootWithoutControlPlaneOpenresty is control_test.go
// TestBootWithoutControlPlane: the manager starts, serves and shuts
// down cleanly while nothing answers on the control plane endpoint.
func TestBootWithoutControlPlaneOpenresty(t *testing.T) {
	t.Parallel()
	bin := edgetest.FindOpenResty(t)
	// Unix sockets need a short path; t.TempDir() is too long on macOS.
	dir, err := os.MkdirTemp("/tmp", "ov-edge-nocp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cfg := edge.DefaultConfig(dir)
	cfg.Server.Openresty = bin
	cfg.Server.Workers = 1
	cfg.Server.Listen = "127.0.0.1:" + freePortForTest(t)
	cfg.ControlPlane.Endpoint = "http://127.0.0.1:1" // nothing listens there
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	node, err := edge.New(cfg, logger)
	if err != nil {
		t.Fatalf("New must succeed without a control plane: %v", err)
	}
	t.Cleanup(func() { _ = node.Close() })

	runCtx, cancelRun := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- node.Run(runCtx) }()

	// The data plane serves once the manager pushed its (empty)
	// persisted state: an unknown domain answers 404. While it is
	// starting, the answer is 503 (TestStartupAnswersServiceUnavailable
	// covers that window in detail).
	deadline := time.Now().Add(20 * time.Second)
	sawReady := false
	for time.Now().Before(deadline) {
		resp, err := getRaw(node.Addr(), "vod.example.com", "/a.ts")
		if err != nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			sawReady = true
			break
		}
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("status %d during boot, want 503 then 404", resp.StatusCode)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawReady {
		t.Fatal("the data plane never served the empty persisted state")
	}

	cancelRun()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not shut down")
	}
	waitPidGone(t, filepath.Join(filepath.Dir(cfg.Cache.Dir), "run", "nginx.pid"))
}

// TestBackgroundLoopsAndRunOpenresty is control_test.go
// TestBackgroundLoopsAndRun: with short intervals the sync and usage
// loops run on their own while Run serves, and Run returns nil on
// cancel.
func TestBackgroundLoopsAndRunOpenresty(t *testing.T) {
	t.Parallel()
	// The boot probe domain is configured on this fake control plane
	// only: a request answered 200 proves the edge under test is ours.
	// It is needed because freePortForTest closes its listener before
	// Run binds, and a parallel test can claim the port in between; the
	// probe object then belongs to that thief's store and domain, and
	// the attempt is discarded and retried on a fresh port.
	const probeDomain = "bgloops-owner.example.com"
	const probeBody = "bgloops-owner"
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		edgetest.OssDomain("vod.example.com"),
		edgetest.OssDomain(probeDomain),
	}})
	bin := edgetest.FindOpenResty(t)
	client := &http.Client{Timeout: 2 * time.Second}

	var (
		listen    string
		runDir    string
		cancelRun context.CancelFunc
		done      chan error
	)
	for attempt := 1; ; attempt++ {
		dir, err := os.MkdirTemp("/tmp", "ov-edge-loops-")
		if err != nil {
			t.Fatal(err)
		}
		var cfg edge.Config
		cfg.Engine = edge.EngineOpenresty
		cfg.Server.Openresty = bin
		cfg.Server.Workers = 1
		cfg.Server.Listen = "127.0.0.1:" + freePortForTest(t)
		cfg.Cache.Dir = filepath.Join(dir, "cache")
		cfg.Storage.Stores = map[string]storage.StoreConfig{
			"local": {Type: "fs", Root: filepath.Join(dir, "objects")},
		}
		cfg.Storage.Default = "local"
		cfg.ControlPlane.Endpoint = ctl.URL()
		cfg.ControlPlane.InternalToken = edgetest.TestToken
		cfg.ControlPlane.SyncInterval = 20 * time.Millisecond
		cfg.ControlPlane.UsageInterval = 20 * time.Millisecond
		cfg.NodeID = "test-node"
		// Warnings and errors of the manager are test output; the
		// manager logs at Info otherwise.
		logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
		n, err := edge.New(cfg, logger)
		if err != nil {
			t.Fatalf("edge.New: %v", err)
		}
		store, err := storage.NewFSStore("local", filepath.Join(dir, "objects"))
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		if err := store.EnsureBucket(ctx, edgetest.TestBucket); err != nil {
			t.Fatal(err)
		}
		body := "hello"
		if _, err := store.Put(ctx, edgetest.TestBucket, "a.ts", strings.NewReader(body), int64(len(body)), storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Put(ctx, edgetest.TestBucket, "owner-probe.ts", strings.NewReader(probeBody), int64(len(probeBody)), storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}

		runCtx, cancel := context.WithCancel(context.Background())
		d := make(chan error, 1)
		go func() { d <- n.Run(runCtx) }()

		// Boot: /healthz answers 200 once the state is pushed, then the
		// probe domain must serve our object. Without the probe match
		// the port was taken by another test's edge.
		mine := false
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			resp, err := client.Get("http://" + cfg.Server.Listen + "/healthz")
			if err != nil || resp.StatusCode != 200 {
				if resp != nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
				time.Sleep(10 * time.Millisecond)
				continue
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			req, err := http.NewRequest(http.MethodGet, "http://"+cfg.Server.Listen+"/owner-probe.ts", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = probeDomain
			pr, err := client.Do(req)
			if err != nil {
				t.Fatalf("GET probe: %v", err)
			}
			pb, _ := io.ReadAll(pr.Body)
			pr.Body.Close()
			if pr.StatusCode == 200 && string(pb) == probeBody {
				mine = true
				break
			}
			break // serving, but not our edge: retry on a fresh port
		}
		if mine {
			listen = cfg.Server.Listen
			runDir = filepath.Join(filepath.Dir(cfg.Cache.Dir), "run")
			cancelRun, done = cancel, d
			t.Cleanup(func() { _ = n.Close() })
			break
		}
		cancel()
		_ = n.Close()
		select {
		case <-d:
		case <-time.After(20 * time.Second):
			t.Fatal("a discarded attempt did not shut down")
		}
		if attempt >= 3 {
			t.Fatal("the edge never booted on a port of its own (3 attempts)")
		}
	}

	// The background loops sync domains and report usage on their own.
	req, err := http.NewRequest(http.MethodGet, "http://"+listen+"/a.ts", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "vod.example.com"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /a.ts: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	deadline := time.Now().Add(8 * time.Second)
	for {
		_, usage, domainCalls, _, usageCalls, _ := ctl.Snapshot()
		if domainCalls >= 3 && usageCalls >= 1 && len(usage) >= 1 {
			requests := int64(0)
			for _, r := range usage {
				if r.DomainName == "vod.example.com" {
					requests = r.Requests
				}
			}
			if requests == 1 {
				break
			}
			if requests > 1 {
				t.Fatalf("usage overshot: %v", usage)
			}
		}
		if time.Now().After(deadline) {
			_, usage, domainCalls, _, usageCalls, _ := ctl.Snapshot()
			t.Fatalf("background loops did not run: domainCalls=%d usageCalls=%d usage=%v", domainCalls, usageCalls, usage)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancelRun()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not shut down")
	}
	waitPidGone(t, filepath.Join(runDir, "nginx.pid"))
}

// TestPurgeDuringFillOpenresty is control_test.go TestPurgeDuringFill:
// a purge while a fill is in flight leaves the served answer untouched,
// but the in-flight copy is not reusable afterwards. The legacy read
// the cache index and its temp files; the next request answering MISS
// is the observation the new engine offers.
func TestPurgeDuringFillOpenresty(t *testing.T) {
	t.Parallel()
	var (
		mu      sync.Mutex
		hits    int
		release = make(chan struct{})
		started = make(chan struct{}, 1)
	)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			// The size decision probes unknown keys with a HEAD; the
			// probe neither blocks nor counts (like the fake origins of
			// the cache tests).
			w.Header().Set("Content-Length", "11")
			return
		}
		mu.Lock()
		hits++
		mu.Unlock()
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		_, _ = w.Write([]byte("old content"))
	}))
	defer origin.Close()
	d := dtSelfDomain("self.example.com", 60, origin.URL)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	var cfg edge.Config
	cfg.ControlPlane.SyncInterval = 30 * time.Second
	cfg.ControlPlane.UsageInterval = 30 * time.Second
	cfg.AllowPrivateOrigins = true // the fake origin listens on 127.0.0.1
	e := edgetest.Start(t, cfg, ctl)

	type result struct {
		status int
		body   string
	}
	resCh := make(chan result, 1)
	go func() {
		resp, got := e.Do(http.MethodGet, "self.example.com", "/v/a.ts", nil)
		resCh <- result{status: resp.StatusCode, body: string(got)}
	}()
	<-started
	// The object is purged while it is being fetched: the response is
	// still served, but the in-flight copy must not land in the cache.
	ctl.AddTasks(edge.Task{Id: 1, Type: "Refresh", DomainName: "self.example.com", ObjectPath: "/v/a.ts"})
	e.Sync()
	close(release)
	res := <-resCh
	if res.status != 200 || res.body != "old content" {
		t.Fatalf("in-flight answer: status %d body %q, want 200 old content", res.status, res.body)
	}
	resp, got := e.Do(http.MethodGet, "self.example.com", "/v/a.ts", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "MISS" || string(got) != "old content" {
		t.Errorf("after the purge: status %d X-Cache %q body %q, want a fresh MISS", resp.StatusCode, resp.Header.Get("X-Cache"), got)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 2 {
		t.Errorf("the origin served %d requests, want 2 (the in-flight fill and the post purge fetch)", hits)
	}
}

// TestCacheAndMaintenanceFollowOwnerOpenresty is control_test.go
// TestCacheAndMaintenanceFollowOwner: a domain that changes hands gets
// a fresh cache namespace, a task of the previous owner does not purge
// it, and the usage counters of both owners stay separate.
func TestCacheAndMaintenanceFollowOwnerOpenresty(t *testing.T) {
	t.Parallel()
	hour := time.Now().UTC().Truncate(time.Hour).Unix()
	d := edgetest.OssDomain("vod.example.com")
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	var cfg edge.Config
	cfg.ControlPlane.SyncInterval = 30 * time.Second
	cfg.ControlPlane.UsageInterval = 300 * time.Millisecond
	e := edgetest.Start(t, cfg, ctl)
	e.Put("same.ts", "old")
	resp, _ := e.Do(http.MethodGet, d.DomainName, "/same.ts", nil)
	if resp.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("first owner: X-Cache %q, want MISS", resp.Header.Get("X-Cache"))
	}
	e.Put("same.ts", "new")
	d.TenantId = 1002
	ctl.SetDomains(edgetest.DomainsResponse{Version: 2, Domains: []edge.Domain{d}})
	e.Sync()
	resp, body := e.Do(http.MethodGet, d.DomainName, "/same.ts", nil)
	if resp.Header.Get("X-Cache") != "MISS" || string(body) != "new" {
		t.Fatalf("new owner: X-Cache %q body %q, want a MISS from the fresh namespace", resp.Header.Get("X-Cache"), body)
	}
	// The task of the previous owner does not purge the new namespace.
	ctl.AddTasks(edge.Task{Id: 1, TenantID: 1001, Type: "Refresh", DomainName: d.DomainName, ObjectPath: "/same.ts"})
	e.Sync()
	resp, _ = e.Do(http.MethodGet, d.DomainName, "/same.ts", nil)
	if resp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("task of the previous owner: X-Cache %q, want HIT", resp.Header.Get("X-Cache"))
	}
	// The usage counters of both accounts stay separate.
	deadline := time.Now().Add(8 * time.Second)
	for {
		_, rows, _, _, _, _ := ctl.Snapshot()
		tenants := map[int64]bool{}
		for _, r := range rows {
			if r.DomainName == "vod.example.com" && r.HourTs >= hour {
				tenants[r.TenantID] = true
			}
		}
		if tenants[1001] && tenants[1002] {
			break
		}
		if time.Now().After(deadline) {
			_, rows, _, _, _, _ = ctl.Snapshot()
			t.Fatalf("usage counters combined across accounts or incomplete: %+v", rows)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
