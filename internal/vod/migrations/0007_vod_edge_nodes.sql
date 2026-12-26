-- Several edge nodes poll the control plane. Task acknowledgements move to a
-- per node table so a purge or preload reaches every node, and hourly usage
-- is stored per node so concurrent reporters cannot erase each other's
-- absolute counters.

CREATE TABLE IF NOT EXISTS vod_edge_task_acks (
    edge_task_id INTEGER NOT NULL,
    node_id      TEXT NOT NULL,
    acked_at     INTEGER NOT NULL,
    PRIMARY KEY (edge_task_id, node_id)
);
CREATE INDEX IF NOT EXISTS idx_vod_edge_task_acks_node ON vod_edge_task_acks(node_id);

-- SQLite cannot change a primary key in place: rebuild vod_domain_usage with
-- node_id in the key. Existing rows keep node_id '' and count as the legacy
-- node.
CREATE TABLE IF NOT EXISTS vod_domain_usage_new (
    domain_name   TEXT NOT NULL,
    hour_ts       INTEGER NOT NULL,
    traffic_bytes INTEGER NOT NULL DEFAULT 0,
    hit_bytes     INTEGER NOT NULL DEFAULT 0,
    requests      INTEGER NOT NULL DEFAULT 0,
    node_id       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (domain_name, hour_ts, node_id)
);
INSERT INTO vod_domain_usage_new(domain_name,hour_ts,traffic_bytes,hit_bytes,requests,node_id)
    SELECT domain_name,hour_ts,traffic_bytes,hit_bytes,requests,'' FROM vod_domain_usage;
DROP TABLE vod_domain_usage;
ALTER TABLE vod_domain_usage_new RENAME TO vod_domain_usage;
