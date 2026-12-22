-- Pipeline concurrency quota (DESIGN-PLATFORM.md 7.4/9.1), MySQL 5.7
-- dialect: the dispatcher keeps at most this many jobs of a pipeline in
-- flight (running or waiting in a queue). 0 means no limit.

ALTER TABLE mps_pipelines
    ADD COLUMN max_concurrency BIGINT NOT NULL DEFAULT 0;
