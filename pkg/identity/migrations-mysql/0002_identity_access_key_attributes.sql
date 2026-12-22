-- Access key attributes (DESIGN-PLATFORM.md 4.2, G-02), MySQL 5.7 dialect:
-- a name for the key's purpose, a scope (full or readonly) and the time it
-- was last used.

ALTER TABLE access_keys
    ADD COLUMN name VARCHAR(255) NOT NULL DEFAULT '',
    ADD COLUMN scope VARCHAR(16) NOT NULL DEFAULT 'full',
    ADD COLUMN last_used_at BIGINT NOT NULL DEFAULT 0;
