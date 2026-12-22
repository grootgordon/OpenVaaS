-- OpenVaaS MPS schema. Portable SQL: ? placeholders, INTEGER unix-ms
-- timestamps, TEXT for JSON.

CREATE TABLE IF NOT EXISTS mps_buckets (
    name       TEXT PRIMARY KEY,
    store      TEXT NOT NULL,
    tenant_id  INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mps_buckets_tenant ON mps_buckets(tenant_id);

CREATE TABLE IF NOT EXISTS mps_templates_transcode (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id  INTEGER NOT NULL,
    name       TEXT NOT NULL,
    config     TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'Normal',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mps_tpl_transcode_tenant ON mps_templates_transcode(tenant_id);

CREATE TABLE IF NOT EXISTS mps_templates_snapshot (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id  INTEGER NOT NULL,
    name       TEXT NOT NULL,
    config     TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'Normal',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mps_tpl_snapshot_tenant ON mps_templates_snapshot(tenant_id);

CREATE TABLE IF NOT EXISTS mps_templates_watermark (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id  INTEGER NOT NULL,
    name       TEXT NOT NULL,
    config     TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'Normal',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mps_tpl_watermark_tenant ON mps_templates_watermark(tenant_id);

CREATE TABLE IF NOT EXISTS mps_pipelines (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id     INTEGER NOT NULL,
    name          TEXT NOT NULL,
    state         TEXT NOT NULL DEFAULT 'Active',
    notify_config TEXT NOT NULL DEFAULT '{}',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    UNIQUE (tenant_id, name)
);
CREATE INDEX IF NOT EXISTS idx_mps_pipelines_tenant ON mps_pipelines(tenant_id);

CREATE TABLE IF NOT EXISTS mps_workflows (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id  INTEGER NOT NULL,
    name       TEXT NOT NULL,
    topology   TEXT NOT NULL,
    state      TEXT NOT NULL DEFAULT 'Active',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (tenant_id, name)
);
CREATE INDEX IF NOT EXISTS idx_mps_workflows_tenant ON mps_workflows(tenant_id);

CREATE TABLE IF NOT EXISTS mps_jobs (
    id                 TEXT PRIMARY KEY,
    tenant_id          INTEGER NOT NULL,
    job_type           TEXT NOT NULL,
    state              TEXT NOT NULL,
    pipeline_id        INTEGER NOT NULL DEFAULT 0,
    input              TEXT NOT NULL,
    outputs            TEXT NOT NULL DEFAULT '[]',
    output_bucket      TEXT NOT NULL DEFAULT '',
    output_location    TEXT NOT NULL DEFAULT '',
    snapshot_config    TEXT NOT NULL DEFAULT '',
    analysis_config    TEXT NOT NULL DEFAULT '',
    result             TEXT NOT NULL DEFAULT '',
    progress           INTEGER NOT NULL DEFAULT 0,
    code               TEXT NOT NULL DEFAULT '',
    message            TEXT NOT NULL DEFAULT '',
    user_data          TEXT NOT NULL DEFAULT '',
    client_request_id  TEXT NOT NULL DEFAULT '',
    priority           INTEGER NOT NULL DEFAULT 0,
    attempts           INTEGER NOT NULL DEFAULT 0,
    worker_id          TEXT NOT NULL DEFAULT '',
    lease_until        INTEGER NOT NULL DEFAULT 0,
    cancel_requested   INTEGER NOT NULL DEFAULT 0,
    workflow_exec_id   TEXT NOT NULL DEFAULT '',
    workflow_node_id   TEXT NOT NULL DEFAULT '',
    notify_pending     INTEGER NOT NULL DEFAULT 0,
    created_at         INTEGER NOT NULL,
    started_at         INTEGER NOT NULL DEFAULT 0,
    finished_at        INTEGER NOT NULL DEFAULT 0,
    updated_at         INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mps_jobs_queue ON mps_jobs(state, priority DESC, created_at);
CREATE INDEX IF NOT EXISTS idx_mps_jobs_tenant ON mps_jobs(tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_mps_jobs_lease ON mps_jobs(state, lease_until);
CREATE INDEX IF NOT EXISTS idx_mps_jobs_workflow ON mps_jobs(workflow_exec_id);
CREATE INDEX IF NOT EXISTS idx_mps_jobs_notify ON mps_jobs(notify_pending);

CREATE TABLE IF NOT EXISTS mps_idempotency (
    tenant_id         INTEGER NOT NULL,
    client_request_id TEXT NOT NULL,
    job_id            TEXT NOT NULL,
    created_at        INTEGER NOT NULL,
    PRIMARY KEY (tenant_id, client_request_id)
);

CREATE TABLE IF NOT EXISTS mps_workflow_executions (
    id                TEXT PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    workflow_id       INTEGER NOT NULL,
    state             TEXT NOT NULL,
    input             TEXT NOT NULL,
    user_data         TEXT NOT NULL DEFAULT '',
    client_request_id TEXT NOT NULL DEFAULT '',
    activities        TEXT NOT NULL DEFAULT '{}',
    worker_id         TEXT NOT NULL DEFAULT '',
    lease_until       INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL,
    finished_at       INTEGER NOT NULL DEFAULT 0,
    updated_at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mps_wf_exec_tenant ON mps_workflow_executions(tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_mps_wf_exec_state ON mps_workflow_executions(state, lease_until);

CREATE TABLE IF NOT EXISTS mps_notifications (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id        TEXT NOT NULL,
    event_type    TEXT NOT NULL,
    url           TEXT NOT NULL,
    payload       TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'Pending',
    attempts      INTEGER NOT NULL DEFAULT 0,
    next_retry_at INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mps_notifications_pending ON mps_notifications(status, next_retry_at);
