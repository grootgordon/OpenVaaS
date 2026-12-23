-- Each part attempt has an immutable object. A late writer never overwrites
-- the bytes chosen by another writer or a finalizer.
CREATE TABLE IF NOT EXISTS vod_upload_parts (
    part_id      VARCHAR(32) NOT NULL PRIMARY KEY,
    tenant_id    BIGINT NOT NULL,
    upload_id    VARCHAR(64) NOT NULL,
    part_no      INTEGER NOT NULL,
    object_key   VARCHAR(640) NOT NULL,
    size_bytes   BIGINT NOT NULL DEFAULT 0,
    sha256_hex   VARCHAR(64) NOT NULL DEFAULT '',
    status       VARCHAR(16) NOT NULL,
    created_at   BIGINT NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_parts_upload ON vod_upload_parts(tenant_id, upload_id, status, part_no);
CREATE INDEX idx_vod_parts_gc ON vod_upload_parts(status, created_at);
