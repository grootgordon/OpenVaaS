-- OpenVaaS VOD schema. Portable SQL: ? placeholders, INTEGER unix-ms
-- timestamps, TEXT for JSON.

CREATE TABLE IF NOT EXISTS vod_tenant_settings (
    tenant_id                INTEGER PRIMARY KEY,
    bucket                   TEXT NOT NULL,
    store                    TEXT NOT NULL DEFAULT '',
    mps_pipeline_id          INTEGER NOT NULL DEFAULT 0,
    quota_storage_bytes      INTEGER NOT NULL DEFAULT 0,
    quota_transcode_seconds  INTEGER NOT NULL DEFAULT 0,
    play_key_cipher          TEXT NOT NULL DEFAULT '',
    callback_url             TEXT NOT NULL DEFAULT '',
    callback_key_cipher      TEXT NOT NULL DEFAULT '',
    callback_events          TEXT NOT NULL DEFAULT '',
    created_at               INTEGER NOT NULL,
    updated_at               INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS vod_categories (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id  INTEGER NOT NULL,
    parent_id  INTEGER NOT NULL DEFAULT 0,
    name       TEXT NOT NULL,
    level      INTEGER NOT NULL DEFAULT 1,
    sort       INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_categories_tenant ON vod_categories(tenant_id, parent_id);

CREATE TABLE IF NOT EXISTS vod_videos (
    video_id          TEXT PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    title             TEXT NOT NULL DEFAULT '',
    description       TEXT NOT NULL DEFAULT '',
    category_id       INTEGER NOT NULL DEFAULT 0,
    tags              TEXT NOT NULL DEFAULT '[]',
    status            TEXT NOT NULL,
    cover_url         TEXT NOT NULL DEFAULT '',
    duration          REAL NOT NULL DEFAULT 0,
    media_info        TEXT NOT NULL DEFAULT '',
    storage_bucket    TEXT NOT NULL,
    source_key        TEXT NOT NULL DEFAULT '',
    source_size       INTEGER NOT NULL DEFAULT 0,
    source_etag       TEXT NOT NULL DEFAULT '',
    template_group_id INTEGER NOT NULL DEFAULT 0,
    workflow_id       INTEGER NOT NULL DEFAULT 0,
    user_data         TEXT NOT NULL DEFAULT '',
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL,
    deleted_at        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_vod_videos_tenant ON vod_videos(tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_vod_videos_category ON vod_videos(tenant_id, category_id);

CREATE TABLE IF NOT EXISTS vod_streams (
    id          TEXT PRIMARY KEY,
    video_id    TEXT NOT NULL,
    tenant_id   INTEGER NOT NULL,
    task_id     TEXT NOT NULL DEFAULT '',
    job_id      TEXT NOT NULL DEFAULT '',
    definition  TEXT NOT NULL DEFAULT '',
    format      TEXT NOT NULL DEFAULT '',
    codec       TEXT NOT NULL DEFAULT '',
    width       INTEGER NOT NULL DEFAULT 0,
    height      INTEGER NOT NULL DEFAULT 0,
    fps         REAL NOT NULL DEFAULT 0,
    bitrate     INTEGER NOT NULL DEFAULT 0,
    duration    REAL NOT NULL DEFAULT 0,
    size        INTEGER NOT NULL DEFAULT 0,
    object_key  TEXT NOT NULL,
    master_key  TEXT NOT NULL DEFAULT '',
    encrypt     INTEGER NOT NULL DEFAULT 0,
    status      TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_streams_video ON vod_streams(video_id, status);
CREATE INDEX IF NOT EXISTS idx_vod_streams_tenant ON vod_streams(tenant_id);

CREATE TABLE IF NOT EXISTS vod_images (
    image_id       TEXT PRIMARY KEY,
    tenant_id      INTEGER NOT NULL,
    title          TEXT NOT NULL DEFAULT '',
    description    TEXT NOT NULL DEFAULT '',
    category_id    INTEGER NOT NULL DEFAULT 0,
    tags           TEXT NOT NULL DEFAULT '[]',
    storage_bucket TEXT NOT NULL,
    object_key     TEXT NOT NULL,
    size           INTEGER NOT NULL DEFAULT 0,
    width          INTEGER NOT NULL DEFAULT 0,
    height         INTEGER NOT NULL DEFAULT 0,
    format         TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    deleted_at     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_vod_images_tenant ON vod_images(tenant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS vod_attached_files (
    file_id        TEXT PRIMARY KEY,
    tenant_id      INTEGER NOT NULL,
    video_id       TEXT NOT NULL DEFAULT '',
    title          TEXT NOT NULL DEFAULT '',
    file_name      TEXT NOT NULL DEFAULT '',
    file_ext       TEXT NOT NULL DEFAULT '',
    storage_bucket TEXT NOT NULL,
    object_key     TEXT NOT NULL,
    size           INTEGER NOT NULL DEFAULT 0,
    status         TEXT NOT NULL,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_attached_tenant ON vod_attached_files(tenant_id, video_id);

CREATE TABLE IF NOT EXISTS vod_upload_sessions (
    id              TEXT PRIMARY KEY,
    kind            TEXT NOT NULL,
    tenant_id       INTEGER NOT NULL,
    token_hash      TEXT NOT NULL,
    storage_bucket  TEXT NOT NULL,
    object_key      TEXT NOT NULL,
    expected_size   INTEGER NOT NULL DEFAULT 0,
    status          TEXT NOT NULL,
    expires_at      INTEGER NOT NULL,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS vod_url_upload_jobs (
    job_id            TEXT PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    source_url        TEXT NOT NULL,
    file_name         TEXT NOT NULL DEFAULT '',
    video_id          TEXT NOT NULL DEFAULT '',
    title             TEXT NOT NULL DEFAULT '',
    category_id       INTEGER NOT NULL DEFAULT 0,
    tags              TEXT NOT NULL DEFAULT '[]',
    description       TEXT NOT NULL DEFAULT '',
    cover_url         TEXT NOT NULL DEFAULT '',
    template_group_id INTEGER NOT NULL DEFAULT 0,
    user_data         TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL,
    code              TEXT NOT NULL DEFAULT '',
    message           TEXT NOT NULL DEFAULT '',
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_url_upload_status ON vod_url_upload_jobs(status, created_at);

CREATE TABLE IF NOT EXISTS vod_transcode_template_groups (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id  INTEGER NOT NULL,
    name       TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0,
    templates  TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_tpl_groups_tenant ON vod_transcode_template_groups(tenant_id);

CREATE TABLE IF NOT EXISTS vod_watermarks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id  INTEGER NOT NULL,
    name       TEXT NOT NULL,
    config     TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_watermarks_tenant ON vod_watermarks(tenant_id);

CREATE TABLE IF NOT EXISTS vod_transcode_tasks (
    task_id            TEXT PRIMARY KEY,
    video_id           TEXT NOT NULL,
    tenant_id          INTEGER NOT NULL,
    template_group_id  INTEGER NOT NULL DEFAULT 0,
    mps_job_id         TEXT NOT NULL DEFAULT '',
    status             TEXT NOT NULL,
    streams            TEXT NOT NULL DEFAULT '[]',
    error_code         TEXT NOT NULL DEFAULT '',
    error_message      TEXT NOT NULL DEFAULT '',
    user_data          TEXT NOT NULL DEFAULT '',
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    finished_at        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_vod_transcode_tasks_video ON vod_transcode_tasks(video_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_vod_transcode_tasks_status ON vod_transcode_tasks(status, created_at);

CREATE TABLE IF NOT EXISTS vod_snapshot_jobs (
    job_id        TEXT PRIMARY KEY,
    video_id      TEXT NOT NULL,
    tenant_id     INTEGER NOT NULL,
    snapshot_type TEXT NOT NULL,
    config        TEXT NOT NULL DEFAULT '{}',
    mps_job_id    TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL,
    result        TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_snapshot_jobs_video ON vod_snapshot_jobs(video_id, created_at DESC);

CREATE TABLE IF NOT EXISTS vod_domains (
    domain_name    TEXT PRIMARY KEY,
    tenant_id      INTEGER NOT NULL,
    cname          TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'Enabled',
    source_type    TEXT NOT NULL DEFAULT 'oss',
    origin_address TEXT NOT NULL DEFAULT '',
    description    TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_domains_tenant ON vod_domains(tenant_id);

CREATE TABLE IF NOT EXISTS vod_domain_configs (
    domain_name   TEXT NOT NULL,
    function_name TEXT NOT NULL,
    config        TEXT NOT NULL,
    updated_at    INTEGER NOT NULL,
    PRIMARY KEY (domain_name, function_name)
);

CREATE TABLE IF NOT EXISTS vod_refresh_tasks (
    task_id     TEXT PRIMARY KEY,
    tenant_id   INTEGER NOT NULL,
    task_type   TEXT NOT NULL,
    domain_name TEXT NOT NULL DEFAULT '*',
    object_path TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'Pending',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_refresh_tasks_tenant ON vod_refresh_tasks(tenant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS vod_edge_tasks (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    refresh_task_id TEXT NOT NULL DEFAULT '',
    task_type       TEXT NOT NULL,
    domain_name     TEXT NOT NULL DEFAULT '*',
    object_path     TEXT NOT NULL,
    acked           INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_edge_tasks_pending ON vod_edge_tasks(acked, id);

CREATE TABLE IF NOT EXISTS vod_domain_usage (
    domain_name   TEXT NOT NULL,
    hour_ts       INTEGER NOT NULL,
    traffic_bytes INTEGER NOT NULL DEFAULT 0,
    hit_bytes     INTEGER NOT NULL DEFAULT 0,
    requests      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (domain_name, hour_ts)
);

CREATE TABLE IF NOT EXISTS vod_callbacks (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id     INTEGER NOT NULL,
    event_type    TEXT NOT NULL,
    payload       TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'Pending',
    attempts      INTEGER NOT NULL DEFAULT 0,
    next_retry_at INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vod_callbacks_pending ON vod_callbacks(status, next_retry_at);

CREATE TABLE IF NOT EXISTS vod_usage_daily (
    tenant_id         INTEGER NOT NULL,
    date              TEXT NOT NULL,
    storage_bytes     INTEGER NOT NULL DEFAULT 0,
    transcode_seconds REAL NOT NULL DEFAULT 0,
    cdn_traffic_bytes INTEGER NOT NULL DEFAULT 0,
    cdn_requests      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, date)
);
