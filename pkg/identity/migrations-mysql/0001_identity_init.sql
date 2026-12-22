-- Shared identity store (tenants and access keys), MySQL 5.7 compatible
-- dialect. Tenant ids are allocated by AUTO_INCREMENT starting at 1001 so
-- they look like cloud account ids (DESIGN-PLATFORM.md 8.3).

CREATE TABLE IF NOT EXISTS tenants (
    id         BIGINT AUTO_INCREMENT,
    name       VARCHAR(255) NOT NULL,
    role       VARCHAR(32)  NOT NULL DEFAULT 'user',
    status     VARCHAR(32)  NOT NULL DEFAULT 'Active',
    created_at BIGINT       NOT NULL,
    updated_at BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenants_name (name)
) ENGINE=InnoDB AUTO_INCREMENT=1001 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS access_keys (
    id            BIGINT AUTO_INCREMENT,
    tenant_id     BIGINT       NOT NULL,
    access_key_id VARCHAR(128) NOT NULL,
    secret_cipher MEDIUMTEXT   NOT NULL,
    status        VARCHAR(32)  NOT NULL DEFAULT 'Active',
    created_at    BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uq_access_keys_ak (access_key_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_access_keys_tenant ON access_keys(tenant_id);
