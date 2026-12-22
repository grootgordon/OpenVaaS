-- OpenVaaS VOD schema, MySQL 5.7 compatible dialect (DESIGN-PLATFORM.md 8.3).
-- Same shape as migrations/0001_init.sql (SQLite) with the dialect swaps:
--   * INTEGER unix-ms timestamps -> BIGINT; REAL -> DOUBLE; booleans -> TINYINT
--   * short TEXT columns with defaults -> VARCHAR keeping the default
--   * JSON / long payloads -> MEDIUMTEXT without defaults (every INSERT
--     writes all columns explicitly)
--   * AUTOINCREMENT -> AUTO_INCREMENT; CREATE INDEX without IF NOT EXISTS
--     (schema_migrations runs each file exactly once)
--   * case sensitive collation on id-like text keys

CREATE TABLE IF NOT EXISTS vod_tenant_settings (
    tenant_id                BIGINT       NOT NULL,
    bucket                   VARCHAR(255) NOT NULL,
    store                    VARCHAR(64)  NOT NULL DEFAULT '',
    mps_pipeline_id          BIGINT       NOT NULL DEFAULT 0,
    quota_storage_bytes      BIGINT       NOT NULL DEFAULT 0,
    quota_transcode_seconds  BIGINT       NOT NULL DEFAULT 0,
    play_key_cipher          MEDIUMTEXT   NOT NULL,
    callback_url             VARCHAR(1024) NOT NULL DEFAULT '',
    callback_key_cipher      MEDIUMTEXT   NOT NULL,
    callback_events          MEDIUMTEXT   NOT NULL,
    created_at               BIGINT       NOT NULL,
    updated_at               BIGINT       NOT NULL,
    PRIMARY KEY (tenant_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS vod_categories (
    id         BIGINT AUTO_INCREMENT,
    tenant_id  BIGINT       NOT NULL,
    parent_id  BIGINT       NOT NULL DEFAULT 0,
    name       VARCHAR(255) NOT NULL,
    level      BIGINT       NOT NULL DEFAULT 1,
    sort       BIGINT       NOT NULL DEFAULT 0,
    created_at BIGINT       NOT NULL,
    updated_at BIGINT       NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_categories_tenant ON vod_categories(tenant_id, parent_id);

CREATE TABLE IF NOT EXISTS vod_videos (
    video_id          VARCHAR(64)  NOT NULL,
    tenant_id         BIGINT       NOT NULL,
    title             VARCHAR(512) NOT NULL DEFAULT '',
    description       MEDIUMTEXT   NOT NULL,
    category_id       BIGINT       NOT NULL DEFAULT 0,
    tags              MEDIUMTEXT   NOT NULL,
    status            VARCHAR(32)  NOT NULL,
    cover_url         VARCHAR(1024) NOT NULL DEFAULT '',
    duration          DOUBLE       NOT NULL DEFAULT 0,
    media_info        MEDIUMTEXT   NOT NULL,
    storage_bucket    VARCHAR(255) NOT NULL,
    source_key        VARCHAR(512) NOT NULL DEFAULT '',
    source_size       BIGINT       NOT NULL DEFAULT 0,
    source_etag       VARCHAR(128) NOT NULL DEFAULT '',
    template_group_id BIGINT       NOT NULL DEFAULT 0,
    workflow_id       BIGINT       NOT NULL DEFAULT 0,
    user_data         MEDIUMTEXT   NOT NULL,
    created_at        BIGINT       NOT NULL,
    updated_at        BIGINT       NOT NULL,
    deleted_at        BIGINT       NOT NULL DEFAULT 0,
    PRIMARY KEY (video_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_videos_tenant ON vod_videos(tenant_id, created_at DESC);
CREATE INDEX idx_vod_videos_category ON vod_videos(tenant_id, category_id);

CREATE TABLE IF NOT EXISTS vod_streams (
    id          VARCHAR(64)  NOT NULL,
    video_id    VARCHAR(64)  NOT NULL,
    tenant_id   BIGINT       NOT NULL,
    task_id     VARCHAR(64)  NOT NULL DEFAULT '',
    job_id      VARCHAR(64)  NOT NULL DEFAULT '',
    definition  VARCHAR(64)  NOT NULL DEFAULT '',
    format      VARCHAR(64)  NOT NULL DEFAULT '',
    codec       VARCHAR(64)  NOT NULL DEFAULT '',
    width       BIGINT       NOT NULL DEFAULT 0,
    height      BIGINT       NOT NULL DEFAULT 0,
    fps         DOUBLE       NOT NULL DEFAULT 0,
    bitrate     BIGINT       NOT NULL DEFAULT 0,
    duration    DOUBLE       NOT NULL DEFAULT 0,
    size        BIGINT       NOT NULL DEFAULT 0,
    object_key  VARCHAR(512) NOT NULL,
    master_key  VARCHAR(512) NOT NULL DEFAULT '',
    encrypt     TINYINT      NOT NULL DEFAULT 0,
    status      VARCHAR(32)  NOT NULL,
    created_at  BIGINT       NOT NULL,
    updated_at  BIGINT       NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_streams_video ON vod_streams(video_id, status);
CREATE INDEX idx_vod_streams_tenant ON vod_streams(tenant_id);

CREATE TABLE IF NOT EXISTS vod_images (
    image_id       VARCHAR(64)  NOT NULL,
    tenant_id      BIGINT       NOT NULL,
    title          VARCHAR(512) NOT NULL DEFAULT '',
    description    MEDIUMTEXT   NOT NULL,
    category_id    BIGINT       NOT NULL DEFAULT 0,
    tags           MEDIUMTEXT   NOT NULL,
    storage_bucket VARCHAR(255) NOT NULL,
    object_key     VARCHAR(512) NOT NULL,
    size           BIGINT       NOT NULL DEFAULT 0,
    width          BIGINT       NOT NULL DEFAULT 0,
    height         BIGINT       NOT NULL DEFAULT 0,
    format         VARCHAR(32)  NOT NULL DEFAULT '',
    created_at     BIGINT       NOT NULL,
    updated_at     BIGINT       NOT NULL,
    deleted_at     BIGINT       NOT NULL DEFAULT 0,
    PRIMARY KEY (image_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_images_tenant ON vod_images(tenant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS vod_attached_files (
    file_id        VARCHAR(64)  NOT NULL,
    tenant_id      BIGINT       NOT NULL,
    video_id       VARCHAR(64)  NOT NULL DEFAULT '',
    title          VARCHAR(512) NOT NULL DEFAULT '',
    file_name      VARCHAR(512) NOT NULL DEFAULT '',
    file_ext       VARCHAR(32)  NOT NULL DEFAULT '',
    storage_bucket VARCHAR(255) NOT NULL,
    object_key     VARCHAR(512) NOT NULL,
    size           BIGINT       NOT NULL DEFAULT 0,
    status         VARCHAR(32)  NOT NULL,
    created_at     BIGINT       NOT NULL,
    updated_at     BIGINT       NOT NULL,
    PRIMARY KEY (file_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_attached_tenant ON vod_attached_files(tenant_id, video_id);

CREATE TABLE IF NOT EXISTS vod_upload_sessions (
    id              VARCHAR(64)  NOT NULL,
    kind            VARCHAR(32)  NOT NULL,
    tenant_id       BIGINT       NOT NULL,
    token_hash      VARCHAR(128) NOT NULL,
    storage_bucket  VARCHAR(255) NOT NULL,
    object_key      VARCHAR(512) NOT NULL,
    expected_size   BIGINT       NOT NULL DEFAULT 0,
    status          VARCHAR(32)  NOT NULL,
    expires_at      BIGINT       NOT NULL,
    created_at      BIGINT       NOT NULL,
    updated_at      BIGINT       NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS vod_url_upload_jobs (
    job_id            VARCHAR(64)   NOT NULL,
    tenant_id         BIGINT        NOT NULL,
    source_url        VARCHAR(2048) NOT NULL,
    file_name         VARCHAR(512)  NOT NULL DEFAULT '',
    video_id          VARCHAR(64)   NOT NULL DEFAULT '',
    title             VARCHAR(512)  NOT NULL DEFAULT '',
    category_id       BIGINT        NOT NULL DEFAULT 0,
    tags              MEDIUMTEXT    NOT NULL,
    description       MEDIUMTEXT    NOT NULL,
    cover_url         VARCHAR(1024) NOT NULL DEFAULT '',
    template_group_id BIGINT        NOT NULL DEFAULT 0,
    user_data         MEDIUMTEXT    NOT NULL,
    status            VARCHAR(32)   NOT NULL,
    code              VARCHAR(64)   NOT NULL DEFAULT '',
    message           MEDIUMTEXT    NOT NULL,
    created_at        BIGINT        NOT NULL,
    updated_at        BIGINT        NOT NULL,
    PRIMARY KEY (job_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_url_upload_status ON vod_url_upload_jobs(status, created_at);

CREATE TABLE IF NOT EXISTS vod_transcode_template_groups (
    id         BIGINT AUTO_INCREMENT,
    tenant_id  BIGINT       NOT NULL,
    name       VARCHAR(255) NOT NULL,
    is_default TINYINT      NOT NULL DEFAULT 0,
    templates  MEDIUMTEXT   NOT NULL,
    created_at BIGINT       NOT NULL,
    updated_at BIGINT       NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_tpl_groups_tenant ON vod_transcode_template_groups(tenant_id);

CREATE TABLE IF NOT EXISTS vod_watermarks (
    id         BIGINT AUTO_INCREMENT,
    tenant_id  BIGINT       NOT NULL,
    name       VARCHAR(255) NOT NULL,
    config     MEDIUMTEXT   NOT NULL,
    created_at BIGINT       NOT NULL,
    updated_at BIGINT       NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_watermarks_tenant ON vod_watermarks(tenant_id);

CREATE TABLE IF NOT EXISTS vod_transcode_tasks (
    task_id           VARCHAR(64)  NOT NULL,
    video_id          VARCHAR(64)  NOT NULL,
    tenant_id         BIGINT       NOT NULL,
    template_group_id BIGINT       NOT NULL DEFAULT 0,
    mps_job_id        VARCHAR(64)  NOT NULL DEFAULT '',
    status            VARCHAR(32)  NOT NULL,
    streams           MEDIUMTEXT   NOT NULL,
    error_code        VARCHAR(64)  NOT NULL DEFAULT '',
    error_message     MEDIUMTEXT   NOT NULL,
    user_data         MEDIUMTEXT   NOT NULL,
    created_at        BIGINT       NOT NULL,
    updated_at        BIGINT       NOT NULL,
    finished_at       BIGINT       NOT NULL DEFAULT 0,
    PRIMARY KEY (task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_transcode_tasks_video ON vod_transcode_tasks(video_id, created_at DESC);
CREATE INDEX idx_vod_transcode_tasks_status ON vod_transcode_tasks(status, created_at);

CREATE TABLE IF NOT EXISTS vod_snapshot_jobs (
    job_id        VARCHAR(64)  NOT NULL,
    video_id      VARCHAR(64)  NOT NULL,
    tenant_id     BIGINT       NOT NULL,
    snapshot_type VARCHAR(32)  NOT NULL,
    config        MEDIUMTEXT   NOT NULL,
    mps_job_id    VARCHAR(64)  NOT NULL DEFAULT '',
    status        VARCHAR(32)  NOT NULL,
    result        MEDIUMTEXT   NOT NULL,
    error_message MEDIUMTEXT   NOT NULL,
    created_at    BIGINT       NOT NULL,
    updated_at    BIGINT       NOT NULL,
    PRIMARY KEY (job_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_snapshot_jobs_video ON vod_snapshot_jobs(video_id, created_at DESC);

CREATE TABLE IF NOT EXISTS vod_domains (
    domain_name    VARCHAR(255)  NOT NULL,
    tenant_id      BIGINT        NOT NULL,
    cname          VARCHAR(255)  NOT NULL DEFAULT '',
    status         VARCHAR(32)   NOT NULL DEFAULT 'Enabled',
    source_type    VARCHAR(32)   NOT NULL DEFAULT 'oss',
    origin_address VARCHAR(1024) NOT NULL DEFAULT '',
    description    MEDIUMTEXT    NOT NULL,
    created_at     BIGINT        NOT NULL,
    updated_at     BIGINT        NOT NULL,
    PRIMARY KEY (domain_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_domains_tenant ON vod_domains(tenant_id);

CREATE TABLE IF NOT EXISTS vod_domain_configs (
    domain_name   VARCHAR(255) NOT NULL,
    function_name VARCHAR(64)  NOT NULL,
    config        MEDIUMTEXT   NOT NULL,
    updated_at    BIGINT       NOT NULL,
    PRIMARY KEY (domain_name, function_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS vod_refresh_tasks (
    task_id     VARCHAR(64)   NOT NULL,
    tenant_id   BIGINT        NOT NULL,
    task_type   VARCHAR(32)   NOT NULL,
    domain_name VARCHAR(255)  NOT NULL DEFAULT '*',
    object_path VARCHAR(1024) NOT NULL,
    status      VARCHAR(32)   NOT NULL DEFAULT 'Pending',
    created_at  BIGINT        NOT NULL,
    updated_at  BIGINT        NOT NULL,
    PRIMARY KEY (task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_refresh_tasks_tenant ON vod_refresh_tasks(tenant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS vod_edge_tasks (
    id              BIGINT AUTO_INCREMENT,
    refresh_task_id VARCHAR(64)   NOT NULL DEFAULT '',
    task_type       VARCHAR(32)   NOT NULL,
    domain_name     VARCHAR(255)  NOT NULL DEFAULT '*',
    object_path     VARCHAR(1024) NOT NULL,
    acked           TINYINT       NOT NULL DEFAULT 0,
    created_at      BIGINT        NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_edge_tasks_pending ON vod_edge_tasks(acked, id);

CREATE TABLE IF NOT EXISTS vod_domain_usage (
    domain_name   VARCHAR(255) NOT NULL,
    hour_ts       BIGINT       NOT NULL,
    traffic_bytes BIGINT       NOT NULL DEFAULT 0,
    hit_bytes     BIGINT       NOT NULL DEFAULT 0,
    requests      BIGINT       NOT NULL DEFAULT 0,
    PRIMARY KEY (domain_name, hour_ts)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS vod_callbacks (
    id            BIGINT AUTO_INCREMENT,
    tenant_id     BIGINT      NOT NULL,
    event_type    VARCHAR(64) NOT NULL,
    payload       MEDIUMTEXT NOT NULL,
    status        VARCHAR(32) NOT NULL DEFAULT 'Pending',
    attempts      BIGINT      NOT NULL DEFAULT 0,
    next_retry_at BIGINT      NOT NULL DEFAULT 0,
    last_error    MEDIUMTEXT NOT NULL,
    created_at    BIGINT      NOT NULL,
    updated_at    BIGINT      NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_callbacks_pending ON vod_callbacks(status, next_retry_at);

CREATE TABLE IF NOT EXISTS vod_usage_daily (
    tenant_id         BIGINT      NOT NULL,
    date              VARCHAR(10) NOT NULL,
    storage_bytes     BIGINT      NOT NULL DEFAULT 0,
    transcode_seconds DOUBLE      NOT NULL DEFAULT 0,
    cdn_traffic_bytes BIGINT      NOT NULL DEFAULT 0,
    cdn_requests      BIGINT      NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
