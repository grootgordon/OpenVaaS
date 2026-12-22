# OpenMPS 独立交付：进度与证据

> **历史记录** · 保留当时的方案、编号与结论。当前约定见[文档中心](../README.md)。

> 目标全文见 [GOAL-MPS.md](GOAL-MPS.md)。本文件记录该交付阶段的验收结果、里程碑与证据。

**状态：完成（2026-12-22）。M0–M3 全部做完，D1–D7 均有证据。D1 的证据是真实 MySQL 8.0.30 / Redis / MinIO 上的全套集成测试与宿主进程拓扑验证；按用户决定（机器配置低），本机不跑容器，compose 容器内的端到端记录列为遗留项 L-1。**

## 基线（开工时）

- 基线提交：`b017af1`（仓库改名为 OpenVaaS）
- `make build`、`make vet`、`make test ./... -count=1` 全绿（2026-12-22，macOS 12 / Go 1.27.4 / ffmpeg 5.1.2）
- 本机可用：ffmpeg、ffprobe、redis-server（brew services 已启动）、minio 二进制、mysql 5.7 客户端
- 本机没有 MySQL 服务器；容器运行时为 podman（machine 待启动验证）

## DoD 勾选（详见 GOAL-MPS.md 第 2 节）

- [x] D1 真实环境跑通 —— `make build && make test`、真实 MinIO（`make test-minio`）、真实 Redis（`make test-redis`）、真实 MySQL 8.0.30（`make test-mysql`）四轨各 18 包全绿；`scripts/verify-topology.sh` 用 `deploy/config/*.yaml` 与 compose 的同名环境变量，以宿主进程起 openmps + 2 个 worker + openvod + edge，对真实 MySQL / Redis / MinIO 走通上传 → 转码 → 回调 → 边缘播放（见 M3.4）。容器内没有跑：用户决定本机不跑容器（D-27），列为遗留项 L-1。MySQL 5.7 未实测（D-29）。
- [x] D2 故障恢复 —— `internal/mps`：强杀 worker（`TestWorkerKilledMidTranscode`）、存储报错（`TestDownloadAndUploadRetry`）、ffmpeg 挂死（`TestJobTimeout`）、队列丢失后对账（`TestQueueReconcileAfterQueueLoss`）、Redis 不可用降级与恢复（`TestQueueDegradedWhenRedisIsDown`、`TestQueueSwitchesBackWhenRedisReturns`）、重复入队（`TestQueueDuplicateIDsAreHarmless`）、取消与租约回收的通知（`TestCancelNotifications`）；Redis 相关用例在 `make test-redis` 下跑
- [x] D3 片源正确性 —— `internal/mps/media_test.go`：隔行、多音轨、HDR（PQ / HLG）、主播放列表 CODECS、可变帧率、非方形像素、带旋转、无音轨
- [x] D4 性能基线 —— `cmd/openvaas-bench`（`make bench`）与 [BENCHMARK.md](../ops/BENCHMARK.md)：产出分钟 / worker 小时、CPU 秒 / 产出分钟，注明硬件，软件与硬件编码分开
- [x] D5 SDK —— `make sdk-smoke`：Go / Python / TypeScript / Java 四个 SDK 各跑通"提交 → 查询 → 收回调（含验签）"
- [x] D6 交付物 —— [DEPLOY.md](../ops/DEPLOY.md)、[OPERATIONS.md](../ops/OPERATIONS.md)、[SDK.md](../api/SDK.md)；契约快照与生成物的守卫测试在 `make test` 里
- [x] D7 VOD 底座可用 —— `internal/vod` 与 `internal/e2e` 三轨全绿；`TestFrozenContract` 校验 6.3 冻结字段；身份库共用（M1.1）

## 里程碑

### M0 环境与摸底（完成，2026-12-22）

- [x] M0.1 compose 拓扑补 MySQL、Redis、MinIO（worker 可水平扩，`${OPENVAAS_*}` 注入）
- [x] M0.2 现有集成测试在真实 MinIO 上跑通
- [x] M0.3 S3 兼容性摸底清单（寻址方式、签名版本、分片上传、拷贝、列目录）
- [ ] M0.4 云厂商真桶验证：列为用户事项，不阻塞

### M1 公共基座

- [x] M1.1 身份库共用 + VOD 接线 + 引导幂等 + worker 去引导（G-01/G-36）
- [x] M1.2 MySQL 驱动选择与双迁移脚本 + 构建期 SQL 检查（G-37/G-45）**（已在真实 MySQL 8.0.30 上跑通，见 M3.4）**
- [x] M1.3 Redis 队列分发：分发器/回收器/对账/降级恢复/worker 心跳登记/能力类队列配置（G-43/G-46，7.3–7.6）
- [x] M1.4 桶按租户命名空间 + RegisterBucket 套件 + 隔离漏洞修复（G-30/G-31）
- [x] M1.5 限流（429 Throttling + Retry-After）与审计（DescribeOperationLogs）（G-04）
- [x] M1.6 MPS 动作类型化 + 生成器（OpenAPI、Markdown、TS 类型、四语言 SDK、契约快照）（G-05/G-19）
- [x] M1.7 AK 名称/范围/最后使用时间（G-02）
- [x] M1.8 作业超时 + 每路输出独立 State/Percent（G-32 部分）
- [x] M1.9 CLI `ovaas mps` 子命令（等待作业结束）（G-40）

### M2 引擎加固

- [x] M2.1 9.1 稳定性"必须"项
- [x] M2.2 9.2 画质"必须"项
- [x] M2.3 9.4 可观测"必须"项

### M3 交付验收（2026-12-22）

- [x] M3.1 D1–D7 逐条留证（见上面的 DoD；D1 的容器缺口是环境限制）
- [x] M3.4 真实 MySQL 与拓扑验证（见下面 M3.4；修掉 3 个只在真实环境才暴露的问题）
- [x] M3.2 D6 文档：[DEPLOY.md](../ops/DEPLOY.md)（部署形态、配置项、升级与排空、验收清单）、
      [OPERATIONS.md](../ops/OPERATIONS.md)（指标、Redis 失效、worker 假死、重跑语义、常见错误码）、[SDK.md](../api/SDK.md)
- [x] M3.3 D4 基线报告：[BENCHMARK.md](../ops/BENCHMARK.md) 与 `cmd/openvaas-bench`（`make bench`）
- 故障注入：`internal/mps/fault_test.go` 用真实的 `openmps-worker` 子进程，`SIGKILL` 强杀后由回收器与
  分发器接手，第二个 worker 跑完并发出回调（`TestWorkerKilledMidTranscode`，`make test-redis` 下跑）。
- 冻结字段：`internal/mps/frozen_test.go`（`Job.UserId` 是 JSON 数字、五个状态、`Outputs[]` 字段与数值类型、
  `MediaInfo` 全字符串、`EntityAlreadyExists.Bucket`）。
- 证据：`make vet` 干净；`make test` / `make test-minio` / `make test-redis` 三轨各 18 包全绿；
  `make sdk-smoke` 4/4。

## 证据记录

### M0（2026-12-22）

- **M0.1 compose 拓扑**：`deploy/docker-compose.yaml` 含 mysql:5.7（utf8mb4/utf8mb4_bin、healthcheck、
  127.0.0.1:3306）、redis:7（healthcheck、无持久化——队列丢失靠对账）、minio（quay.io/minio/minio，
  Docker Hub 已下架；healthcheck；控制台 9001）。S3 变量统一 `OPENVAAS_S3_*` 且默认指向内置 MinIO；
  `mps-worker` 无宿主端口无 container_name，可 `--scale mps-worker=N`。
  结构校验：python3 yaml 解析 + 断言（services/volumes/healthcheck/profiles）通过。
  **容器内端到端未验证**：本机 podman 5.7.1 在 macOS 12.7.6 上起不了虚拟机，用户决定本机不跑容器，见"遗留 L-1"。
- **M0.2 真实 MinIO 全套测试**：`make test-minio`（scripts/test-minio.sh 起全新 MinIO 127.0.0.1:9900 →
  `OPENVAAS_TEST_S3_ENDPOINT` 指向它 → `go test -p 1 -count=1 ./...`）**全部 ok**（17 个包，含 e2e/mps/vod）。
  单独验证一致性套件：`scripts/test-minio.sh ./pkg/storage/ -run TestStoreConformance -v`，
  输出含 `--- PASS: TestStoreConformance/reals3`。这修掉了 ARCHITECTURE.md 第 11 节"真实对象存储未实测"的 MinIO 部分。
- **M0.3 摸底清单**：`docs/ops/S3-COMPAT.md`。要点：minio-go v7 / SigV4；寻址 path_style 可配（路径式默认），
  区域与 HTTPS 按存储实例配置；未知大小上传走分片；拷贝用 CopyObject；列目录 1000 键分页客户端截断；
  预签名 V4。刻意不用的厂商特有能力与云厂商复核清单（8 项）都在文档里。
- **回归**：`make vet` 干净；`make test`（默认 fs 后端）13 个包全 ok。

### M1.1 身份库共用（2026-12-22）

- 表名中性化（`tenants`/`access_keys`），建表语句挪进 `pkg/identity/migrations/0001_identity_init.sql`
  （迁移名与主库 `0001_init.sql` 区分，共享 schema_migrations 不冲突——为此踩过一个坑，见提交记录）。
- `identity.database` 配置项（MPS 与 VOD 的 Config 均支持）；不配时用服务自己的库。
- 一体化进程 `openvaas serve` 把两个服务指向同一个 `identity.db`。
- `EnsureTenant`/`EnsureAccessKey` 幂等且并发安全（输了插入竞争就回读/回写）。
- `cmd/openmps-worker` 不再执行引导（`bootstrap.disabled`）。
- 测试：`pkg/identity` 新增 `TestSharedIdentityDatabase`（两服务共库互见 + 8 路并发引导收敛）；
  `internal/vod` 与 `internal/e2e` 的测试环境改为 MPS/VOD 共享身份库（D7 回归）。
- 证据：`make test` 与 `make test-minio` 全绿；一体化进程真实冒烟：`openvaas serve` 起后
  `scripts/demo.sh` 完整走通（上传→转码→边缘 HLS MISS/HIT→403→PlayAuth），身份解析正常。

### M1.2 MySQL 驱动与双迁移脚本（2026-12-22）

- 驱动：`github.com/go-sql-driver/mysql` v1.8.1；`database.driver: sqlite|mysql`，MySQL 用 `dsn`；
  连接池默认 16（SQLite 仍为 1）。MySQL 路径不使用 multiStatements。
- 迁移：mps / vod / identity 各有 `migrations-mysql/`，按 5.7 写法（TEXT 列不带默认值、短字段改 VARCHAR、
  大字段 MEDIUMTEXT、索引不用 `IF NOT EXISTS`、utf8mb4_bin）。`db.Migrate` 按方言执行：SQLite 每文件一个事务；
  MySQL 逐语句执行（DDL 会隐式提交），重跑时容忍"索引已存在"（1061），半截迁移可续跑。
- `schema_migrations` 按方言建表（MySQL 不能用 TEXT 做主键）。
- 租户 ID：MySQL 用 AUTO_INCREMENT（起始 1001）；两个方言都保证分配到的 ID ≥ 1001
  （保留 ID 2 的服务账号不会把自增计数器拉到下限以下）。
- 构建期检查 `internal/sqlcheck`（随 `make test` 运行，5 个测试）：
  1. 禁止外键 / 锁读 / 命名锁 / 触发器 / 存储过程 / 定时事件（迁移脚本全查，Go 源码查不含易误报单词的规则）；
  2. SQLite 与 MySQL 两套迁移的表、列顺序、主键、唯一键、索引一致；
  3. MySQL 脚本符合 5.7 约束（TEXT 无默认值、键不用 TEXT、InnoDB、保留字、AUTO_INCREMENT 列位置）；
  4. Go 源码里的 INSERT 覆盖 MySQL 侧所有 NOT NULL 且无默认值的列（SQLite 的默认值会掩盖漏列）。
  2 与 4 经变异验证：删掉 MySQL 侧一列、漏掉 INSERT 里的 `last_error` 都会失败。
- MySQL 测试轨道：`OPENVAAS_TEST_MYSQL_DSN` 门控（每个测试自建并清理 schema），`scripts/test-mysql.sh` / `make test-mysql`。
- compose：`OPENVAAS_DB_DRIVER=mysql` 一键切到 MySQL 容器（默认 SQLite）；mps / mps-worker / vod 共享 `identity-data` 卷。
- **首轮真实运行之前**（本机没有 mysqld：brew 的 formula API 不兼容、mysql CDN 全部 404、podman 的 vfkit 报
  `unsupported macOS version`）做了逐条静态复查，发现并修掉两个在真实 MySQL 上必崩的问题：
  `schema_migrations` 用 TEXT 主键、DSN 注入 `charset`（驱动会把未知参数当作 `SET charset=...` 发给服务器）。
  真实运行的结果见 M3.4。

### M1.3 Redis 队列分发（2026-12-22）

- `dispatch.mode: db|queue`（默认 `db`，一体化与单机零依赖）；`queue` 模式用 go-redis v9（standalone / cluster，
  只做单键操作：LPUSH / BRPOP / LLEN）。`pkg/redisx` 负责连接，DSN 不注入任何额外参数。
- 分发器（`internal/mps/dispatcher.go`，队列唯一写入者）：每 200ms 一轮，按在线正常 worker 的总并发 ×2（最低 16）
  补队列，只入队**从未入队**的作业；每 15s 对账一次，把"排队中、上次入队超过 30s、且 ID 已不在队列里"的作业
  重新入队（先记入队时间再推送，重复无害）。排空中 / 超 30s 无心跳的 worker 不计入上限；
  没有健康 worker 的能力类上限为 0，作业等着。重新排队的作业（重试、租约回收）清掉入队记录，按新作业处理。
- worker：阻塞弹出 ID → 按主键条件更新认领（`ClaimJobByID`，无锁读）；认领失败（已被领、已取消、管道暂停）丢弃 ID；
  队列不可达时降级为数据库轮询（2s），恢复后自动切回；每 10s 写心跳登记表 `mps_workers`。
- 能力类：标签 → 能力类的映射全部做成配置（`worker.capability.*`：标签环境变量、算作 GPU 的取值与前缀、类名模板）；
  管道新增 `CapabilityClass`（只加不改），作业提交时从管道固化到作业行。
- 角色：`roles: [api, dispatcher, reaper, notifier, workflow]`，后台循环只在一个进程跑；`openmps -roles`。
- 迁移 0002（两方言）：`mps_jobs.capability_class / enqueued_at`、`mps_pipelines.capability_class`、`mps_workers`、两个索引；
  `internal/sqlcheck` 已扩展到解析 ALTER TABLE 并比较目录内全部迁移文件（变异验证通过）。
- 测试：`internal/mps/dispatch_test.go` 14 个用例，对真实 Redis 跑（`make test-redis`，脚本起无持久化的临时实例）：
  端到端、重复 ID 无害、三种认领失败被丢弃、队列丢失后对账补回、Redis 不可用降级、恢复后切回且经队列认领、
  登记表驱动队列上限（无 worker / 过期 worker / 排空 worker）、能力类路由、配置校验、角色门控、管道参数校验。
  首次运行即 13/14 通过；失败的一条是测试自身缺在线 worker（分发器正确地未入队），补"幽灵 worker"后通过。
- 证据：`make test-redis ./internal/mps/ -race` 通过（无数据竞争）；默认轨道 `make test` 全绿。
- 范围外（按目标归 M2）：管道并发配额与租户公平（9.1）、退出先排空（7.6/9.1）、worker 暴露 HTTP 指标（9.4）、
  硬件编码器探测登记（9.3）、`ListWorkers` 接口（阶段 2）。
- **M1.4 回归时发现并修正的分发器缺陷**（M1.3 的代码）：等待中的作业原本每一轮都被重新入队，同一个 ID 很快
  堆到队列上限；改成一作业只入队一次、丢失的 ID 由对账按"不在队列里"补回。这同时消除了两条队列测试的偶发
  超时（它们等的 `len == 1` 只在两轮之间恰好轮询到才成立）。修正后队列测试连续 3 轮通过。

### M1.4 桶按租户命名空间与自有桶登记（2026-12-22）

- 登记表主键从"桶名"改为"租户 + 桶名"（迁移 0003；SQLite 重建表，MySQL 原地改主键），
  `Input.Bucket` 只在调用方租户内解析，跨租户一律 `InvalidBucket.NotFound`——**G-30 修复**：
  租户不能再抢注 `ovod-1005`，未来租户 1005 的命名空间里也不会出现别人登记的名字。
- 两类桶：平台桶（`CreateBucket`，仅服务账号 / root）与自有桶（`RegisterBucket` 套件：
  `UpdateBucketCredentials`、`ValidateBucket`、`DisableBucket`、`EnableBucket`）。
- 四条约束落地：端点白名单（`storage.endpoint_allowlist`，空则拒绝一切登记）、密钥用主密钥加密入库
  （未配主密钥拒绝登记，接口永不返回密钥）、登记时探测（桶存在 + 写 / 读 / 列目录 / 删，失败
  `InvalidBucket.NotAccessible`）、日志只记桶名与步骤。
- `ListBuckets` 返回类别、端点、状态、最近校验时间；平台桶的停用与注销仅限服务账号 / root。
- 文档：`docs/api/API-MPS.md` 桶一节重写；`docs/api/API-ACTIONS.md` 重新生成（117 个动作）。
- 测试：`bucket_test.go`（命名空间隔离含 G-30 场景、平台桶权限、自有桶全流程、无主密钥、无白名单）。
  自有桶用例在 gofakes3 与真实 MinIO 上都通过。过程中真实修掉两个问题：
  登记表没有持久化寻址方式（worker 按虚拟主机式访问 `own-media.127.0.0.1` 失败）→ 改为使用时从
  平台白名单解析；业务参数 `AccessKeyId` 与协议公共参数重名被绑定器过滤 → 改名为 `AccessKey` / `SecretKey`。
- 证据：`make test`（15 包）、MinIO 轨道 `internal/mps`、VOD 与 e2e 全绿（见提交记录）。
- 范围外：VOD 建桶用的存储与 MPS 登记的是否同一后端（G-41，VOD 接入阶段）。

### M1.5 限流与审计（2026-12-22）

- 限流（`pkg/ratelimit`）：令牌桶，按"租户 × 动作"；服务账号单独一档（不占租户额度），root 不限；
  超限 429 `Throttling` + `Retry-After`（客户端库会解析该响应头）。桶在 Redis（queue 模式，Lua 脚本单键
  原子更新，多副本共享）或进程内（db 模式）；限流器不可用时放行并告警。默认 50/100 与 200/400，可按动作覆盖。
- Nonce：queue 模式下放 Redis（SET NX），多副本共享防重放窗口；Redis 不可达退回进程内。
- 审计（`pkg/audit`）：网关钩子记录每次带 Action 的调用（时间、租户、AK、角色、动作、来源 IP、RequestId、
  状态码、错误码、耗时、参数摘要），后台批量写 `mps_operation_logs`（迁移 0004），缓冲满丢弃并计数；
  参数摘要去掉协议公共参数、凭证整项打码；`DescribeOperationLogs` 租户看自己、root 看全部；保留期默认 30 天。
- 测试：`pkg/ratelimit`（内存桶、Redis 桶、Gate 各档位与 fail open）、`pkg/audit`（摘要打码、查询与保留、
  异步批量与排空）、`internal/mps`（429 与 Retry-After、服务账号档位、关闭限流、操作日志内容与隔离、
  两副本共享 Nonce 与限流额度）。Redis 相关用例在 `make test-redis` 下跑。
- 证据：`make vet` 干净；`make test`、`make test-minio`、`make test-redis` 三轨全绿（见提交记录）。
- 范围外：VOD 侧的操作日志（VOD 接入阶段）、限流配额的管理接口、审计日志导出。
### M1.6 类型化契约与生成器（2026-12-22，分三次提交）

- **M1.6a 类型化**：`internal/mps/contract.go` 给出 48 个动作的命名请求 / 响应类型（带文档注释），
  处理器绑定并返回它们；`pkg/contract` 从注册表反射出参数与返回结构，注释取自 Go 源码；
  `docs/contract/mps.json` 快照 + 守卫测试（结构变化即失败并列出增删改的字段，变异验证过）。
- **M1.6b 生成器**：OpenAPI 3.0、Markdown 接口参考、TypeScript 类型声明入库（`make gen` 一键重新生成）。
- **M1.6c 四语言 SDK**：Go / Java / Python / TypeScript，各含手写核心（凭证、V1 签名、重试、
  统一错误、等待作业、回调验签）与生成的接口层；`scripts/sdk-smoke.sh`（`make sdk-smoke`）起一体化
  进程，四个 SDK 各跑一遍"提交 → 查询 → 收回调（含验签）"。守卫测试对比仓库里的生成物与生成器输出。
- 范围：MPS 自身的 48 个动作与审计的 `DescribeOperationLogs`；身份管理动作（`pkg/identity` 的 9 个）
  尚未类型化，VOD 的 60 个动作按设计排在阶段 4。
- 证据：`make sdk-smoke` → 4/4 通过；`make vet` 干净；`make test` / `make test-minio` / `make test-redis`
  三轨全绿（见提交记录）。
- **D5 证据**：`scripts/sdk-smoke.sh` 输出 `==> 4/4 SDK smoke tests passed`。

### M1.7 AK 名称、范围与最后使用时间（2026-12-22）

- `CreateAccessKey` 增加 `Name`、`Scope`（`full` / `readonly`），`ListAccessKeys` 返回名称、范围与
  `LastUsedTime`；迁移 `0002_identity_access_key_attributes`（两方言）。
- `readonly` 密钥只能调查询类动作（按动作名前缀判定），其余返回 `Forbidden`；root 不受限。
- 最后使用时间在鉴权时写入，每把密钥每进程每分钟一次。
- 测试：`pkg/identity` 的 `TestAccessKeyAttributes`、`internal/mps` 的 `TestAccessKeyScopes`。
- 证据：identity、mps、vod、e2e、openapi、sqlcheck 测试全绿（见提交记录）。

### M1.8 作业超时与每路输出的状态 / 进度（2026-12-22）

- 超时：`worker.job_timeout`（默认 6 小时）；超时的作业被终止，状态 `Fail`、错误码 `JobTimeout`、不重试、
  并发位释放、回调发出。提交级超时参数按设计排在阶段 2。
- 每路输出：`Output` 新增 `Percent`，每路有自己的 `State`；完成一路即落部分结果，作业后面失败或被取消时
  已完成的输出仍可查询；重试从请求里的输出重新开始。契约与四语言 SDK 已重新生成。
- 测试：`TestJobTimeout`（挂死的 ffmpeg、并发位释放、回调；变异验证：去掉超时判定即失败）、
  `TestPerOutputState`（3 路输出第 3 路失败，前 2 路 Success/Percent 100/产物在桶里）。
- 证据：internal/mps、internal/vod、internal/e2e 测试全绿（见提交记录）。

### M1.9 CLI 的 mps 子命令（2026-12-22）

- `ovaas mps <Action> [--Param value ...]`：默认用 MPS 的地址（`OPENVAAS_MPS_ENDPOINT`，否则
  `127.0.0.1:8090`）和版本 `2014-06-18`；显式给的 `--endpoint` / `--version` 仍然优先。
- `ovaas mps wait <jobId> [--poll 2s] [--max 30m]`：轮询 `QueryJob` 到终态后输出作业。
- 证据：对一体化进程实跑 `ListBuckets`、`SubmitMediaInfoJob`、`wait`（Success，时长 2.000 秒）。

### M1 收尾

M1 的九项全部完成。里程碑回归：`make vet` 干净；`make test`、`make test-minio`、`make test-redis`
三轨全绿；`make sdk-smoke` 4/4（见 M1 收尾提交）。

### M2.1 稳定性（9.1"必须"项，2026-12-22）

- 作业超时、每路输出独立落库：M1.8 已做。
- 取消的作业也发通知（排队中取消、回收器取消）；通知并发投递（8 路）；
  `ListNotifications`、`ResendNotification`。
- 重试分类修正：分析作业保留 ffmpeg 退出码与 stderr 尾部，坏片源第一次就判 `InvalidInput`。
- 下载 / 上传各重试 3 次；下载前检查磁盘空间（不足时 `InsufficientStorage`）；
  每个 worker 独立工作目录，启动时清理自己的残留。
- 升级和重启不打断在跑的作业：ctx 取消 = 排空，`Abort()` = 立即中止；`openmps-worker`
  第一次信号排空、第二次中止；登记表置 Draining / Drained。
- 并发的重复幂等键：输掉竞争的一方回读原作业。
- 管道并发配额（`MaxConcurrency`）与租户公平（租户负载优先），由分发器实现。
- 测试：取消通知、幂等竞争、通知并发（变异验证）、通知查询与重发、排空、中止、
  传输重试（变异验证）、磁盘检查、残留目录清理、坏片源不重试、管道配额、租户公平（变异验证）。
- 证据：`make vet` 干净；`make test` / `make test-minio` / `make test-redis` 三轨全绿（见提交记录）。

### M2.2 画质（9.2"必须"项，2026-12-22）

- 去隔行（`Video.Deinterlace` auto/on/off，yadif）；多音轨（`Audio.Tracks` all/first，默认全部）；
  HDR（SDR 模板色调映射到 BT.709，`Video.HDR` 为 HDR10 / HLG 时保留标记并输出 10 bit，SDR 源拒绝）；
  主播放列表每变体写 `CODECS`；可变帧率源在未指定帧率时保持时长与帧数（`-fps_mode vfr`）。
- **D3 回归集**：`internal/mps/media_test.go` 8 个用例（隔行、多音轨、HDR PQ/HLG、主播放列表 CODECS、
  可变帧率、非方形像素、带旋转、无音轨），片源由 ffmpeg 合成，经真实作业后用 ffprobe 断言；
  去隔行用梳齿度量并做了变异验证。契约与四语言 SDK 已重新生成。
- 证据：`pkg/ffmpeg` 与 `internal/mps` 测试全绿；三轨回归见提交记录。

### M2.3 可观测（9.4"必须"项，2026-12-22）

- 独立 worker 进程提供 `/metrics` 与 `/healthz`（`worker.listen`，默认 `:8091`）；直方图桶覆盖到
  8 小时；下载 / 探测 / 转码 / 上传 / 分析分阶段耗时；ffmpeg 日志尾部按作业保留
  （`QueryJob` / `QueryJobList` 带 `IncludeFfmpegLog`）；队列长度、分发延迟、认领失败、对账补入、
  租约过期、按状态的作业数、在线 worker 与槽位利用率都有指标；新增 `ListWorkers`。
- 测试：`TestWorkerHTTPMetrics`、`TestJobPhaseMetrics`、`TestFFmpegLogTail`、`TestListWorkers`，
  以及 Redis 轨道里对分发器指标的断言。
- 证据：`make vet` 干净；三轨回归与 SDK 冒烟见提交记录。指标清单见 D-25。

### M3.4 真实 MySQL 与拓扑验证（2026-12-22）

- **MySQL 轨道**：`MYSQLD_BIN=/tmp/mysql80/bin/mysqld MYSQLD_BASEDIR=/tmp/mysql80 make test-mysql`
  （脚本自起一个 8.0.30 临时实例；conda-forge 的 `mysql-server=8.0.30` 装在临时目录，因为本机装不到 5.7，见 D-29）
  **18 个包全绿**，含 e2e / vod / mps / identity。`OPENVAAS_TEST_MYSQL_DSN` 指向已有服务器时不需要起实例。
- **拓扑验证**：`scripts/verify-topology.sh` 用 `deploy/config/*.yaml` 和 compose 的同名环境变量（含默认值），
  以宿主进程起 openmps（API + 后台循环）、2 个 openmps-worker、openvod、openvaas-edge，对真实 MySQL / Redis / MinIO
  走通 `ovaas upload → wait → play`：转码任务成功、视频 Normal、边缘返回主播放列表（首次回源、二次命中缓存）、
  控制面与两个 worker 的指标都在。输出 `OK: topology verified on real MySQL, Redis and MinIO`。
  它**不覆盖**镜像、healthcheck 与 compose 本身；按用户决定（2026-12-22，机器配置低）本机不跑容器，这部分列为遗留项 L-1。
- 真实环境暴露并修掉的问题（每个都配了回归测试）：
  1. **MySQL 的 `RowsAffected` 是改动行数**：幂等 UPDATE 写入相同的值返回 0，代码把它当作"没有这一行"，
     接着 INSERT 就撞唯一键（e2e / vod 引导时 `access_keys.uq_access_keys_ak` 重复）。
     修法：DSN 固定带 `clientFoundRows`（D-28）。
  2. **VOD 的迁移与 MPS 同名**（都是 `0001_init.sql`）：共享 `schema_migrations` 时 VOD 的迁移被跳过，
     VOD 一启动就 `Table 'vod_tenant_settings' doesn't exist`。修法：改名 `0001_vod_init.sql`，
     并加构建期检查"同一方言下三个服务的迁移文件名互不相同"（D-30）。
  3. **API 与 worker 同时启动、各自跑迁移**：后写入版本行的一方撞主键，进程起不来。
     修法：SQLite 在写锁内复查版本，MySQL 把版本行的重复键当作"已应用"（D-30）。
     `TestConcurrentMigrations`（6 个副本同时迁移）SQLite 连跑 50 次、MySQL 连跑 20 次通过。
- 另有一处是测试自身的问题：`TestWorkerHTTPMetrics` 在首个心跳之前读指标，改成轮询 10 秒。
- 脚本自身的三处：拓扑脚本第一版没带 compose 的默认 AK 变量（签名不匹配）；同机两个 worker 抢同一个监听端口；
  两个脚本收尾时"发信号后立刻删数据目录"——mysqld 在关闭途中发现重做日志没了，会卡在 InnoDB 的关闭检查点上
  永远不退出（`sample` 确认）。改为先等服务退出（超时再强杀）再删目录，并在启动前检查端口是否已被占用
  （否则残留的服务器会顶替临时实例、测试悄悄跑在旧库上）；两个实例并排时关掉 X 协议端口（33060）。
- 回归：`make vet` 干净；`make test` / `make test-minio` / `make test-redis` / `make test-mysql` 四轨各 18 包全绿；
  `make sdk-smoke` 4/4。
- 收尾：清掉 Go 构建缓存之后，在最终代码树上重跑 `make build`、`make vet`、`make test`，18 包全绿。

### 遗留

- **L-1**：compose 容器端到端验证。用户决定本机不跑容器（机器配置低）：本机 podman 5.7.1 在 macOS 12.7.6 上
  起不了虚拟机（只支持 applehv，5.x 没有 qemu 类型），磁盘也只剩 4.7 GiB。`deploy/docker-compose.yaml` 与
  `deploy/Dockerfile` 只有结构校验。有合适的机器时一条命令补上：
  `docker compose -f deploy/docker-compose.yaml up --build`。
- **L-2**：MySQL 5.7 未实测。在真实 MySQL 上跑 `make test-mysql` 已在 8.0.30 上通过（18 包全绿，M3.4）；
  严格模式下的 INSERT、REPEATABLE READ 下的并发行为、utf8mb4_bin 的 PAD SPACE 比较差异在 8.0 上没有出问题
  （D-29）。
