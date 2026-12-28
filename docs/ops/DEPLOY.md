# OpenVaaS 部署文档

> 点播上线前完成[业务交付、升级和回退检查](VOD-DELIVERY.md)。日常处置见 [OPERATIONS.md](OPERATIONS.md)，SDK 用法见 [SDK.md](../api/SDK.md)。
> 配置项的完整定义以 `internal/mps/server.go`、`internal/vod/config.go` 和 `internal/edge/config.go` 中的 `Config` 为准；
> 容器配置样例见 `deploy/config/*.yaml`。

## 1. 部署形态

| 形态 | 适用 | 依赖 | 启动 |
|---|---|---|---|
| 一体化部署 | 开发、演示、单机小规模 | FFmpeg、ffprobe、OpenResty | `openvaas serve --data ./data` |
| 容器拓扑（compose） | 部署环境 | Docker / Podman | `docker compose -f deploy/docker-compose.yaml up --build` |
| 分进程自建 | 生产 | MySQL、Redis、S3 兼容存储、FFmpeg、ffprobe、OpenResty（Edge 节点） | 见 3.3 |

容器拓扑里的角色：

| 服务 | 进程 | 角色 | 副本 |
|---|---|---|---|
| `mps` | `openmps` | OpenAPI、分发器、回收器、通知、工作流推进 | API 可多副本；后台循环只在一个进程（`roles`） |
| `mps-worker` | `openmps-worker` | 转码 worker，自带 `/metrics`、`/healthz` | 无状态，水平扩 |
| `vod` | `openvod` | VOD 控制面 | 先部署单实例，多实例前验证后台任务并发与控制台会话保持 |
| `edge` | `openvaas-edge`（管理进程 + OpenResty 子进程） | CDN 边缘节点 | 按需；每个节点的 `node_id` 必须唯一 |
| `mysql` / `redis` / `minio` | 基础设施 | 数据库、队列、对象存储 | 1（生产用外部托管服务） |

## 2. 快速开始（一体化）

```bash
# 终端一
make openresty  # 首次从源码运行前构建，约 5 分钟
make run        # VOD :8080、MPS :8090、Edge :8082

# 终端二
make demo                  # 上传 → 转码 → 经边缘播放
TMPDIR=/tmp make sdk-smoke # 四个 SDK 的冒烟
```

`make run` 构建并执行 `./bin/openvaas serve --data ./data`。Go 主进程运行 VOD、MPS 和 Edge 管理模块，后者负责启动和监管 OpenResty（nginx + LuaJIT）子进程。`make demo` 连接已启动的服务，`make sdk-smoke` 另起临时实例，指定较短的 `TMPDIR` 可避免 [Unix 套接字路径过长](OPERATIONS.md#210-edge-数据面与多节点)。找不到 OpenResty 时，默认配置下的一体化服务启动失败，依赖 OpenResty 的集成测试会跳过。

一体化模式默认只监听回环地址，使用 SQLite、本地文件系统、进程内 Nonce 与限流、数据库轮询分发（`dispatch.mode=db`）。VOD 与 MPS 控制台分别位于 `http://127.0.0.1:8080/console/` 和 `http://127.0.0.1:8090/console/`。新建账号使用 `play-<uid>.localhost:8082`。

只体验单容器时，在仓库根目录执行 `docker compose -f deploy/quickstart.yaml up --build`。该配置无需准备生产密钥，使用本机回环端口和独立命名卷，不能直接对外开放。分服务部署使用下一节的 `deploy/docker-compose.yaml`。

### 本地联调

日常开发直接运行 MySQL 和 MinIO 二进制。队列模式再启动 Redis。部署环境使用下节的容器配置。选择依据见 [ADR 0033](../adr/0033-development-deployment.md)。

**一次性验证**可直接使用仓库脚本。默认使用临时目录，结束后清理。确保测试端口空闲，使用独立测试实例和凭证。

| 命令 | 本机依赖与覆盖范围 |
|---|---|
| `make openresty` | C 编译器、GNU make、Perl，以及 PCRE2、OpenSSL 和 zlib 开发头文件（macOS 用 Homebrew 的 `openssl@3` 和 `pcre2`）。构建边缘数据面用的 OpenResty 到 `./bin/openresty`。 |
| `make test-minio` | `minio` 或 `MINIO_BIN` 指定的路径。启动临时对象存储并跑回归。 |
| `make test-mysql` | `mysqld` 或 `MYSQLD_BIN` 指定的路径，以及 `mysql` 客户端。也可用 `OPENVAAS_TEST_MYSQL_DSN` 连接有建库和删库权限的专用测试实例。 |
| `make test-redis` | `redis-server`。验证队列分发、对账、故障恢复与跨副本签名防重放。 |
| [`./scripts/verify-topology.sh`](../../scripts/verify-topology.sh) | 需要本机 OpenResty。临时目录较长时用 `TMPDIR=/tmp ./scripts/verify-topology.sh`。使用 Python 3 和仓库 SDK 开通两个账号，运行上述依赖和应用进程，验证隔离、停用、上传、转码、回调、封面和边缘播放。只验证宿主机进程。 |

**持续联调**使用独立的本地目录，保留数据库、对象和配置。如本机尚无 OpenResty，先运行 `make openresty`。启动本机 MySQL，为开发账号准备专用库。设置 `OPENVAAS_MYSQL_DSN` 指向该库，并在两个终端中设置相同的 `OPENVAAS_S3_ACCESS_KEY` 和 `OPENVAAS_S3_SECRET_KEY`。

```sh
# 终端一
mkdir -p data/dev/minio data/dev/config
MINIO_ROOT_USER="${OPENVAAS_S3_ACCESS_KEY}" MINIO_ROOT_PASSWORD="${OPENVAAS_S3_SECRET_KEY}" \
  minio server ./data/dev/minio --address 127.0.0.1:9000
```

如果使用旧版 MinIO（如 `RELEASE.2020-02-27`），将上面命令中的 `MINIO_ROOT_USER` 和 `MINIO_ROOT_PASSWORD` 分别换为 `MINIO_ACCESS_KEY` 和 `MINIO_SECRET_KEY`。应用侧的 `OPENVAAS_S3_*` 变量保持不变。

将下面的 `storage` 配置写入 `data/dev/config/` 下的 `mps.yaml`、`vod.yaml` 和 `edge.yaml`。仅在前两个文件中保留 `database`、`identity` 和 `security`。将 `OPENVAAS_MASTER_KEY` 设为稳定的 32 字节主密钥的 Base64 编码，重启时复用。配置文件中的变量由服务读取时展开。

```yaml
database:
  driver: mysql
  dsn: "${OPENVAAS_MYSQL_DSN}"
identity:
  database:
    driver: mysql
    dsn: "${OPENVAAS_MYSQL_DSN}"
security:
  master_key: "${OPENVAAS_MASTER_KEY}"
storage:
  default: s3
  stores:
    s3:
      type: s3
      endpoint: 127.0.0.1:9000
      region: us-east-1
      access_key: "${OPENVAAS_S3_ACCESS_KEY}"
      secret_key: "${OPENVAAS_S3_SECRET_KEY}"
      use_ssl: false
      path_style: true
```

```sh
# 终端二
make build
./bin/openvaas serve --data ./data/dev --config-dir ./data/dev/config \
  --mps-listen 127.0.0.1:8090 --vod-listen 127.0.0.1:8080 --edge-listen 127.0.0.1:8082
```

打开 [MPS 控制台](http://127.0.0.1:8090/console/)检查任务，或在另一个终端运行 `./scripts/demo.sh` 验证上传和播放。开发密钥与数据只留在本机。

## 3. 容器拓扑

### 3.1 准备

```bash
cp deploy/.env.example deploy/.env           # 填密钥；对象存储默认用内置 MinIO
docker compose -f deploy/docker-compose.yaml up --build
docker compose -f deploy/docker-compose.yaml up --build --scale mps-worker=3
```

必须设置 `OPENVAAS_MASTER_KEY`（`openssl rand -base64 32`）、`OPENVAAS_ROOT_SK`、`OPENMPS_SERVICE_SK`、`OPENVAAS_INTERNAL_TOKEN` 和 `OPENMPS_CALLBACK_SECRET`。为不同用途生成独立密钥。使用 `OPENVAAS_ROOT_AK` 对应的管理员进入 VOD 控制台，创建业务账号，再用业务密钥接入。

首次初始化内置 MySQL 时，可用 `OPENVAAS_MYSQL_USER` 和 `OPENVAAS_MYSQL_PASSWORD` 创建仅授权 `openvaas` 库的应用账号。`OPENVAAS_MYSQL_DSN` 填写相同账号和口令，单独设置 `OPENVAAS_MYSQL_ROOT_PASSWORD`。已有卷须先在数据库中配置账号。外部数据库使用部署方颁发的独立凭证。

分服务模板的 API 和 Edge 默认发布到 `127.0.0.1`。若入口代理位于其他主机，可通过 `OPENVAAS_BIND_HOST` 绑定受保护的内网接口，并在防火墙单独限制 MPS 和内部路由。Edge 容器仅接收存储配置和内部令牌。专用 Worker 无需管理员 SK、服务 SK 或回调密钥。

Edge 镜像内含 OpenResty，宿主机无需单独构建。节点标识 `node_id` 默认取容器主机名，用量与任务确认按节点记录，部署多个 Edge 副本时必须保证每个节点的 `node_id` 唯一（必要时在 `deploy/config/edge.yaml` 中显式设置）。

两套服务默认均禁用演示账号。隔离测试时，显式设置 `OPENVAAS_DEMO_ENABLED=true`、`OPENVAAS_DEMO_AK` 和非空 `OPENVAAS_DEMO_SK` 后重新创建服务。关闭开关保留现有账号和密钥，须另行停用。启动时配置的密钥仅对同一归属更新密文，停用状态会保留。删除引导密钥前须先移除对应引导配置，避免重启后重新创建。

部署模板中的 VOD 默认使用 Compose 内的 Redis 保存签名 Nonce 和账号限流状态。`OPENVOD_REDIS_ADDR` 可单独指定地址，未设置时沿用 `OPENVAAS_REDIS_ADDR`。Redis 必须可达。VOD 无需让 MPS 进入队列模式即可共享这些状态。使用部署模板前替换默认基础设施口令，核对演示账号状态并限制发布的端口。

### 3.2 两个开关

| 变量 | 默认 | 作用 |
|---|---|---|
| `OPENVAAS_DB_DRIVER` | `sqlite` | `mysql`：MPS、VOD 与身份库都用 `OPENVAAS_MYSQL_DSN` 指向的 MySQL 5.7（`migrations-mysql` 脚本） |
| `OPENVAAS_DISPATCH_MODE` | `db` | `queue`：分发器把作业 ID 放进 Redis 队列，worker 按 ID 认领；限流与 Nonce 同时改用 Redis |

### 3.3 分进程自建（生产）

在 Edge 主机上安装 OpenResty。若安装在自定义路径，可用 `edge.yaml` 的 `server.openresty` 指定可执行文件。`openvaas-edge` 自行启动和监管 OpenResty，无需另起 nginx 服务。独立部署 OpenMPS 无需 OpenResty。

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

多台机器分开部署时，将各服务的 `identity.database` 指向同一套 MySQL 身份库。部署模板使用同一个 schema，亦可配置独立身份库。服务只访问自己的业务表和共享身份表。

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

### 4.6 点播服务

| 字段 | 行为 |
|---|---|
| `server.public_endpoint` | 业务可达的 VOD 绝对地址，用于签发上传凭证。部署模板读取 `OPENVOD_PUBLIC_ENDPOINT`。 |
| `mps.endpoint`、`mps.callback_url` | VOD 至 MPS 的服务端点和 MPS 至 VOD 的回调地址，生产环境走内网。 |
| `security.redis.addr` | 未配置时进程内防重放和限流。设置后共享状态，Nonce 存储不可达时健康检查和签名请求返回 503。 |
| `rate_limit.enabled`、`user`、`service`、`actions` | VOD 每账号、每动作的限流。注意 MPS 对应配置名为 `ratelimit`。 |
| `audit.enabled`、`retention`、`flush_interval` | 默认启用审计，保留 30 天，异步写入。 |
| `upload.max_size`、`token_ttl` | 默认 5 GiB 和 6 小时。代理的大小限制与上传超时需匹配。 |
| `upload.allow_private_urls`、Edge `allow_private_origins` | 部署模板关闭对私网的拉取、回调和租户自定义源站访问。本机演示可放行。 |
| `quota.storage_bytes`、`quota.transcode_seconds` | 新账号的存储和月转码限额，0 表示不限。旧账号保留原值。 |
| `cdn.cname_suffix`、`playback_port` | 默认播放域名后缀及对外端口。对外 HTTPS 入口需同步核对域名 `https` 配置。 |

Edge（`edge.yaml`）的关键字段，以 `internal/edge` 的 `Config` 为准：

| 字段 | 默认 | 行为 |
|---|---|---|
| `engine` | `openresty` | `openresty`：Go 管理进程监督 nginx 数据面；`embedded`：上一代 Go 数据面，保留一个发布周期用于回退 |
| `node_id` | 主机名 | 上报 VOD 的节点标识，1–64 个字符的 `[A-Za-z0-9._-]`；任务确认与用量按节点记录，多节点必须唯一 |
| `allow_private_origins` | `false` | 允许租户自定义源站访问私网地址；共享部署保持关闭 |
| `server.listen` | `:8082` | 公共监听地址 |
| `server.tls_listen` / `tls_cert` / `tls_key` | 空 | 可选 TLS 监听，需同时配置证书与私钥 |
| `server.openresty` | 空 | OpenResty 可执行文件；空时按环境变量 `OPENVAAS_OPENRESTY`、`PATH`、常见安装位置、`./bin/openresty` 顺序查找 |
| `server.workers` / `server.connections` | 自动 / 65535 | nginx worker 进程数与每个 worker 的连接数 |
| `server.trusted_proxies` | 空 | 信任其 `X-Forwarded-For` 的代理 CIDR；日志中的客户端地址取转发链上最后一个不受信任的一跳，直连方不在名单内时忽略该头 |
| `server.resolver` | 空（`/etc/resolv.conf`） | 数据面解析源站域名使用的 DNS 服务器，多个用空格分隔 |
| `server.ca_file` | 空（常见系统位置） | 校验上游 TLS（S3 端点、自定义源站）使用的 CA 证书包 |
| `server.limits.requests_per_second` / `burst` / `connections_per_ip` | 0（关闭） | 每客户端 IP 的请求速率与突发（两者须同时设置）、并发连接上限 |
| `cache.dir` | `./data/edge/cache` | 磁盘缓存目录；同级的 `run` 目录存放运行时文件与状态 |
| `cache.max_bytes` / `max_object_bytes` | 2 GiB / 1 GiB | 缓存总量上限（LRU 淘汰）；超过上限的对象直接回源不缓存，`max_object_bytes` 为 0 时取默认值 1 GiB |
| `cache.default_ttl` | 86400 | 域名缓存规则未命中时的默认 TTL（秒） |
| `cache.keys_zone` / `cache.inactive` | `32m` / `168h` | 缓存索引的共享内存大小；条目多久未访问后淘汰 |
| `cache.serve_stale` | `true` | 源站故障时返回过期副本（`X-Cache: STALE`） |
| `cache.size_interval` | `60s` | 管理进程测量缓存目录并把字节数推送给数据面的间隔 |
| `cache.fill_timeout` | `30m` | 单次回源填充的时间预算；仅 `engine: embedded` 读取 |
| `storage.*` | — | 存储实例（`fs` / `s3`），与 VOD、MPS 使用同一套配置 |
| `control_plane.*` | 本地 VOD / `10s` / `60s` | 同步端点、内部令牌、域名与任务轮询、用量上报周期 |
| `log.access_log` | 空（stdout） | 访问日志文件；JSON 行，不含查询串 |

### 4.7 安全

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
- **Edge**：宿主机直接运行 Edge 时，首次启动新版前先安装 OpenResty（`make openresty` 或发行版包）。容器镜像已内置。`domains.json`、`state.json` 和 `usage.json` 会从旧缓存目录复制到新的运行目录，域名配置、任务游标与用量计数保留；旧缓存目录里的 `.obj` / `.meta` 缓存文件不再使用，可手动删除。回退时把 `engine` 改回 `embedded` 即可恢复上一代 Go 数据面。
- **数据库**升级前备份身份库、业务库、对象、配置和主密钥。部分版本会增加唯一约束或调整列类型。先在隔离副本上运行迁移，按[回退指南](VOD-DELIVERY.md#升级和回退)验证恢复流程。

## 6. 验收清单

```bash
curl -s http://<mps>:8090/healthz
curl -s http://<worker>:8091/healthz
curl -s http://<mps>:8090/metrics | grep -E 'openvaas_mps_(queue_length|workers_online|jobs\{)'
make test && make test-minio && make test-redis && make test-mysql
make sdk-smoke                                       # 四个 SDK 的"提交 → 查询 → 收回调"
```

### 容器验收

在已安装 Docker Compose v2、Go、FFmpeg、Python 3 的独立部署验证机执行。首先核对 Docker 上下文为本机。验收脚本在隔离项目中构建候选镜像，用随机凭证启动 MySQL、Redis、MinIO、MPS、两个 Worker、VOD 和 Edge。项目使用宿主机回环端口 3306、6379、9000、9001、8080、8090 与 8082，开始前检查这些端口是否空闲。

```sh
# 仅验证两份 Compose 文件，不需要运行容器
python3 scripts/verify-containers.py --check
# 实际构建并运行镜像
make test-containers
```

[容器验收脚本](../../scripts/verify-containers.py)等待服务健康，随后执行与宿主进程相同的[账号和点播验收](../../scripts/verify-accounts.py)。完成后仅清理本次临时项目的容器、网络和命名卷。请单独在保留持久卷的环境演练重启与升级。

## 7. 已知限制

- 已用 Docker Compose v2.39.4 解析两份配置。宿主进程通过 [`scripts/verify-topology.sh`](../../scripts/verify-topology.sh) 加载 `deploy/config/*.yaml`，在真实 MySQL、Redis 和 MinIO 上验证双账号隔离、密钥轮换、账号停用与恢复、上传、转码、回调和 Edge 播放。镜像、容器网络、持久卷与运行时健康检查仍需在部署机完成[容器验收](#容器验收)。
- 含 OpenResty 的 Edge 镜像未在本机构建，两份 Compose 配置的校验（`python3 scripts/verify-containers.py --check`）也未在本机运行（本机没有 Docker Compose v2）。新镜像的构建、配置校验与拓扑验证需在部署机完成[容器验收](#容器验收)。
- 已在原生 MySQL 5.7.20 和 8.0.30 上运行完整的 `make test-mysql`；多节点迁移 `0007` 只在 SQLite 上验证过，尚未在 MySQL 上运行。MySQL 5.7 依赖 DYNAMIC 行格式，5.6 不受支持。上线前请在目标版本、配置和存量数据副本上复核迁移。
- worker 重启或崩溃后，作业从零重跑（没有断点续转）。
