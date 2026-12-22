# OpenVaaS 部署文档

> 面向运维。日常处置见 [OPERATIONS.md](OPERATIONS.md)，SDK 用法见 [SDK.md](SDK.md)。
> 配置项的完整定义以 `internal/mps/server.go` 的 `Config`、`internal/vod/config.go` 为准；
> 容器配置样例见 `deploy/config/*.yaml`。

## 1. 部署形态

| 形态 | 适用 | 依赖 | 启动 |
|---|---|---|---|
| 一体化进程 | 开发、演示、单机小规模 | FFmpeg | `openvaas serve --data ./data` |
| 容器拓扑（compose） | 准生产 | Docker / Podman | `docker compose -f deploy/docker-compose.yaml up --build` |
| 分进程自建 | 生产 | MySQL、Redis、S3 兼容存储、FFmpeg | 见 3.3 |

容器拓扑里的角色：

| 服务 | 进程 | 角色 | 副本 |
|---|---|---|---|
| `mps` | `openmps` | OpenAPI、分发器、回收器、通知、工作流推进 | API 可多副本；后台循环只在一个进程（`roles`） |
| `mps-worker` | `openmps-worker` | 转码 worker，自带 `/metrics`、`/healthz` | 无状态，水平扩 |
| `vod` | `openvod` | VOD 控制面 | 可多副本 |
| `edge` | `openvaas-edge` | CDN 边缘节点 | 按需 |
| `mysql` / `redis` / `minio` | 基础设施 | 数据库、队列、对象存储 | 1（生产用外部托管服务） |

## 2. 快速开始（一体化）

```bash
make build
./bin/openvaas serve --data ./data          # VOD :8080、MPS :8090、边缘 :8082
./scripts/demo.sh                            # 上传 → 转码 → 经边缘播放
make sdk-smoke                               # 四个 SDK 的冒烟
```

零外部依赖：SQLite、本地文件系统存储、数据库轮询分发（`dispatch.mode=db`）。

## 3. 容器拓扑

### 3.1 准备

```bash
cp deploy/.env.example deploy/.env           # 填密钥；对象存储默认用内置 MinIO
docker compose -f deploy/docker-compose.yaml up --build
docker compose -f deploy/docker-compose.yaml up --build --scale mps-worker=3
```

必须设置的变量：`OPENVAAS_MASTER_KEY`（`openssl rand -base64 32`）、`OPENVAAS_ROOT_SK`、
`OPENMPS_SERVICE_SK`、`OPENVAAS_DEMO_SK`、`OPENVAAS_INTERNAL_TOKEN`、`OPENMPS_CALLBACK_SECRET`。

### 3.2 两个开关

| 变量 | 默认 | 作用 |
|---|---|---|
| `OPENVAAS_DB_DRIVER` | `sqlite` | `mysql`：MPS、VOD 与身份库都用 `OPENVAAS_MYSQL_DSN` 指向的 MySQL 5.7（`migrations-mysql` 脚本） |
| `OPENVAAS_DISPATCH_MODE` | `db` | `queue`：分发器把作业 ID 放进 Redis 队列，worker 按 ID 认领；限流与 Nonce 同时改用 Redis |

### 3.3 分进程自建（生产）

```bash
# 控制面（单实例：后台循环都在这里）
openmps -config /etc/openvaas/mps.yaml -roles api,dispatcher,reaper,notifier,workflow
# 只提供接口的副本（可多个）
openmps -config /etc/openvaas/mps.yaml -roles api
# worker（任意多个；容器标签注入 OPENVAAS_WORKER_CAPABILITY）
openmps-worker -config /etc/openvaas/mps.yaml -concurrency 2
# VOD 与边缘
openvod -config /etc/openvaas/vod.yaml
openvaas-edge -config /etc/openvaas/edge.yaml
```

多台机器分开部署时，**身份库必须是 MySQL**（`identity.database` 与服务库指向同一个 schema），
否则每台机器各有一份租户和密钥。

## 4. 配置项

### 4.1 数据库与身份

| 项 | 说明 |
|---|---|
| `database.driver` / `database.path` / `database.dsn` | `sqlite`（默认，文件）或 `mysql`（DSN，如 `user:pw@tcp(host:3306)/openvaas`） |
| `identity.database` | 身份库；不配则用服务自己的库。**MPS 与 VOD 必须指向同一个身份库** |

迁移在启动时自动执行（`schema_migrations`），只增不改。

### 4.2 作业分发

| 项 | 默认 | 说明 |
|---|---|---|
| `dispatch.mode` | `db` | `db` 数据库轮询；`queue` Redis 队列 |
| `dispatch.redis.mode` / `addr` / `password` / `tls` | `standalone` | 集群填 `cluster`，地址逗号分隔 |
| `dispatch.queue_prefix` | `openvaas:mps:queue:` | 队列键前缀 |
| `dispatch.interval` | `200ms` | 分发轮次 |
| `dispatch.reconcile_interval` / `reconcile_after` | `15s` / `30s` | 对账周期；入队超过多久算"可能丢了" |
| `dispatch.worker_stale_after` | `30s` | 多久没心跳算离线 |
| `dispatch.min_queue_length` / `queue_factor` | `16` / `2` | 队列上限 = 在线正常 worker 总并发 × 2，最低 16 |

Redis 地址和密码要注入控制面和**每一个** worker；配置文件里只写 `${OPENVAAS_REDIS_ADDR}` 这样的变量名。

### 4.3 存储

| 项 | 说明 |
|---|---|
| `storage.stores.<name>` | 平台存储实例（`fs` 或 `s3`） |
| `storage.endpoint_allowlist[]` | 租户可登记自有桶的端点；每项带 `path_style` / `use_ssl` / `region`。**空表示不允许登记自有桶** |

登记自有桶还要求配置了主密钥（`security.master_key`）。

### 4.4 worker

| 项 | 默认 | 说明 |
|---|---|---|
| `worker.concurrency` | 2 | 并发槽位 |
| `worker.lease_duration` | `30s` | 租约；每 1/3 续租一次 |
| `worker.max_attempts` | 3 | 可重试错误的最大尝试次数 |
| `worker.job_timeout` | `6h` | 单次尝试的上限，超时 `JobTimeout` |
| `worker.listen` | `:8091` | worker 进程的 `/metrics`、`/healthz` |
| `worker.capability.*` | 见样例 | 容器标签 → 能力类：`label_env`、`gpu_values`、`gpu_prefixes`、`class_template`、`default_class` |
| `worker.fallback_poll_interval` | `2s` | 队列不可达时数据库轮询的间隔 |

### 4.5 限流、审计、角色

| 项 | 默认 | 说明 |
|---|---|---|
| `ratelimit.enabled` / `user` / `service` / `actions` | 开 / 50 QPS·突发 100 / 200·400 | 租户 × 动作令牌桶；服务账号单独一档；root 不限 |
| `audit.enabled` / `retention` | 开 / 30 天 | 每次调用记一条，`DescribeOperationLogs` 查询 |
| `roles` | 全部 | `api,dispatcher,reaper,notifier,workflow`；后台循环只在一个进程 |

### 4.6 安全

| 项 | 说明 |
|---|---|
| `security.master_key` | base64 的 32 字节密钥，加密 AK Secret、回调密钥、自有桶密钥；不配则拒绝登记自有桶 |
| `security.root_access_key_id` / `..._secret` | 平台管理员 |
| `bootstrap.*` | 服务账号与演示租户；幂等。worker 进程用 `bootstrap.disabled: true`（`openmps-worker` 自动设置） |

## 5. 升级与排空

- **worker**：给进程发 `SIGTERM` 进入排空——不再领新作业，在跑的跑完，登记表置 `Draining`，
  空闲后置 `Drained` 并退出；第二个信号立即中止在跑的作业（改回排队）。滚动升级逐个排空即可。
- **控制面**：后台循环单实例，升级时短暂不可用（队列里的 ID 还在，worker 继续取；对账兜底）。
  API 多副本时逐个重启。
- **数据库**：迁移只增不改，升级前照常备份。

## 6. 验收清单

```bash
curl -s http://<mps>:8090/healthz
curl -s http://<worker>:8091/healthz
curl -s http://<mps>:8090/metrics | grep -E 'openvaas_mps_(queue_length|workers_online|jobs\{)'
make test && make test-minio && make test-redis     # 回归
make sdk-smoke                                       # 四个 SDK 的"提交 → 查询 → 收回调"
```

## 7. 已知限制

- 容器编排（compose）尚未在容器内实测（用户决定本机不跑容器；见 `docs/GOAL-MPS-PROGRESS.md` 的遗留 L-1）。
  替代验证是 `scripts/verify-topology.sh`：用同一份 `deploy/config/*.yaml` 和 compose 的同名环境变量，
  以宿主进程把整套拓扑跑在真实 MySQL / Redis / MinIO 上（上传 → 转码 → 回调 → 边缘播放）；它不覆盖
  镜像、healthcheck 与 compose 本身。
- MySQL 路径已在真实 MySQL 8.0.30 上跑通（`make test-mysql`，18 个包全绿）。目标版本是 5.7
  （依赖 DYNAMIC 行格式），不支持 5.6；5.7 上仍只有静态保证，上线前请在目标版本上重跑一次 `make test-mysql`。
- worker 重启或崩溃后，作业从零重跑（没有断点续转）。
