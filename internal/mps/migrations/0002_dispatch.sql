-- Queue dispatch (DESIGN-PLATFORM.md 7.4): capability classes, the
-- dispatcher's enqueue bookkeeping and the worker registry.
--
-- The database stays the only source of truth for job state; the Redis
-- queue only ever holds job ids. enqueued_at records when the dispatcher
-- last put a job id into a queue so the reconciliation can re-enqueue
-- ids that were lost (Redis flushed, worker died after popping).

ALTER TABLE mps_jobs ADD COLUMN capability_class TEXT NOT NULL DEFAULT 'default';
ALTER TABLE mps_jobs ADD COLUMN enqueued_at INTEGER NOT NULL DEFAULT 0;

ALTER TABLE mps_pipelines ADD COLUMN capability_class TEXT NOT NULL DEFAULT 'default';

CREATE TABLE IF NOT EXISTS mps_workers (
    worker_id        TEXT PRIMARY KEY,
    capability_class TEXT NOT NULL DEFAULT 'default',
    gpu_spec         TEXT NOT NULL DEFAULT '',
    encoders         TEXT NOT NULL DEFAULT '',
    concurrency      INTEGER NOT NULL DEFAULT 1,
    running          INTEGER NOT NULL DEFAULT 0,
    status           TEXT NOT NULL DEFAULT 'Normal',
    version          TEXT NOT NULL DEFAULT '',
    started_at       INTEGER NOT NULL,
    heartbeat_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mps_workers_class ON mps_workers(capability_class, status, heartbeat_at);

CREATE INDEX IF NOT EXISTS idx_mps_jobs_class_queue ON mps_jobs(state, capability_class, priority DESC, created_at);
CREATE INDEX IF NOT EXISTS idx_mps_jobs_enqueue ON mps_jobs(state, enqueued_at);
