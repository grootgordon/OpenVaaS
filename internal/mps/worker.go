package mps

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/httpx"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// WorkerConfig configures a transcode worker.
type WorkerConfig struct {
	ID            string
	WorkDir       string
	Concurrency   int
	PollInterval  time.Duration
	LeaseDuration time.Duration
	MaxAttempts   int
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
}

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
	return &Worker{cfg: cfg, store: store, svc: svc, stores: stores, runner: runner, logger: logger, metrics: metrics}
}

// Run polls for jobs until the context is canceled. It returns after all
// in-flight jobs have been released.
func (w *Worker) Run(ctx context.Context) error {
	if err := os.MkdirAll(w.cfg.WorkDir, 0o755); err != nil {
		return err
	}
	sem := make(chan struct{}, w.cfg.Concurrency)
	var wg sync.WaitGroup
	defer wg.Wait()

	w.logger.Info("mps worker started", "worker_id", w.cfg.ID, "concurrency", w.cfg.Concurrency, "work_dir", w.cfg.WorkDir)
	for {
		if ctx.Err() != nil {
			return nil
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		job, err := w.store.ClaimJob(ctx, w.cfg.ID, w.cfg.LeaseDuration)
		if err != nil {
			<-sem
			w.logger.Error("mps: failed to claim job", "error", err)
			if !sleepCtx(ctx, w.cfg.PollInterval) {
				return nil
			}
			continue
		}
		if job == nil {
			<-sem
			if !sleepCtx(ctx, w.cfg.PollInterval) {
				return nil
			}
			continue
		}
		wg.Add(1)
		go func(j *Job) {
			defer wg.Done()
			defer func() { <-sem }()
			w.runJob(ctx, j)
		}(job)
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
	jobCtx, cancel := context.WithCancel(ctx)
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
				cancelReq, lost, err := w.store.Heartbeat(ctx, job.ID, w.cfg.ID, w.cfg.LeaseDuration)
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
		if err := w.store.UpdateProgress(ctx, job.ID, pct); err != nil {
			w.logger.Warn("mps: failed to update progress", "job_id", job.ID, "error", err)
		}
	}

	result, err := w.process(jobCtx, job, report)
	cancel()
	<-hbDone

	// Finalization must survive cancellation of the job context.
	fctx := context.WithoutCancel(ctx)
	state := StateSuccess
	code, message := "", ""
	switch {
	case canceled.Load():
		state, code, message = StateCanceled, "Canceled", "job canceled by user"
		result = nil
	case err != nil && ctx.Err() != nil:
		// The worker is shutting down: hand the job back immediately.
		if e := w.store.RequeueJob(fctx, job.ID, "worker shutdown, job requeued"); e != nil {
			w.logger.Error("mps: failed to requeue job on shutdown", "job_id", job.ID, "error", e)
		}
		w.logger.Info("mps: job requeued on shutdown", "job_id", job.ID)
		return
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
		result = nil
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
