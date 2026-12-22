-- Queue dispatch (DESIGN-PLATFORM.md 7.4), MySQL 5.7 dialect: capability
-- classes, the dispatcher's enqueue bookkeeping and the worker registry.
--
-- The database stays the only source of truth for job state; the Redis
-- queue only ever holds job ids. enqueued_at records when the dispatcher
-- last put a job id into a queue so the reconciliation can re-enqueue
-- ids that were lost (Redis flushed, worker died after popping).

ALTER TABLE mps_jobs
    ADD COLUMN capability_class VARCHAR(64) NOT NULL DEFAULT 'default',
    ADD COLUMN enqueued_at BIGINT NOT NULL DEFAULT 0;

ALTER TABLE mps_pipelines
    ADD COLUMN capability_class VARCHAR(64) NOT NULL DEFAULT 'default';

CREATE TABLE IF NOT EXISTS mps_workers (
    worker_id        VARCHAR(128) NOT NULL,
    capability_class VARCHAR(64)  NOT NULL DEFAULT 'default',
    gpu_spec         VARCHAR(64)  NOT NULL DEFAULT '',
    encoders         MEDIUMTEXT   NOT NULL,
    concurrency      BIGINT       NOT NULL DEFAULT 1,
    running          BIGINT       NOT NULL DEFAULT 0,
    status           VARCHAR(32)  NOT NULL DEFAULT 'Normal',
    version          VARCHAR(64)  NOT NULL DEFAULT '',
    started_at       BIGINT       NOT NULL,
    heartbeat_at     BIGINT       NOT NULL,
    PRIMARY KEY (worker_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_workers_class ON mps_workers(capability_class, status, heartbeat_at);

CREATE INDEX idx_mps_jobs_class_queue ON mps_jobs(state, capability_class, priority DESC, created_at);
CREATE INDEX idx_mps_jobs_enqueue ON mps_jobs(state, enqueued_at);
