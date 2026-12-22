-- OpenMPS schema, MySQL 5.7 compatible dialect (DESIGN-PLATFORM.md 8.3).
-- Same shape as migrations/0001_init.sql (SQLite) with the dialect swaps:
--   * INTEGER unix-ms timestamps -> BIGINT; booleans -> TINYINT
--   * short status TEXT columns with defaults -> VARCHAR
--   * JSON and result payloads -> MEDIUMTEXT without defaults (app written)
--   * AUTOINCREMENT -> AUTO_INCREMENT (tenant id sequences start at 1001)
--   * CREATE INDEX IF NOT EXISTS -> plain CREATE INDEX (schema_migrations
--     guarantees each file runs exactly once)
--   * case sensitive collation on naturally unique text keys

CREATE TABLE IF NOT EXISTS mps_buckets (
    name       VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    store      VARCHAR(64)  NOT NULL,
    tenant_id  BIGINT       NOT NULL DEFAULT 0,
    created_at BIGINT       NOT NULL,
    PRIMARY KEY (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_buckets_tenant ON mps_buckets(tenant_id);

CREATE TABLE IF NOT EXISTS mps_templates_transcode (
    id         BIGINT AUTO_INCREMENT,
    tenant_id  BIGINT        NOT NULL,
    name       VARCHAR(255)  NOT NULL,
    config     MEDIUMTEXT    NOT NULL,
    status     VARCHAR(32)   NOT NULL DEFAULT 'Normal',
    created_at BIGINT        NOT NULL,
    updated_at BIGINT        NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_tpl_transcode_tenant ON mps_templates_transcode(tenant_id);

CREATE TABLE IF NOT EXISTS mps_templates_snapshot (
    id         BIGINT AUTO_INCREMENT,
    tenant_id  BIGINT        NOT NULL,
    name       VARCHAR(255)  NOT NULL,
    config     MEDIUMTEXT    NOT NULL,
    status     VARCHAR(32)   NOT NULL DEFAULT 'Normal',
    created_at BIGINT        NOT NULL,
    updated_at BIGINT        NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_tpl_snapshot_tenant ON mps_templates_snapshot(tenant_id);

CREATE TABLE IF NOT EXISTS mps_templates_watermark (
    id         BIGINT AUTO_INCREMENT,
    tenant_id  BIGINT        NOT NULL,
    name       VARCHAR(255)  NOT NULL,
    config     MEDIUMTEXT    NOT NULL,
    status     VARCHAR(32)   NOT NULL DEFAULT 'Normal',
    created_at BIGINT        NOT NULL,
    updated_at BIGINT        NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_tpl_watermark_tenant ON mps_templates_watermark(tenant_id);

CREATE TABLE IF NOT EXISTS mps_pipelines (
    id            BIGINT AUTO_INCREMENT,
    tenant_id     BIGINT       NOT NULL,
    name          VARCHAR(255) NOT NULL,
    state         VARCHAR(32)  NOT NULL DEFAULT 'Active',
    notify_config MEDIUMTEXT   NOT NULL,
    created_at    BIGINT       NOT NULL,
    updated_at    BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uq_mps_pipelines_tenant_name (tenant_id, name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_pipelines_tenant ON mps_pipelines(tenant_id);

CREATE TABLE IF NOT EXISTS mps_workflows (
    id         BIGINT AUTO_INCREMENT,
    tenant_id  BIGINT       NOT NULL,
    name       VARCHAR(255) NOT NULL,
    topology   MEDIUMTEXT   NOT NULL,
    state      VARCHAR(32)  NOT NULL DEFAULT 'Active',
    created_at BIGINT       NOT NULL,
    updated_at BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uq_mps_workflows_tenant_name (tenant_id, name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_workflows_tenant ON mps_workflows(tenant_id);

CREATE TABLE IF NOT EXISTS mps_jobs (
    id                 VARCHAR(64)  NOT NULL,
    tenant_id          BIGINT       NOT NULL,
    job_type           VARCHAR(32)  NOT NULL,
    state              VARCHAR(32)  NOT NULL,
    pipeline_id        BIGINT       NOT NULL DEFAULT 0,
    input              MEDIUMTEXT   NOT NULL,
    outputs            MEDIUMTEXT   NOT NULL,
    output_bucket      VARCHAR(255) NOT NULL DEFAULT '',
    output_location    VARCHAR(512) NOT NULL DEFAULT '',
    snapshot_config    MEDIUMTEXT   NOT NULL,
    analysis_config    MEDIUMTEXT   NOT NULL,
    result             MEDIUMTEXT   NOT NULL,
    progress           BIGINT       NOT NULL DEFAULT 0,
    code               VARCHAR(64)  NOT NULL DEFAULT '',
    message            MEDIUMTEXT   NOT NULL,
    user_data          MEDIUMTEXT   NOT NULL,
    client_request_id  VARCHAR(128) NOT NULL DEFAULT '',
    priority           BIGINT       NOT NULL DEFAULT 0,
    attempts           BIGINT       NOT NULL DEFAULT 0,
    worker_id          VARCHAR(128) NOT NULL DEFAULT '',
    lease_until        BIGINT       NOT NULL DEFAULT 0,
    cancel_requested   TINYINT      NOT NULL DEFAULT 0,
    workflow_exec_id   VARCHAR(64)  NOT NULL DEFAULT '',
    workflow_node_id   VARCHAR(64)  NOT NULL DEFAULT '',
    notify_pending     TINYINT      NOT NULL DEFAULT 0,
    created_at         BIGINT       NOT NULL,
    started_at         BIGINT       NOT NULL DEFAULT 0,
    finished_at        BIGINT       NOT NULL DEFAULT 0,
    updated_at         BIGINT       NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_jobs_queue ON mps_jobs(state, priority DESC, created_at);
CREATE INDEX idx_mps_jobs_tenant ON mps_jobs(tenant_id, created_at DESC);
CREATE INDEX idx_mps_jobs_lease ON mps_jobs(state, lease_until);
CREATE INDEX idx_mps_jobs_workflow ON mps_jobs(workflow_exec_id);
CREATE INDEX idx_mps_jobs_notify ON mps_jobs(notify_pending);

CREATE TABLE IF NOT EXISTS mps_idempotency (
    tenant_id         BIGINT       NOT NULL,
    client_request_id VARCHAR(128) NOT NULL,
    job_id            VARCHAR(64)  NOT NULL,
    created_at        BIGINT       NOT NULL,
    PRIMARY KEY (tenant_id, client_request_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS mps_workflow_executions (
    id                VARCHAR(64)  NOT NULL,
    tenant_id         BIGINT       NOT NULL,
    workflow_id       BIGINT       NOT NULL,
    state             VARCHAR(32)  NOT NULL,
    input             MEDIUMTEXT   NOT NULL,
    user_data         MEDIUMTEXT   NOT NULL,
    client_request_id VARCHAR(128) NOT NULL DEFAULT '',
    activities        MEDIUMTEXT   NOT NULL,
    worker_id         VARCHAR(128) NOT NULL DEFAULT '',
    lease_until       BIGINT       NOT NULL DEFAULT 0,
    created_at        BIGINT       NOT NULL,
    finished_at       BIGINT       NOT NULL DEFAULT 0,
    updated_at        BIGINT       NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_wf_exec_tenant ON mps_workflow_executions(tenant_id, created_at DESC);
CREATE INDEX idx_mps_wf_exec_state ON mps_workflow_executions(state, lease_until);

CREATE TABLE IF NOT EXISTS mps_notifications (
    id            BIGINT AUTO_INCREMENT,
    job_id        VARCHAR(64) NOT NULL,
    event_type    VARCHAR(64) NOT NULL,
    url           VARCHAR(512) NOT NULL,
    payload       MEDIUMTEXT NOT NULL,
    status        VARCHAR(32) NOT NULL DEFAULT 'Pending',
    attempts      BIGINT      NOT NULL DEFAULT 0,
    next_retry_at BIGINT      NOT NULL DEFAULT 0,
    last_error    MEDIUMTEXT NOT NULL,
    created_at    BIGINT      NOT NULL,
    updated_at    BIGINT      NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_notifications_pending ON mps_notifications(status, next_retry_at);
