-- An identity can be removed while its resources are retained by services.
-- IDs remain reserved for the life of this installation.
CREATE TABLE IF NOT EXISTS tenant_ids (
    id INTEGER PRIMARY KEY AUTOINCREMENT
);
INSERT OR IGNORE INTO tenant_ids(id) SELECT id FROM tenants;
