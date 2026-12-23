-- A VOD bucket is also exposed to the account through MPS.
CREATE UNIQUE INDEX IF NOT EXISTS uq_vod_bucket_owner ON vod_tenant_settings(store, bucket);
