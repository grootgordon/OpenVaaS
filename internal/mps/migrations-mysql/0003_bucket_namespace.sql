-- Buckets become a per-tenant namespace (DESIGN-PLATFORM.md 5.2): the
-- registry key changes from the bucket name to (tenant, bucket name), so a
-- tenant can no longer register a name that belongs to somebody else, and
-- Input.Bucket resolves inside the caller's tenant.
--
-- The table also gains the columns of a tenant owned bucket: the endpoint
-- and credentials of the tenant's own S3 compatible storage (encrypted
-- with the master key), its status and the last successful probe.
--
-- MySQL changes the primary key in place. Existing rows become platform
-- buckets of their current tenant; the added NOT NULL columns get their
-- implicit defaults ('' for text, 0 for numbers).

ALTER TABLE mps_buckets
    DROP PRIMARY KEY,
    ADD COLUMN kind VARCHAR(32) NOT NULL DEFAULT 'platform',
    ADD COLUMN endpoint VARCHAR(512) NOT NULL DEFAULT '',
    ADD COLUMN region VARCHAR(64) NOT NULL DEFAULT '',
    ADD COLUMN access_key_id VARCHAR(128) NOT NULL DEFAULT '',
    ADD COLUMN secret_cipher MEDIUMTEXT NOT NULL,
    ADD COLUMN status VARCHAR(32) NOT NULL DEFAULT 'Active',
    ADD COLUMN last_validated_at BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN updated_at BIGINT NOT NULL DEFAULT 0,
    ADD PRIMARY KEY (tenant_id, name);
