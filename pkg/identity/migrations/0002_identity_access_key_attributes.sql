-- Access key attributes (DESIGN-PLATFORM.md 4.2, G-02): a name for the
-- key's purpose, a scope (full or readonly) and the time it was last used.

ALTER TABLE access_keys ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE access_keys ADD COLUMN scope TEXT NOT NULL DEFAULT 'full';
ALTER TABLE access_keys ADD COLUMN last_used_at INTEGER NOT NULL DEFAULT 0;
