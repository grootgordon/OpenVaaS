-- Each part attempt has an immutable object. A late writer never overwrites
-- the bytes chosen by another writer or a finalizer.
CREATE TABLE IF NOT EXISTS vod_upload_parts (
    part_id      TEXT NOT NULL PRIMARY KEY,
    tenant_id    INTEGER NOT NULL,
    upload_id    TEXT NOT NULL,
    part_no      INTEGER NOT NULL,
    object_key   TEXT NOT NULL,
    size_bytes   INTEGER NOT NULL DEFAULT 0,
    sha256_hex   TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL,
    created_at   INTEGER NOT NULL
);
CREATE INDEX idx_vod_parts_upload ON vod_upload_parts(tenant_id, upload_id, status, part_no);
CREATE INDEX idx_vod_parts_gc ON vod_upload_parts(status, created_at);
