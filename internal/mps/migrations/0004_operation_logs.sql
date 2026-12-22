-- Operation logs (DESIGN-PLATFORM.md 4.2): one row per API call, written
-- in batches by the audit logger and read back with DescribeOperationLogs.
-- params is a summary of the call's parameters with credentials masked;
-- the common protocol parameters (signature, nonce, timestamp) are not
-- stored at all.

CREATE TABLE IF NOT EXISTS mps_operation_logs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id     INTEGER NOT NULL DEFAULT 0,
    access_key_id TEXT NOT NULL DEFAULT '',
    role          TEXT NOT NULL DEFAULT '',
    action        TEXT NOT NULL,
    request_id    TEXT NOT NULL DEFAULT '',
    client_ip     TEXT NOT NULL DEFAULT '',
    status        INTEGER NOT NULL DEFAULT 0,
    code          TEXT NOT NULL DEFAULT '',
    duration_ms   INTEGER NOT NULL DEFAULT 0,
    params        TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mps_oplogs_tenant ON mps_operation_logs(tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_mps_oplogs_created ON mps_operation_logs(created_at);
