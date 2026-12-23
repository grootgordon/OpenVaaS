-- Claims allow a different process to resume a pull after its worker stops.
ALTER TABLE vod_url_upload_jobs ADD COLUMN claim_id VARCHAR(32) NOT NULL DEFAULT '';
CREATE INDEX idx_vod_pull_owner ON vod_url_upload_jobs(tenant_id, created_at);
CREATE INDEX idx_vod_callback_owner ON vod_callbacks(tenant_id, id);
-- SQLite already uses TEXT for these columns. Leave room for encrypted URLs.
ALTER TABLE vod_url_upload_jobs MODIFY COLUMN source_url MEDIUMTEXT NOT NULL;
ALTER TABLE vod_tenant_settings MODIFY COLUMN callback_url MEDIUMTEXT NOT NULL;
