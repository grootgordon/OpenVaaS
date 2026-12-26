-- Several edge nodes poll the control plane. Task acknowledgements move to a
-- per node table so a purge or preload reaches every node, and hourly usage
-- is stored per node so concurrent reporters cannot erase each other's
-- absolute counters.

CREATE TABLE IF NOT EXISTS vod_edge_task_acks (
    edge_task_id BIGINT      NOT NULL,
    node_id      VARCHAR(64) NOT NULL,
    acked_at     BIGINT      NOT NULL,
    PRIMARY KEY (edge_task_id, node_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
CREATE INDEX idx_vod_edge_task_acks_node ON vod_edge_task_acks(node_id);

-- MySQL can change the primary key in place. Existing rows keep node_id ''
-- and count as the legacy node.
ALTER TABLE vod_domain_usage ADD COLUMN node_id VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE vod_domain_usage DROP PRIMARY KEY, ADD PRIMARY KEY (domain_name, hour_ts, node_id);
