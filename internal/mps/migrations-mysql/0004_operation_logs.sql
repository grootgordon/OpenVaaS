-- Operation logs (DESIGN-PLATFORM.md 4.2), MySQL 5.7 dialect: one row per
-- API call, written in batches by the audit logger and read back with
-- DescribeOperationLogs. params is a summary of the call's parameters with
-- credentials masked; the common protocol parameters (signature, nonce,
-- timestamp) are not stored at all.

CREATE TABLE IF NOT EXISTS mps_operation_logs (
    id            BIGINT AUTO_INCREMENT,
    tenant_id     BIGINT       NOT NULL DEFAULT 0,
    access_key_id VARCHAR(128) NOT NULL DEFAULT '',
    role          VARCHAR(32)  NOT NULL DEFAULT '',
    action        VARCHAR(64)  NOT NULL,
    request_id    VARCHAR(64)  NOT NULL DEFAULT '',
    client_ip     VARCHAR(64)  NOT NULL DEFAULT '',
    status        BIGINT       NOT NULL DEFAULT 0,
    code          VARCHAR(64)  NOT NULL DEFAULT '',
    duration_ms   BIGINT       NOT NULL DEFAULT 0,
    params        MEDIUMTEXT   NOT NULL,
    created_at    BIGINT       NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_mps_oplogs_tenant ON mps_operation_logs(tenant_id, created_at DESC);
CREATE INDEX idx_mps_oplogs_created ON mps_operation_logs(created_at);
