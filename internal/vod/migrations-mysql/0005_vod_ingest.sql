-- Durable post-upload processing, independent of an HTTP request or API replica.
CREATE TABLE IF NOT EXISTS vod_ingest_jobs (
    request_id        VARCHAR(32) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    video_id          VARCHAR(64) NOT NULL,
    kind              VARCHAR(16) NOT NULL,
    template_group_id BIGINT NOT NULL,
    mps_job_id        VARCHAR(128) NOT NULL DEFAULT '',
    status            VARCHAR(16) NOT NULL DEFAULT 'Pending',
    attempts          INTEGER NOT NULL DEFAULT 0,
    next_attempt_at   BIGINT NOT NULL,
    error_code        VARCHAR(128) NOT NULL DEFAULT '',
    updated_at        BIGINT NOT NULL,
    UNIQUE(video_id, kind)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_ingest_due ON vod_ingest_jobs(status, next_attempt_at);
CREATE INDEX idx_vod_ingest_probe ON vod_ingest_jobs(status, updated_at);
