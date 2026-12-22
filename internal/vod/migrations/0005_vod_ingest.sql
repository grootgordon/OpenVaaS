-- Durable post-upload processing, independent of an HTTP request or API replica.
CREATE TABLE IF NOT EXISTS vod_ingest_jobs (
    request_id        TEXT NOT NULL PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    video_id          TEXT NOT NULL,
    kind              TEXT NOT NULL,
    template_group_id INTEGER NOT NULL,
    mps_job_id        TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL DEFAULT 'Pending',
    attempts          INTEGER NOT NULL DEFAULT 0,
    next_attempt_at   INTEGER NOT NULL,
    error_code        TEXT NOT NULL DEFAULT '',
    updated_at        INTEGER NOT NULL,
    UNIQUE(video_id, kind)
);
CREATE INDEX idx_vod_ingest_due ON vod_ingest_jobs(status, next_attempt_at);
CREATE INDEX idx_vod_ingest_probe ON vod_ingest_jobs(status, updated_at);
