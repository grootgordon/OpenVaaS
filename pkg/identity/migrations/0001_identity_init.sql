-- Shared identity store: tenants and access keys with neutral table names.
-- The identity database can be a standalone database (identity.database in
-- the service configuration) shared by MPS and VOD, or the service's own
-- database when no separate one is configured (DESIGN-PLATFORM.md 4.2).

CREATE TABLE IF NOT EXISTS tenants (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    role TEXT NOT NULL DEFAULT 'user',
    status TEXT NOT NULL DEFAULT 'Active',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS access_keys (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id INTEGER NOT NULL,
    access_key_id TEXT NOT NULL UNIQUE,
    secret_cipher TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'Active',
    created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_access_keys_tenant ON access_keys(tenant_id);
