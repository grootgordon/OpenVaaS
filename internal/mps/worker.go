package mps

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/httpx"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// popTimeout is how long a worker waits on an empty queue before looping.
// One second is the shortest blocking pop Redis accepts; the loop then
// re-checks the context and its own state.
const popTimeout = time.Second

// WorkerConfig configures a transcode worker.
type WorkerConfig struct {
	ID            string
	WorkDir       string
	Concurrency   int
	PollInterval  time.Duration // database polling mode
	LeaseDuration time.Duration
	MaxAttempts   int
	// Capability maps container labels to the worker's capability class.
	Capability CapabilityConfig
	// Queue is the ready queue. nil selects database polling
	// (dispatch.mode=db).
	Queue JobQueue
	// FallbackPoll is the database polling interval while the queue is
	// unreachable (DESIGN-PLATFORM.md 7.4).
	FallbackPoll time.Duration
	// HeartbeatInterval is how often the worker refreshes its registry row.
	HeartbeatInterval time.Duration
	// Version is reported in the registry.
	Version string
	// JobTimeout bounds one attempt; a job that runs longer is stopped
	// and fails with JobTimeout. Zero disables the timeout.
	JobTimeout time.Duration
}

// Worker claims jobs, runs FFmpeg and writes results back. It is stateless:
// any number of workers can run against the same database.
type Worker struct {
	cfg     WorkerConfig
	store   *Store
	svc     *Service
	stores  *storage.Registry
	runner  *ffmpeg.Runner
	logger  *slog.Logger
	metrics *httpx.Metrics

	class     string
	gpuSpec   string
	startedAt int64
	running   atomic.Int64
	degraded  atomic.Bool

	abort     chan struct{}
	abortOnce sync.Once
	draining  atomic.Bool
}

// Abort stops the jobs in flight immediately (they go back to the queue).
// A worker that is only draining does not need it.
func (w *Worker) Abort() { w.abortOnce.Do(func() { close(w.abort) }) }

func NewWorker(cfg WorkerConfig, store *Store, svc *Service, stores *storage.Registry, runner *ffmpeg.Runner, logger *slog.Logger, metrics *httpx.Metrics) *Worker {
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 1
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.LeaseDuration <= 0 {
		cfg.LeaseDuration = 30 * time.Second
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.FallbackPoll <= 0 {
		cfg.FallbackPoll = 2 * time.Second
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = 10 * time.Second
	}
	class, gpuSpec := cfg.Capability.Resolve(os.Getenv)
	if class == "" {
		class = DefaultCapabilityClass
	}
	return &Worker{
		cfg: cfg, store: store, svc: svc, stores: stores, runner: runner, logger: logger, metrics: metrics,
		class: class, gpuSpec: gpuSpec, startedAt: db.Now(), abort: make(chan struct{}),
	}
}

// CapabilityClass returns the class of queue this worker takes jobs from.
func (w *Worker) CapabilityClass() string { return w.class }

// Run takes jobs until the context is canceled. Canceling the context
// drains the worker (DESIGN-PLATFORM.md 7.6): it stops claiming new jobs,
// marks itself as draining in the registry and returns once the jobs in
// flight have finished. Abort stops them immediately.
func (w *Worker) Run(ctx context.Context) error {
	workDir := filepath.Join(w.cfg.WorkDir, safeName(w.cfg.ID))
	// Whatever a previous crash of this worker left behind is stale.
	if err := os.RemoveAll(workDir); err != nil {
		return err
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return err
	}
	mode := "db"
	if w.cfg.Queue != nil {
		mode = "queue"
	}
	w.logger.Info("mps worker started", "worker_id", w.cfg.ID, "concurrency", w.cfg.Concurrency,
		"work_dir", workDir, "dispatch_mode", mode, "capability_class", w.class)

	// The registry heartbeat outlives the drain signal: while draining the
	// worker reports Draining, and Drained once it is idle.
	hbCtx, stopHeartbeat := context.WithCancel(context.WithoutCancel(ctx))
	defer stopHeartbeat()
	w.heartbeat(hbCtx)
	go w.heartbeatLoop(hbCtx, ctx)

	sem := make(chan struct{}, w.cfg.Concurrency)
	var wg sync.WaitGroup
loop:
	for {
		if ctx.Err() != nil {
			w.draining.Store(true)
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			w.draining.Store(true)
			break loop
		}
		job, err := w.next(ctx)
		if err != nil {
			<-sem
			if ctx.Err() != nil {
				break
			}
			w.logger.Error("mps: failed to claim job", "error", err)
			if !sleepCtx(ctx, w.cfg.PollInterval) {
				break
			}
			continue
		}
		if job == nil {
			<-sem
			if w.cfg.Queue == nil && !sleepCtx(ctx, w.cfg.PollInterval) {
				break
			}
			continue
		}
		wg.Add(1)
		go func(j *Job) {
			defer wg.Done()
			defer func() { <-sem }()
			w.running.Add(1)
			defer w.running.Add(-1)
			w.runJob(ctx, j)
		}(job)
	}
	if ctx.Err() != nil {
		w.logger.Info("mps worker draining", "worker_id", w.cfg.ID, "running", w.running.Load())
	}
	wg.Wait()
	w.heartbeatAs(hbCtx, WorkerDrained)
	w.logger.Info("mps worker stopped", "worker_id", w.cfg.ID)
	return nil
}

// next returns the next job to run, or nil when there is nothing to do.
//
// With a queue it blocks on the queue and claims the id it gets by
// conditional update. When the queue cannot be reached it falls back to
// database polling at the (longer) fallback interval and switches back by
// itself once the queue answers again.
func (w *Worker) next(ctx context.Context) (*Job, error) {
	if w.cfg.Queue == nil {
		return w.store.ClaimJob(ctx, w.cfg.ID, w.class, w.cfg.LeaseDuration)
	}
	start := time.Now()
	id, err := w.cfg.Queue.Pop(ctx, w.class, popTimeout)
	switch {
	case err == nil:
		w.setDegraded(false, nil)
		if id == "" {
			return nil, nil
		}
		job, err := w.store.ClaimJobByID(ctx, id, w.cfg.ID, w.cfg.LeaseDuration)
		if err != nil {
			return nil, err
		}
		if job == nil {
			// Taken by another worker, canceled, or the pipeline was
			// paused: all expected, the id is simply dropped.
			if w.metrics != nil {
				w.metrics.Inc("openvaas_mps_claim_failures_total", "Queue ids that could not be claimed", 1, "class", w.class)
			}
			return nil, nil
		}
		return job, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	default:
		w.setDegraded(true, err)
		// Keep database polling at the fallback interval even when the
		// failed pop returned immediately.
		if wait := w.cfg.FallbackPoll - time.Since(start); wait > 0 && !sleepCtx(ctx, wait) {
			return nil, ctx.Err()
		}
		return w.store.ClaimJob(ctx, w.cfg.ID, w.class, w.cfg.LeaseDuration)
	}
}

func (w *Worker) setDegraded(degraded bool, cause error) {
	if w.degraded.Swap(degraded) == degraded {
		return
	}
	if degraded {
		w.logger.Warn("mps: queue unreachable, falling back to database polling",
			"worker_id", w.cfg.ID, "interval", w.cfg.FallbackPoll.String(), "error", cause)
	} else {
		w.logger.Info("mps: queue reachable again, back to queue mode", "worker_id", w.cfg.ID)
	}
	if w.metrics != nil {
		v := 0.0
		if degraded {
			v = 1
		}
		w.metrics.Set("openvaas_mps_worker_degraded", "1 while a worker polls the database because its queue is unreachable", v, "worker_id", w.cfg.ID)
	}
}

// Degraded reports whether the worker currently polls the database because
// its queue is unreachable.
func (w *Worker) Degraded() bool { return w.degraded.Load() }

// heartbeatLoop refreshes the registry row until ctx is canceled. drain
// is the worker's context: once it is canceled the worker is draining.
func (w *Worker) heartbeatLoop(ctx, drain context.Context) {
	t := time.NewTicker(w.cfg.HeartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			status := WorkerNormal
			if drain.Err() != nil {
				status = WorkerDraining
			}
			w.heartbeatAs(ctx, status)
		}
	}
}

func (w *Worker) heartbeat(ctx context.Context) { w.heartbeatAs(ctx, WorkerNormal) }

func (w *Worker) heartbeatAs(ctx context.Context, status string) {
	reg := WorkerRegistration{
		ID: w.cfg.ID, CapabilityClass: w.class, GPUSpec: w.gpuSpec,
		Concurrency: w.cfg.Concurrency, Running: int(w.running.Load()),
		Status: status, Version: w.cfg.Version, StartedAt: w.startedAt,
	}
	if err := w.store.HeartbeatWorker(ctx, reg); err != nil && ctx.Err() == nil {
		w.logger.Warn("mps: worker heartbeat failed", "worker_id", w.cfg.ID, "error", err)
	}
	if w.metrics != nil {
		w.metrics.Set("openvaas_mps_worker_running", "Jobs a worker is running", float64(reg.Running), "worker_id", w.cfg.ID, "class", w.class)
		w.metrics.Set("openvaas_mps_worker_concurrency", "Slots of a worker", float64(w.cfg.Concurrency), "worker_id", w.cfg.ID, "class", w.class)
		w.metrics.Set("openvaas_mps_worker_status", "1 for the status a worker currently reports", 1, "worker_id", w.cfg.ID, "status", status)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// runJob executes one job with a lease heartbeat and records the outcome.
func (w *Worker) runJob(ctx context.Context, job *Job) {
	start := time.Now()
	// Whatever happens to the job: keep the tail of ffmpeg's output and
	// remove the work directory.
	defer w.finishJobFiles(job)
	// The job is not tied to the drain signal: it runs to the end. Only
	// Abort (or the job's own timeout) stops it.
	baseCtx, baseCancel := context.WithCancel(context.WithoutCancel(ctx))
	defer baseCancel()
	go func() {
		select {
		case <-w.abort:
			baseCancel()
		case <-baseCtx.Done():
		}
	}()
	jobCtx, cancel := context.WithCancel(baseCtx)
	if w.cfg.JobTimeout > 0 {
		jobCtx, cancel = context.WithTimeout(baseCtx, w.cfg.JobTimeout)
	}
	defer cancel()

	var canceled atomic.Bool
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		t := time.NewTicker(w.cfg.LeaseDuration / 3)
		defer t.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-t.C:
				cancelReq, lost, err := w.store.Heartbeat(baseCtx, job.ID, w.cfg.ID, w.cfg.LeaseDuration)
				if err != nil {
					w.logger.Warn("mps: heartbeat failed", "job_id", job.ID, "error", err)
					continue
				}
				if lost {
					w.logger.Warn("mps: job lease lost, aborting", "job_id", job.ID)
					cancel()
					return
				}
				if cancelReq {
					w.logger.Info("mps: cancel requested, aborting job", "job_id", job.ID)
					canceled.Store(true)
					cancel()
					return
				}
			}
		}
	}()

	var lastPct int
	var lastAt time.Time
	report := func(pct int) {
		if pct <= lastPct {
			return
		}
		now := time.Now()
		if pct < 100 && now.Sub(lastAt) < time.Second {
			return
		}
		lastPct, lastAt = pct, now
		if err := w.store.UpdateProgress(baseCtx, job.ID, pct); err != nil {
			w.logger.Warn("mps: failed to update progress", "job_id", job.ID, "error", err)
		}
	}

	result, err := w.process(jobCtx, job, report)
	// A timeout of the job's own deadline (not of the worker shutting
	// down) is a terminal failure: the job is not retried.
	timedOut := w.cfg.JobTimeout > 0 && errors.Is(jobCtx.Err(), context.DeadlineExceeded) && baseCtx.Err() == nil
	cancel()
	<-hbDone

	// Finalization must survive cancellation of the job context.
	fctx := context.WithoutCancel(baseCtx)
	state := StateSuccess
	code, message := "", ""
	switch {
	case canceled.Load():
		state, code, message = StateCanceled, "Canceled", "job canceled by user"
	case err != nil && baseCtx.Err() != nil:
		// The worker was told to stop at once: hand the job back.
		if e := w.store.RequeueJob(fctx, job.ID, "worker shutdown, job requeued"); e != nil {
			w.logger.Error("mps: failed to requeue job on shutdown", "job_id", job.ID, "error", e)
		}
		w.logger.Info("mps: job requeued on shutdown", "job_id", job.ID)
		return
	case timedOut:
		state, code = StateFail, "JobTimeout"
		message = fmt.Sprintf("job exceeded its timeout of %s", w.cfg.JobTimeout)
	case err != nil:
		if isRetryable(err) && job.Attempts < w.cfg.MaxAttempts {
			if e := w.store.RequeueJob(fctx, job.ID, "attempt "+fmt.Sprint(job.Attempts)+" failed: "+err.Error()); e != nil {
				w.logger.Error("mps: failed to requeue job", "job_id", job.ID, "error", e)
			}
			w.logger.Warn("mps: job failed, requeued", "job_id", job.ID, "attempt", job.Attempts, "error", err)
			w.observe(job, "requeued", start)
			return
		}
		state, code, message = StateFail, failureCode(job.Type, err), err.Error()
	}
	// Outputs that were still running end in the job's terminal state;
	// the ones that finished keep their result.
	if result != nil && state != StateSuccess {
		for i := range result.Outputs {
			if result.Outputs[i].State == StateTranscoding {
				result.Outputs[i].State = state
			}
		}
	}
	if e := w.store.FinishJob(fctx, job.ID, state, result, code, message); e != nil {
		w.logger.Error("mps: failed to finish job", "job_id", job.ID, "error", e)
		return
	}
	if state == StateSuccess {
		w.logger.Info("mps: job succeeded", "job_id", job.ID, "type", job.Type, "duration_ms", time.Since(start).Milliseconds())
	} else {
		w.logger.Warn("mps: job finished", "job_id", job.ID, "type", job.Type, "state", state, "code", code, "message", message)
	}
	w.observe(job, strings.ToLower(state), start)
}

// Log sizes kept per output file and per job.
const (
	maxLogBytes    = 16 << 10
	maxJobLogBytes = 64 << 10
)

// finishJobFiles stores the tail of the ffmpeg logs of this attempt and
// removes the job's work directory.
func (w *Worker) finishJobFiles(job *Job) {
	dir := filepath.Join(w.cfg.WorkDir, safeName(w.cfg.ID), job.ID)
	defer os.RemoveAll(dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var b strings.Builder
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "ffmpeg-") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		if len(raw) > maxLogBytes {
			raw = raw[len(raw)-maxLogBytes:]
		}
		fmt.Fprintf(&b, "== %s ==\n%s\n", e.Name(), raw)
	}
	if b.Len() == 0 {
		return
	}
	log := b.String()
	if len(log) > maxJobLogBytes {
		log = log[len(log)-maxJobLogBytes:]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.store.SaveFFmpegLog(ctx, job.ID, log); err != nil {
		w.logger.Warn("mps: failed to store the ffmpeg log", "job_id", job.ID, "error", err)
	}
}

// observePhase records how long one phase of a job took.
func (w *Worker) observePhase(job *Job, phase string, start time.Time) {
	if w.metrics != nil {
		w.metrics.Observe("openvaas_mps_job_phase_seconds", "Duration of one phase of a job", time.Since(start).Seconds(), "phase", phase, "type", job.Type)
	}
}

func (w *Worker) observe(job *Job, outcome string, start time.Time) {
	if w.metrics == nil {
		return
	}
	w.metrics.Inc("openvaas_mps_jobs_total", "MPS jobs finished by outcome", 1, "type", job.Type, "outcome", outcome)
	w.metrics.Observe("openvaas_mps_job_duration_seconds", "MPS job processing duration", time.Since(start).Seconds(), "type", job.Type)
}

// isRetryable classifies failures. Deterministic failures (bad input, bad
// template, ffmpeg exit code 1) are not retried; crashes, signals and
// storage / IO errors are.
func isRetryable(err error) bool {
	var ee *ffmpeg.ExecError
	if errors.As(err, &ee) {
		return ee.ExitCode == -1 || ee.ExitCode > 128
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, storage.ErrNotFound) {
		return false
	}
	var apiErr *openapi.Error
	if errors.As(err, &apiErr) {
		return false
	}
	return true
}

func failureCode(jobType string, err error) string {
	msg := strings.ToLower(err.Error())
	if errors.Is(err, errInsufficientStorage) {
		return "InsufficientStorage"
	}
	if errors.Is(err, storage.ErrNotFound) || strings.Contains(msg, "invalid data found") ||
		strings.Contains(msg, "no such file") || strings.Contains(msg, "matches no streams") {
		return "InvalidInput"
	}
	switch jobType {
	case JobTypeTranscode:
		return "TranscodeFail"
	case JobTypeSnapshot:
		return "SnapshotFail"
	case JobTypeMediaInfo:
		return "MediaInfoFail"
	case JobTypeAnalysis:
		return "AnalysisFail"
	}
	return "JobFailed"
}
