-- Buckets become a per-tenant namespace (DESIGN-PLATFORM.md 5.2): the
-- registry key changes from the bucket name to (tenant, bucket name), so a
-- tenant can no longer register a name that belongs to somebody else, and
-- Input.Bucket resolves inside the caller's tenant.
--
-- The table also gains the columns of a tenant owned bucket: the endpoint
-- and credentials of the tenant's own S3 compatible storage (encrypted
-- with the master key), its status and the last successful probe.
--
-- SQLite cannot change a primary key in place, so the table is rebuilt:
-- create, copy, drop, rename. Existing rows become platform buckets of
-- their current tenant.

CREATE TABLE mps_buckets_new (
    tenant_id         INTEGER NOT NULL DEFAULT 0,
    name              TEXT NOT NULL,
    kind              TEXT NOT NULL DEFAULT 'platform',
    store             TEXT NOT NULL DEFAULT '',
    endpoint          TEXT NOT NULL DEFAULT '',
    region            TEXT NOT NULL DEFAULT '',
    access_key_id     TEXT NOT NULL DEFAULT '',
    secret_cipher     TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL DEFAULT 'Active',
    last_validated_at INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, name)
);

INSERT INTO mps_buckets_new(tenant_id, name, kind, store, status, created_at, updated_at)
    SELECT tenant_id, name, 'platform', store, 'Active', created_at, created_at FROM mps_buckets;

DROP TABLE mps_buckets;

ALTER TABLE mps_buckets_new RENAME TO mps_buckets;

CREATE INDEX idx_mps_buckets_tenant ON mps_buckets(tenant_id);
