-- An identity can be removed while its resources are retained by services.
-- IDs remain reserved for the life of this installation.
CREATE TABLE IF NOT EXISTS tenant_ids (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY
) ENGINE=InnoDB AUTO_INCREMENT=1001;
INSERT IGNORE INTO tenant_ids(id) SELECT id FROM tenants;
