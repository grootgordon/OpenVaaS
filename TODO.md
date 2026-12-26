# OpenVaaS backlog

- Remove the legacy `engine: embedded` Go data plane after it has served one release in production ([ADR 0037](docs/adr/0037-openresty-edge.md)).
- Validate the [container topology](docs/ops/DEPLOY.md#3-容器拓扑) on the target runtime, including the new OpenResty-based edge image, volume recovery, health checks and image upgrades.
- Run `make test-mysql` against a MySQL server for edge migration `0007` (`vod_edge_task_acks`, per node usage rows).
- Prune old `vod_edge_tasks` rows so the task table does not grow without bound.
- Optional on the OpenResty data plane: HTTP/3 listener and request slicing for large MP4 files.
- Re-run `make bench-edge` twice on an idle machine and refresh [EDGE-BENCHMARK.md](docs/ops/EDGE-BENCHMARK.md): the current tables were measured while the machine carried two to three cores of unrelated load, so their throughput and latency columns are too low.
- Exercise the [VOD delivery checklist](docs/ops/VOD-DELIVERY.md) with each deployment's network, representative media, concurrency targets and backup policy.
- Verify sticky console routing and concurrent background processing under the target VOD replica count.
