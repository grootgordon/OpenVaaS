package mps

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/httpx"
)

// DispatcherConfig tunes the dispatcher (DESIGN-PLATFORM.md 7.4/7.6).
type DispatcherConfig struct {
	// Interval is the dispatch round length.
	Interval time.Duration
	// ReconcileInterval is how often stale ids are re-enqueued.
	ReconcileInterval time.Duration
	// ReconcileAfter is how long a waiting job may go without being
	// enqueued before the reconciliation picks it up.
	ReconcileAfter time.Duration
	// WorkerStaleAfter is how long a worker may skip a heartbeat before it
	// counts as offline.
	WorkerStaleAfter time.Duration
	// MinQueueLength is the floor of a class's queue length.
	MinQueueLength int
	// QueueFactor multiplies the healthy workers' total concurrency to get
	// the queue length of a class.
	QueueFactor int
}

func (c *DispatcherConfig) applyDefaults() {
	if c.Interval <= 0 {
		c.Interval = 200 * time.Millisecond
	}
	if c.ReconcileInterval <= 0 {
		c.ReconcileInterval = 15 * time.Second
	}
	if c.ReconcileAfter <= 0 {
		c.ReconcileAfter = 30 * time.Second
	}
	if c.WorkerStaleAfter <= 0 {
		c.WorkerStaleAfter = 30 * time.Second
	}
	if c.MinQueueLength <= 0 {
		c.MinQueueLength = 16
	}
	if c.QueueFactor <= 0 {
		c.QueueFactor = 2
	}
}

// Dispatcher decides which waiting jobs may start and puts their ids into
// the queue of their capability class. It is the only writer of the queues.
// Duplicate ids are harmless (a worker claims by conditional update) and
// lost ids are recovered by the reconciliation, so the dispatcher errs on
// the side of enqueuing.
type Dispatcher struct {
	store   *Store
	queue   JobQueue
	cfg     DispatcherConfig
	logger  *slog.Logger
	metrics *httpx.Metrics

	lastErrLog time.Time // rate limits the "queue unreachable" log line
}

func NewDispatcher(store *Store, queue JobQueue, cfg DispatcherConfig, logger *slog.Logger, metrics *httpx.Metrics) *Dispatcher {
	cfg.applyDefaults()
	return &Dispatcher{store: store, queue: queue, cfg: cfg, logger: logger, metrics: metrics}
}

// Run dispatches every Interval and reconciles every ReconcileInterval until
// the context is canceled.
func (d *Dispatcher) Run(ctx context.Context) {
	dispatch := time.NewTicker(d.cfg.Interval)
	defer dispatch.Stop()
	reconcile := time.NewTicker(d.cfg.ReconcileInterval)
	defer reconcile.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-dispatch.C:
			if err := d.Dispatch(ctx); err != nil && ctx.Err() == nil {
				// Redis unavailable: stop enqueuing and say so. Workers
				// degrade to database polling on their own.
				d.logFailure("mps: dispatch failed, not enqueuing", err)
			}
		case <-reconcile.C:
			if err := d.Reconcile(ctx); err != nil && ctx.Err() == nil {
				d.logFailure("mps: reconciliation failed", err)
			}
		}
	}
}

// logFailure counts every failed round but writes a log line at most every
// ten seconds: a Redis outage would otherwise produce five lines per second.
func (d *Dispatcher) logFailure(msg string, err error) {
	d.inc("openvaas_mps_dispatch_errors_total", "Dispatcher rounds that failed")
	if time.Since(d.lastErrLog) < 10*time.Second {
		return
	}
	d.lastErrLog = time.Now()
	d.logger.Error(msg, "error", err)
}

// Dispatch runs one round: enqueue the jobs that are waiting and have not
// been enqueued yet, for every capability class that has healthy workers.
func (d *Dispatcher) Dispatch(ctx context.Context) error { return d.fill(ctx, false) }

// Reconcile re-enqueues waiting jobs whose id may have been lost from the
// queue (Redis flushed, a worker died after popping): those last enqueued
// longer ago than ReconcileAfter.
func (d *Dispatcher) Reconcile(ctx context.Context) error { return d.fill(ctx, true) }

// QueueLimit returns the queue length cap of a capability class given the
// total concurrency of its healthy workers: twice the concurrency, at least
// MinQueueLength; zero without healthy workers (nothing is enqueued, jobs
// wait).
func (d *Dispatcher) QueueLimit(totalConcurrency int) int {
	if totalConcurrency <= 0 {
		return 0
	}
	if n := d.cfg.QueueFactor * totalConcurrency; n > d.cfg.MinQueueLength {
		return n
	}
	return d.cfg.MinQueueLength
}

func (d *Dispatcher) fill(ctx context.Context, staleOnly bool) error {
	now := db.Now()
	workers, err := d.store.OnlineWorkers(ctx, now-d.cfg.WorkerStaleAfter.Milliseconds())
	if err != nil {
		return fmt.Errorf("online workers: %w", err)
	}
	quotas, err := d.store.PipelineQuotas(ctx)
	if err != nil {
		return fmt.Errorf("pipeline quotas: %w", err)
	}
	running, err := d.store.PipelineRunning(ctx)
	if err != nil {
		return fmt.Errorf("running jobs: %w", err)
	}
	classes := map[string]int{}
	healthy := map[string]int{}
	busy := map[string]int{}
	for _, w := range workers {
		if w.Status != WorkerNormal {
			continue // draining workers no longer count towards the cap
		}
		classes[w.CapabilityClass] += w.Concurrency
		healthy[w.CapabilityClass]++
		busy[w.CapabilityClass] += w.Running
	}
	for class, concurrency := range classes {
		if d.metrics != nil {
			// The signal an autoscaler watches: used slots / all slots.
			d.metrics.Set("openvaas_mps_slot_utilization", "Running jobs divided by the slots of the healthy workers of a class", float64(busy[class])/float64(concurrency), "class", class)
		}
	}
	for class, concurrency := range classes {
		limit := d.QueueLimit(concurrency)
		queued, err := d.queue.Len(ctx, class)
		if err != nil {
			return fmt.Errorf("queue length of class %s: %w", class, err)
		}
		if d.metrics != nil {
			d.metrics.Set("openvaas_mps_queue_length", "Job ids waiting in a capability queue", float64(queued), "class", class)
			d.metrics.Set("openvaas_mps_workers_online", "Healthy workers per capability class", float64(healthy[class]), "class", class)
		}
		room := limit - int(queued)
		if room <= 0 {
			continue
		}
		// Candidates come in dispatch order (tenant fairness, then
		// priority); a few more than fit, because a pipeline may be at its
		// quota.
		var candidates []Candidate
		if staleOnly {
			candidates, err = d.store.StaleJobCandidates(ctx, class, now-d.cfg.ReconcileAfter.Milliseconds(), room*4+32)
		} else {
			candidates, err = d.store.NewJobCandidates(ctx, class, room*4+32)
		}
		if err != nil {
			return fmt.Errorf("waiting jobs of class %s: %w", class, err)
		}
		// What is in the queue right now: jobs that are still waiting
		// there need no second copy, and they count as in flight.
		queuedIDs, err := d.queue.IDs(ctx, class)
		if err != nil {
			return fmt.Errorf("queue content of class %s: %w", class, err)
		}
		present := make(map[string]bool, len(queuedIDs))
		for _, id := range queuedIDs {
			present[id] = true
		}
		// Pipeline concurrency quota: at most MaxConcurrency jobs in flight
		// (running or waiting in a queue).
		inFlight := make(map[int64]int, len(running))
		for id, n := range running {
			inFlight[id] = n
		}
		queuedPipelines, err := d.store.PipelinesOfJobs(ctx, queuedIDs)
		if err != nil {
			return fmt.Errorf("pipelines of queued jobs: %w", err)
		}
		for _, id := range queuedIDs {
			inFlight[queuedPipelines[id]]++
		}
		ids := make([]string, 0, room)
		for _, c := range candidates {
			if len(ids) >= room {
				break
			}
			if present[c.ID] {
				continue
			}
			if quota := quotas[c.PipelineID]; quota > 0 && inFlight[c.PipelineID] >= quota {
				continue
			}
			inFlight[c.PipelineID]++
			ids = append(ids, c.ID)
			if !staleOnly && d.metrics != nil {
				// How long the job waited before it was queued.
				d.metrics.Observe("openvaas_mps_dispatch_latency_seconds", "Seconds from submission to the queue", float64(now-c.CreatedAt)/1000, "class", class)
			}
		}
		if len(ids) == 0 {
			continue
		}
		// Record the enqueue time before pushing: a push that fails after
		// the record only delays the job until the reconciliation, while
		// the other order could enqueue the same id every round until the
		// record succeeds.
		if err := d.store.MarkEnqueued(ctx, ids, now); err != nil {
			return fmt.Errorf("record enqueue time for class %s: %w", class, err)
		}
		pushed := 0
		for _, id := range ids {
			if err := d.queue.Push(ctx, class, id); err != nil {
				// Stop at the first failure; the reconciliation retries.
				d.logger.Warn("mps: enqueue failed", "class", class, "job_id", id, "error", err)
				break
			}
			pushed++
		}
		metric := "openvaas_mps_dispatch_enqueued_total"
		help := "Job ids put into a capability queue by the dispatcher"
		if staleOnly {
			metric = "openvaas_mps_dispatch_reconciled_total"
			help = "Job ids re-enqueued by the reconciliation"
		}
		if d.metrics != nil && pushed > 0 {
			d.metrics.Inc(metric, help, float64(pushed), "class", class)
		}
	}
	return nil
}

func (d *Dispatcher) inc(name, help string, labels ...string) {
	if d.metrics != nil {
		d.metrics.Inc(name, help, 1, labels...)
	}
}
