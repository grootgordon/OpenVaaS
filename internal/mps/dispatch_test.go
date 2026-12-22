package mps

import (
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/redisx"
)

// The queue dispatch tests need a real Redis server
// (OPENVAAS_TEST_REDIS_ADDR, see scripts/test-redis.sh). Every test uses its
// own key prefix, so runs against a shared server cannot interfere.

func requireRedis(t *testing.T) string {
	t.Helper()
	addr := testenv.RedisAddr()
	if addr == "" {
		t.Skip("OPENVAAS_TEST_REDIS_ADDR is not set; run scripts/test-redis.sh")
	}
	return addr
}

type queueEnv struct {
	*testEnv
	queue  JobQueue
	prefix string
}

func newQueueMPS(t *testing.T, roles []string, withWorker bool, tune ...func(*Config)) *queueEnv {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.Database = testenv.Database(t, filepath.Join(dir, "mps.db"))
	cfg.Storage.Stores["local"] = testStoreConfig(t, dir)
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Roles = roles
	cfg.Worker.Enabled = withWorker
	cfg.Worker.Concurrency = 2
	cfg.Worker.LeaseDuration = 3 * time.Second
	cfg.Worker.HeartbeatInterval = 100 * time.Millisecond
	cfg.Worker.FallbackPollInterval = 200 * time.Millisecond
	cfg.Dispatch.Mode = DispatchModeQueue
	cfg.Dispatch.Redis.Addr = requireRedis(t)
	cfg.Dispatch.Redis.Password = testenv.RedisPassword()
	cfg.Dispatch.QueuePrefix = fmt.Sprintf("openvaas:test:%d:%s:", time.Now().UnixNano(), strings.ReplaceAll(t.Name(), "/", "_"))
	cfg.Dispatch.Interval = 20 * time.Millisecond
	cfg.Dispatch.ReconcileInterval = 50 * time.Millisecond
	cfg.Dispatch.ReconcileAfter = 150 * time.Millisecond
	cfg.Dispatch.WorkerStaleAfter = 3 * time.Second // wide margin: a loaded machine must not make a healthy ghost look stale
	cfg.Callback.Interval = 100 * time.Millisecond
	for _, f := range tune {
		f(&cfg)
	}

	srv, err := New(cfg, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv.StartBackground(ctx)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		cancel()
		ts.Close()
		srv.Close()
	})
	return &queueEnv{
		testEnv: &testEnv{
			srv: srv, ts: ts,
			client: openapi.NewClient(ts.URL, demoAK, demoSK, APIVersion),
			root:   openapi.NewClient(ts.URL, rootAK, rootSK, APIVersion),
			store:  srv.stores.Default(), bucket: "mps-1001", tenant: 1001,
		},
		queue:  srv.queue,
		prefix: cfg.Dispatch.QueuePrefix,
	}
}

// startWorker runs a dedicated worker of the given capability class until
// the test ends.
func (q *queueEnv) startWorker(t *testing.T, id, class string) *Worker {
	t.Helper()
	w := q.newWorker(t, id, class)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = w.Run(ctx) }()
	return w
}

func (q *queueEnv) newWorker(t *testing.T, id, class string) *Worker {
	t.Helper()
	env := "OPENVAAS_TEST_CAPABILITY_" + strings.ToUpper(strings.ReplaceAll(id, "-", "_"))
	t.Setenv(env, "")
	work := filepath.Join(t.TempDir(), "work")
	runner := ffmpeg.NewRunner("ffmpeg", "ffprobe", work)
	runner.Logger = testLogger()
	return NewWorker(WorkerConfig{
		ID: id, WorkDir: work, Concurrency: 2, PollInterval: 50 * time.Millisecond,
		LeaseDuration: 3 * time.Second, MaxAttempts: 3, Queue: q.queue,
		FallbackPoll: 200 * time.Millisecond, HeartbeatInterval: 100 * time.Millisecond,
		Capability: CapabilityConfig{LabelEnv: env, DefaultClass: class},
	}, q.srv.store, q.srv.svc, q.srv.stores, runner, testLogger(), q.srv.metrics)
}

// ghost is a registered worker that never takes jobs.
type ghost struct {
	setStatus func(string)
}

// ghostWorker registers a worker that never takes jobs and keeps its
// heartbeat fresh until the test ends. It gives the dispatcher capacity
// without anything consuming the queue, so a test can observe the queue
// itself. (Without a healthy worker the dispatcher enqueues nothing.) The
// returned ghost can be switched to draining.
func (q *queueEnv) ghostWorker(t *testing.T, id, class string) *ghost {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var mu sync.Mutex
	status := WorkerNormal
	beat := func() {
		mu.Lock()
		st := status
		mu.Unlock()
		if err := q.srv.store.HeartbeatWorker(ctx, WorkerRegistration{
			ID: id, CapabilityClass: class, Concurrency: 2, Status: st,
		}); err != nil && ctx.Err() == nil {
			t.Errorf("ghost heartbeat: %v", err)
		}
	}
	beat()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
				beat()
			}
		}
	}()
	return &ghost{setStatus: func(s string) {
		mu.Lock()
		status = s
		mu.Unlock()
		beat()
	}}
}

func (q *queueEnv) submitMediaInfo(t *testing.T, object string, extra map[string]any) string {
	t.Helper()
	params := map[string]any{"Input": map[string]any{"Bucket": q.bucket, "Object": object}}
	for k, v := range extra {
		params[k] = v
	}
	out := q.do(t, q.client, "SubmitMediaInfoJob", params)
	return out["Job"].(map[string]any)["JobId"].(string)
}

func (q *queueEnv) jobState(t *testing.T, id string) map[string]any {
	t.Helper()
	out := q.do(t, q.client, "QueryJob", map[string]any{"JobId": id})
	return out["Job"].(map[string]any)
}

func (q *queueEnv) queueLen(t *testing.T, class string) int64 {
	t.Helper()
	n, err := q.queue.Len(context.Background(), class)
	if err != nil {
		t.Fatalf("queue length: %v", err)
	}
	return n
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// ---------------------------------------------------------------- end to end

func TestQueueDispatchEndToEnd(t *testing.T) {
	q := newQueueMPS(t, nil, true)
	q.uploadSample(t, "input/sample.mp4")

	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		ids = append(ids, q.submitMediaInfo(t, "input/sample.mp4", nil))
	}
	for _, id := range ids {
		job := q.waitJob(t, q.client, id)
		if attempts, _ := job["Attempts"].(float64); attempts != 1 {
			t.Errorf("job %s attempts = %v, want 1", id, job["Attempts"])
		}
	}
	waitFor(t, "the queue to drain", func() bool { return q.queueLen(t, DefaultCapabilityClass) == 0 })

	// The embedded worker registered itself and stayed healthy.
	workers, err := q.srv.store.OnlineWorkers(context.Background(), time.Now().Add(-time.Second).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 1 || workers[0].CapabilityClass != DefaultCapabilityClass || workers[0].Status != WorkerNormal {
		t.Fatalf("worker registry = %+v", workers)
	}
}

// ---------------------------------------------------------------- claiming

func TestQueueDuplicateIDsAreHarmless(t *testing.T) {
	q := newQueueMPS(t, []string{RoleAPI, RoleReaper, RoleNotifier, RoleWorkflow}, false)
	q.uploadSample(t, "input/sample.mp4")
	id := q.submitMediaInfo(t, "input/sample.mp4", nil)

	// The same id three times: only one claim can win.
	for i := 0; i < 3; i++ {
		if err := q.queue.Push(context.Background(), DefaultCapabilityClass, id); err != nil {
			t.Fatal(err)
		}
	}
	q.startWorker(t, "w1", DefaultCapabilityClass)

	job := q.waitJob(t, q.client, id)
	if attempts, _ := job["Attempts"].(float64); attempts != 1 {
		t.Fatalf("attempts = %v, want 1: the job must run exactly once", job["Attempts"])
	}
}

func TestQueueClaimFailuresAreDiscarded(t *testing.T) {
	ctx := context.Background()
	q := newQueueMPS(t, []string{RoleAPI, RoleReaper, RoleNotifier, RoleWorkflow}, false)
	q.uploadSample(t, "input/sample.mp4")

	// (a) canceled while waiting
	canceled := q.submitMediaInfo(t, "input/sample.mp4", nil)
	q.do(t, q.client, "CancelJob", map[string]any{"JobId": canceled})

	// (b) pipeline paused after submission
	pipe := q.do(t, q.client, "AddPipeline", map[string]any{"Name": "paused-later"})
	pipeID := pipe["Pipeline"].(map[string]any)["PipelineId"].(string)
	paused := q.submitMediaInfo(t, "input/sample.mp4", map[string]any{"PipelineId": pipeID})
	q.do(t, q.client, "UpdatePipeline", map[string]any{"PipelineId": pipeID, "State": PipelinePaused})

	// (c) already claimed by somebody else
	taken := q.submitMediaInfo(t, "input/sample.mp4", nil)
	owner, err := q.srv.store.ClaimJobByID(ctx, taken, "other-worker", time.Minute)
	if err != nil || owner == nil {
		t.Fatalf("pre-claim: %v %v", owner, err)
	}
	if owner.Attempts != 1 || owner.State != StateTranscoding || owner.WorkerID != "other-worker" {
		t.Fatalf("claimed job = attempts %d, state %s, worker %s", owner.Attempts, owner.State, owner.WorkerID)
	}
	// A second claim of the same id gets nothing.
	if again, err := q.srv.store.ClaimJobByID(ctx, taken, "w1", time.Minute); err != nil || again != nil {
		t.Fatalf("second claim = %v, %v; want nil", again, err)
	}

	for _, id := range []string{canceled, paused, taken} {
		if err := q.queue.Push(ctx, DefaultCapabilityClass, id); err != nil {
			t.Fatal(err)
		}
	}

	// A good id behind them proves the worker keeps going.
	good := q.submitMediaInfo(t, "input/sample.mp4", nil)
	if err := q.queue.Push(ctx, DefaultCapabilityClass, good); err != nil {
		t.Fatal(err)
	}
	q.startWorker(t, "w1", DefaultCapabilityClass)
	q.waitJob(t, q.client, good)

	if s := q.jobState(t, canceled)["State"]; s != StateCanceled {
		t.Errorf("canceled job state = %v", s)
	}
	if s := q.jobState(t, paused)["State"]; s != StateSubmitted {
		t.Errorf("job of a paused pipeline state = %v, want %s", s, StateSubmitted)
	}
	if s := q.jobState(t, taken)["State"]; s != StateTranscoding {
		t.Errorf("pre-claimed job state = %v, want %s", s, StateTranscoding)
	}
	if n := q.queueLen(t, DefaultCapabilityClass); n != 0 {
		t.Errorf("queue still holds %d ids", n)
	}
}

// ---------------------------------------------------------------- reconciliation

func TestQueueReconcileAfterQueueLoss(t *testing.T) {
	ctx := context.Background()
	q := newQueueMPS(t, []string{RoleAPI, RoleDispatcher, RoleReaper, RoleNotifier, RoleWorkflow}, false)
	q.uploadSample(t, "input/sample.mp4")
	q.ghostWorker(t, "ghost", DefaultCapabilityClass)
	id := q.submitMediaInfo(t, "input/sample.mp4", nil)

	waitFor(t, "the dispatcher to enqueue the job", func() bool { return q.queueLen(t, DefaultCapabilityClass) == 1 })
	// A waiting job is enqueued once, not once per round: the job stays
	// queued for many rounds while no worker takes it.
	time.Sleep(300 * time.Millisecond)
	if n := q.queueLen(t, DefaultCapabilityClass); n != 1 {
		t.Fatalf("queue length after 15 dispatch rounds = %d, want 1", n)
	}
	// The dispatcher reports what an autoscaler watches.
	metrics := q.srv.metrics.Render()
	for _, want := range []string{"openvaas_mps_dispatch_latency_seconds", "openvaas_mps_queue_length", "openvaas_mps_workers_online", "openvaas_mps_slot_utilization"} {
		if !strings.Contains(metrics, want) {
			t.Errorf("dispatcher metrics lack %s", want)
		}
	}

	// The queue loses its content, as after a flush or a failover. Only
	// this test's key is removed: the address may belong to a shared
	// server.
	client, err := redisx.Open(redisx.Config{Addr: testenv.RedisAddr(), Password: testenv.RedisPassword()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Del(ctx, q.prefix+DefaultCapabilityClass).Err(); err != nil {
		t.Fatal(err)
	}
	if n := q.queueLen(t, DefaultCapabilityClass); n != 0 {
		t.Fatalf("queue length after flush = %d", n)
	}

	waitFor(t, "the reconciliation to re-enqueue the job", func() bool { return q.queueLen(t, DefaultCapabilityClass) == 1 })
	q.startWorker(t, "w1", DefaultCapabilityClass)
	q.waitJob(t, q.client, id)
}

// ---------------------------------------------------------------- degraded mode

func TestQueueDegradedWhenRedisIsDown(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.Database = testenv.Database(t, filepath.Join(dir, "mps.db"))
	cfg.Storage.Stores["local"] = testStoreConfig(t, dir)
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Worker.Enabled = false
	cfg.Roles = []string{RoleAPI, RoleReaper, RoleNotifier, RoleWorkflow}
	cfg.Dispatch.Mode = DispatchModeQueue
	// A port nothing listens on: every queue command fails.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Dispatch.Redis.Addr = ln.Addr().String()
	ln.Close()
	cfg.Dispatch.QueuePrefix = "openvaas:test:down:"
	srv, err := New(cfg, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.StartBackground(ctx)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.Close()
	e := &testEnv{
		srv: srv, ts: ts,
		client: openapi.NewClient(ts.URL, demoAK, demoSK, APIVersion),
		store:  srv.stores.Default(), bucket: "mps-1001", tenant: 1001,
	}
	e.uploadSample(t, "input/sample.mp4")
	out := e.do(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
	})
	id := out["Job"].(map[string]any)["JobId"].(string)

	work := filepath.Join(t.TempDir(), "work")
	runner := ffmpeg.NewRunner("ffmpeg", "ffprobe", work)
	runner.Logger = testLogger()
	w := NewWorker(WorkerConfig{
		ID: "w1", WorkDir: work, Concurrency: 1, LeaseDuration: 3 * time.Second,
		Queue: srv.queue, FallbackPoll: 200 * time.Millisecond, HeartbeatInterval: 100 * time.Millisecond,
	}, srv.store, srv.svc, srv.stores, runner, testLogger(), srv.metrics)
	go func() { _ = w.Run(ctx) }()

	waitFor(t, "the worker to degrade", func() bool { return w.Degraded() })
	e.waitJob(t, e.client, id) // database polling finishes the job
}

func TestQueueSwitchesBackWhenRedisReturns(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.Database = testenv.Database(t, filepath.Join(dir, "mps.db"))
	cfg.Storage.Stores["local"] = testStoreConfig(t, dir)
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Worker.Enabled = false
	srv, err := New(cfg, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.Close()
	e := &testEnv{
		srv: srv, ts: ts,
		client: openapi.NewClient(ts.URL, demoAK, demoSK, APIVersion),
		store:  srv.stores.Default(), bucket: "mps-1001", tenant: 1001,
	}
	e.uploadSample(t, "input/sample.mp4")

	fq := &flakyQueue{}
	fq.setDown(true)
	work := filepath.Join(t.TempDir(), "work")
	runner := ffmpeg.NewRunner("ffmpeg", "ffprobe", work)
	runner.Logger = testLogger()
	w := NewWorker(WorkerConfig{
		ID: "w1", WorkDir: work, Concurrency: 1, LeaseDuration: 3 * time.Second,
		Queue: fq, FallbackPoll: 100 * time.Millisecond, HeartbeatInterval: 100 * time.Millisecond,
	}, srv.store, srv.svc, srv.stores, runner, testLogger(), srv.metrics)
	go func() { _ = w.Run(ctx) }()

	waitFor(t, "the worker to degrade", func() bool { return w.Degraded() })

	// Redis comes back. Once the worker is in queue mode again it only
	// takes ids from the queue, so the job submitted afterwards can only
	// have been claimed through it.
	fq.setDown(false)
	waitFor(t, "the worker to switch back to the queue", func() bool { return !w.Degraded() })

	first := e.do(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
	})["Job"].(map[string]any)["JobId"].(string)
	if err := fq.Push(ctx, DefaultCapabilityClass, first); err != nil {
		t.Fatal(err)
	}
	e.waitJob(t, e.client, first)
	if !fq.poppedID(first) {
		t.Error("the job must have been taken from the queue, not from the database")
	}
}

// flakyQueue is a queue that is unreachable until it is switched back on.
type flakyQueue struct {
	mu     sync.Mutex
	ids    []string
	popped []string
	down   atomic.Bool
}

func (q *flakyQueue) setDown(v bool) { q.down.Store(v) }

func (q *flakyQueue) Push(ctx context.Context, class, jobID string) error {
	if q.down.Load() {
		return fmt.Errorf("connection refused")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.ids = append(q.ids, jobID)
	return nil
}

func (q *flakyQueue) Pop(ctx context.Context, class string, timeout time.Duration) (string, error) {
	if q.down.Load() {
		return "", fmt.Errorf("connection refused")
	}
	deadline := time.Now().Add(timeout)
	for {
		q.mu.Lock()
		if len(q.ids) > 0 {
			id := q.ids[0]
			q.ids = q.ids[1:]
			q.popped = append(q.popped, id)
			q.mu.Unlock()
			return id, nil
		}
		q.mu.Unlock()
		if time.Now().After(deadline) {
			return "", nil // healthy and empty
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (q *flakyQueue) poppedID(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, p := range q.popped {
		if p == id {
			return true
		}
	}
	return false
}

func (q *flakyQueue) Len(ctx context.Context, class string) (int64, error) { return 0, nil }

func (q *flakyQueue) IDs(ctx context.Context, class string) ([]string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]string(nil), q.ids...), nil
}

func (q *flakyQueue) Close() error { return nil }

// ---------------------------------------------------------------- registry and caps

func TestQueueLimit(t *testing.T) {
	d := NewDispatcher(nil, nil, DispatcherConfig{MinQueueLength: 16, QueueFactor: 2}, testLogger(), nil)
	for _, tc := range []struct{ concurrency, want int }{{0, 0}, {1, 16}, {7, 16}, {8, 16}, {9, 18}, {32, 64}} {
		if got := d.QueueLimit(tc.concurrency); got != tc.want {
			t.Errorf("QueueLimit(%d) = %d, want %d", tc.concurrency, got, tc.want)
		}
	}
}

func TestWorkerRegistryDrivesTheQueue(t *testing.T) {
	ctx := context.Background()
	q := newQueueMPS(t, []string{RoleAPI, RoleDispatcher, RoleReaper, RoleNotifier, RoleWorkflow}, false)
	q.uploadSample(t, "input/sample.mp4")

	// No worker online: nothing is enqueued, the job waits.
	id := q.submitMediaInfo(t, "input/sample.mp4", nil)
	time.Sleep(200 * time.Millisecond)
	if n := q.queueLen(t, DefaultCapabilityClass); n != 0 {
		t.Fatalf("queue length without workers = %d, want 0", n)
	}
	if s := q.jobState(t, id)["State"]; s != StateSubmitted {
		t.Fatalf("job state = %v, want %s", s, StateSubmitted)
	}

	// A worker that stopped reporting does not count. It is inserted with
	// an old heartbeat right away, so no dispatch round can see it as
	// healthy in between.
	if _, err := q.srv.db.ExecContext(ctx, `INSERT INTO mps_workers(worker_id, capability_class, gpu_spec, encoders,
		concurrency, running, status, version, started_at, heartbeat_at) VALUES(?, ?, '', '', ?, 0, ?, '', ?, ?)`,
		"gone", DefaultCapabilityClass, 4, WorkerNormal, time.Now().Add(-time.Hour).UnixMilli(), time.Now().Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := q.queueLen(t, DefaultCapabilityClass); n != 0 {
		t.Fatalf("queue length with only a stale worker = %d, want 0", n)
	}

	// A healthy worker brings the queue up. Its heartbeat is refreshed
	// throughout, so the test does not depend on the dispatcher running
	// within the staleness window.
	w1 := q.ghostWorker(t, "w1", DefaultCapabilityClass)
	waitFor(t, "the job to be enqueued", func() bool { return q.queueLen(t, DefaultCapabilityClass) == 1 })

	// A draining worker no longer counts: a new job stays out of the queue.
	// The waiting job is canceled first so the dispatcher does not put it
	// back while the queue is being emptied.
	q.do(t, q.client, "CancelJob", map[string]any{"JobId": id})
	if _, err := q.queue.Pop(ctx, DefaultCapabilityClass, time.Second); err != nil {
		t.Fatal(err)
	}
	w1.setStatus(WorkerDraining)
	q.submitMediaInfo(t, "input/sample.mp4", nil)
	time.Sleep(200 * time.Millisecond)
	if n := q.queueLen(t, DefaultCapabilityClass); n != 0 {
		t.Fatalf("queue length with only a draining worker = %d, want 0", n)
	}

	// Back to normal: the new job goes in.
	w1.setStatus(WorkerNormal)
	waitFor(t, "the job to be enqueued after the worker recovered", func() bool { return q.queueLen(t, DefaultCapabilityClass) == 1 })
}

func TestCapabilityClassRouting(t *testing.T) {
	ctx := context.Background()
	q := newQueueMPS(t, []string{RoleAPI, RoleDispatcher, RoleReaper, RoleNotifier, RoleWorkflow}, false)
	q.uploadSample(t, "input/sample.mp4")

	pipe := q.do(t, q.client, "AddPipeline", map[string]any{"Name": "gpu", "CapabilityClass": "gpu-a10"})
	pipeID := pipe["Pipeline"].(map[string]any)["PipelineId"].(string)
	if got := pipe["Pipeline"].(map[string]any)["CapabilityClass"]; got != "gpu-a10" {
		t.Fatalf("CapabilityClass = %v", got)
	}
	id := q.submitMediaInfo(t, "input/sample.mp4", map[string]any{"PipelineId": pipeID})

	// Only CPU workers are online: the GPU job waits.
	if err := q.srv.store.HeartbeatWorker(ctx, WorkerRegistration{ID: "cpu", Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := q.queueLen(t, "gpu-a10"); n != 0 {
		t.Fatalf("gpu queue length without a gpu worker = %d", n)
	}
	if s := q.jobState(t, id)["State"]; s != StateSubmitted {
		t.Fatalf("gpu job state = %v, want %s", s, StateSubmitted)
	}

	// A GPU worker shows up: the job goes to its queue and only that worker takes it.
	w := q.startWorker(t, "gpu-1", "gpu-a10")
	q.waitJob(t, q.client, id)
	if w.CapabilityClass() != "gpu-a10" {
		t.Errorf("worker class = %s", w.CapabilityClass())
	}
	if n := q.queueLen(t, DefaultCapabilityClass); n != 0 {
		t.Errorf("cpu queue length = %d", n)
	}
}

func TestCapabilityResolution(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	c := CapabilityConfig{}
	if class, spec := c.Resolve(get); class != DefaultCapabilityClass || spec != "" {
		t.Errorf("no label: %q %q", class, spec)
	}
	env["OPENVAAS_WORKER_CAPABILITY"] = "gpu-a10"
	if class, spec := c.Resolve(get); class != "gpu-a10" || spec != "a10" {
		t.Errorf("gpu-a10: %q %q", class, spec)
	}
	env["OPENVAAS_WORKER_CAPABILITY"] = "gpu"
	if class, spec := c.Resolve(get); class != "gpu-default" || spec != "default" {
		t.Errorf("gpu: %q %q", class, spec)
	}
	env["OPENVAAS_WORKER_CAPABILITY"] = "cpu"
	if class, spec := c.Resolve(get); class != "cpu" || spec != "" {
		t.Errorf("cpu: %q %q", class, spec)
	}
	// The mapping is configuration: another label variable, prefixes and
	// template give another class name for the same label.
	custom := CapabilityConfig{LabelEnv: "ACCEL", GPUPrefixes: []string{"nvidia-"}, ClassTemplate: "hw.{spec}", DefaultClass: "std"}
	env["ACCEL"] = "nvidia-l4"
	if class, spec := custom.Resolve(get); class != "hw.l4" || spec != "l4" {
		t.Errorf("custom: %q %q", class, spec)
	}
	env["ACCEL"] = ""
	if class, _ := custom.Resolve(get); class != "std" {
		t.Errorf("custom default: %q", class)
	}
}

// ---------------------------------------------------------------- configuration

func TestDispatchConfigValidation(t *testing.T) {
	newCfg := func() Config {
		cfg := DefaultConfig(t.TempDir())
		cfg.Server.Listen = "127.0.0.1:0"
		cfg.Worker.Enabled = false
		return cfg
	}
	cfg := newCfg()
	cfg.Dispatch.Mode = DispatchModeQueue
	if _, err := New(cfg, testLogger()); err == nil || !strings.Contains(err.Error(), "dispatch.redis.addr") {
		t.Errorf("queue mode without a redis address: %v", err)
	}
	cfg = newCfg()
	cfg.Dispatch.Mode = "kafka"
	if _, err := New(cfg, testLogger()); err == nil || !strings.Contains(err.Error(), "dispatch.mode") {
		t.Errorf("unknown dispatch mode: %v", err)
	}
	cfg = newCfg()
	cfg.Roles = []string{"api", "dispatch"}
	if _, err := New(cfg, testLogger()); err == nil || !strings.Contains(err.Error(), "unknown role") {
		t.Errorf("unknown role: %v", err)
	}
	cfg = newCfg()
	cfg.Worker.Capability = CapabilityConfig{LabelEnv: "OPENVAAS_TEST_BAD_CLASS", DefaultClass: "has space"}
	t.Setenv("OPENVAAS_TEST_BAD_CLASS", "")
	if _, err := New(cfg, testLogger()); err == nil || !strings.Contains(err.Error(), "capability class") {
		t.Errorf("invalid capability class: %v", err)
	}
}

func TestRolesGateTheDispatcher(t *testing.T) {
	q := newQueueMPS(t, []string{RoleAPI, RoleReaper, RoleNotifier, RoleWorkflow}, false)
	q.uploadSample(t, "input/sample.mp4")
	q.submitMediaInfo(t, "input/sample.mp4", nil)
	time.Sleep(200 * time.Millisecond)
	if n := q.queueLen(t, DefaultCapabilityClass); n != 0 {
		t.Fatalf("a process without the dispatcher role enqueued %d ids", n)
	}
	// Without the api role the OpenAPI endpoint is gone, health stays.
	q2 := newQueueMPS(t, []string{RoleDispatcher}, false)
	if resp, err := q2.ts.Client().Post(q2.ts.URL, "application/x-www-form-urlencoded", strings.NewReader("Action=ListPipeline")); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
		if resp.StatusCode == 200 {
			t.Error("the OpenAPI endpoint must not be served without the api role")
		}
	}
	if resp, err := q2.ts.Client().Get(q2.ts.URL + "/healthz"); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("healthz = %d", resp.StatusCode)
		}
	}
}

func TestPipelineCapabilityClassValidation(t *testing.T) {
	e := newTestMPS(t)
	out := e.do(t, e.client, "AddPipeline", map[string]any{"Name": "p1"})
	if got := out["Pipeline"].(map[string]any)["CapabilityClass"]; got != DefaultCapabilityClass {
		t.Errorf("default CapabilityClass = %v", got)
	}
	id := out["Pipeline"].(map[string]any)["PipelineId"].(string)
	up := e.do(t, e.client, "UpdatePipeline", map[string]any{"PipelineId": id, "CapabilityClass": "gpu-h100"})
	if got := up["Pipeline"].(map[string]any)["CapabilityClass"]; got != "gpu-h100" {
		t.Errorf("updated CapabilityClass = %v", got)
	}
	// An update without the parameter keeps the class.
	up = e.do(t, e.client, "UpdatePipeline", map[string]any{"PipelineId": id, "State": PipelinePaused})
	if got := up["Pipeline"].(map[string]any)["CapabilityClass"]; got != "gpu-h100" {
		t.Errorf("CapabilityClass after an unrelated update = %v", got)
	}
	err := e.doErr(t, e.client, "AddPipeline", map[string]any{"Name": "bad", "CapabilityClass": "GPU H100"})
	if !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("invalid class: %v", err)
	}
}

// ---------------------------------------------------------------- quota and fairness

func queueHas(q *queueEnv, id string) bool {
	ids, err := q.queue.IDs(context.Background(), DefaultCapabilityClass)
	if err != nil {
		return false
	}
	for _, queued := range ids {
		if queued == id {
			return true
		}
	}
	return false
}

// TestPipelineConcurrencyQuota: a pipeline with MaxConcurrency=1 never
// has more than one job in flight (running or waiting in a queue).
func TestPipelineConcurrencyQuota(t *testing.T) {
	ctx := context.Background()
	q := newQueueMPS(t, []string{RoleAPI, RoleDispatcher, RoleReaper, RoleNotifier, RoleWorkflow}, false)
	q.uploadSample(t, "input/sample.mp4")
	q.ghostWorker(t, "ghost", DefaultCapabilityClass)

	pipe := q.do(t, q.client, "AddPipeline", map[string]any{"Name": "quota", "MaxConcurrency": 1})["Pipeline"].(map[string]any)
	if pipe["MaxConcurrency"] != float64(1) {
		t.Fatalf("MaxConcurrency = %v", pipe["MaxConcurrency"])
	}
	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		ids = append(ids, q.submitMediaInfo(t, "input/sample.mp4", map[string]any{"PipelineId": pipe["PipelineId"]}))
	}
	waitFor(t, "the first job to be enqueued", func() bool { return q.queueLen(t, DefaultCapabilityClass) == 1 })
	time.Sleep(300 * time.Millisecond)
	if n := q.queueLen(t, DefaultCapabilityClass); n != 1 {
		t.Fatalf("queue length at quota 1 = %d", n)
	}

	// A worker takes the job: it is running, the quota is still used up.
	first, err := q.queue.Pop(ctx, DefaultCapabilityClass, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.srv.store.ClaimJobByID(ctx, first, "w1", time.Minute); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := q.queueLen(t, DefaultCapabilityClass); n != 0 {
		t.Fatalf("queue length while the quota is used by a running job = %d", n)
	}

	// The job finishes: the next one may start.
	if err := q.srv.store.FinishJob(ctx, first, StateSuccess, nil, "", ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second job to be enqueued", func() bool { return q.queueLen(t, DefaultCapabilityClass) == 1 })
	if queueHas(q, first) {
		t.Error("the finished job was enqueued again")
	}

	// The quota can be changed and removed.
	up := q.do(t, q.client, "UpdatePipeline", map[string]any{"PipelineId": pipe["PipelineId"], "MaxConcurrency": 0})["Pipeline"].(map[string]any)
	if up["MaxConcurrency"] != float64(0) {
		t.Errorf("MaxConcurrency after the update = %v", up["MaxConcurrency"])
	}
	waitFor(t, "the remaining jobs to be enqueued", func() bool { return q.queueLen(t, DefaultCapabilityClass) == 2 })
	if err := q.doErr(t, q.client, "UpdatePipeline", map[string]any{"PipelineId": pipe["PipelineId"], "MaxConcurrency": -1}); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("negative quota = %v", err)
	}
}

// TestTenantFairness: a backlog of high priority jobs of one tenant does
// not starve another tenant's job (DESIGN-PLATFORM.md 9.1). A real worker
// consumes the queue (slowly, so that A's backlog lasts), and B's job must
// get in long before that backlog is gone.
func TestTenantFairness(t *testing.T) {
	realProbe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed")
	}
	q := newQueueMPS(t, []string{RoleAPI, RoleDispatcher, RoleReaper, RoleNotifier, RoleWorkflow}, true, func(c *Config) {
		c.FFmpeg.ProbeBinary = fakeFFmpeg(t, "sleep 1\nexec \""+realProbe+"\" \"$@\"")
	})
	q.uploadSample(t, "input/sample.mp4")

	other, otherID := q.newTenant(t, "other")
	q.do(t, q.serviceClient(), "CreateBucket", map[string]any{"TenantId": otherID, "Bucket": "mps-b"})
	q.putObject(t, "mps-b", "input/sample.mp4", "not really a video")

	// Tenant A floods the queue with high priority jobs: 30 jobs of about
	// a second each on two slots take some 15 seconds.
	for i := 0; i < 30; i++ {
		q.submitMediaInfo(t, "input/sample.mp4", map[string]any{"Priority": 9})
	}
	// Tenant B submits one job with the default priority.
	out := q.do(t, other, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": "mps-b", "Object": "input/sample.mp4"},
	})
	bJob := out["Job"].(map[string]any)["JobId"].(string)

	deadline := time.Now().Add(5 * time.Second)
	for !queueHas(q, bJob) {
		if time.Now().After(deadline) {
			t.Fatal("tenant B's job was not enqueued within 5 seconds although tenant A's jobs fill the queue")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var backlog int
	if err := q.srv.db.QueryRowContext(context.Background(),
		`SELECT COUNT(1) FROM mps_jobs WHERE tenant_id = ? AND state = ?`, q.tenant, StateSubmitted).Scan(&backlog); err != nil {
		t.Fatal(err)
	}
	if backlog == 0 {
		t.Error("tenant A's backlog was already gone; the test proves nothing")
	}
	if n := q.queueLen(t, DefaultCapabilityClass); n > 16 {
		t.Errorf("queue length %d exceeds the cap", n)
	}
}
