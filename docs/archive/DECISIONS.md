# 设计决策记录（DECISIONS）

> **历史记录** · 保留当时的方案、编号与结论。当前约定见[文档中心](../README.md)。

> 目标与规则见 [GOAL-MPS.md](GOAL-MPS.md) 第 5 节：待定项按 DESIGN-PLATFORM.md 的"建议"列实施并做成配置，
> 每个假设记一条；真正需要用户的汇总到文末"待用户确认"。
> 条目编号 D-xx，按时间追加，不改写历史条目。

## D-01 compose 的 MySQL/Redis 先就位、后接线（M0）

DESIGN-PLATFORM.md 7.8/14 把 Redis 集群细节列为待定，但单机 Redis 无待定项。M0 的 compose
把 mysql:5.7 与 redis:7 作为基础设施服务加进来（healthcheck、数据卷、密码经环境变量注入），
应用侧消费它们的代码（数据库驱动、Redis 队列分发）随 M1 落地。选 5.7 是因为待定项 3 的建议
（迁移脚本按 5.7 兼容写法），排序规则 utf8mb4_bin 保持与 SQLite 的区分大小写语义一致。

## D-02 S3 环境变量统一为 `OPENVAAS_S3_*`（M0）

compose 与 deploy/config 原来用 `S3_ENDPOINT` 等名字，与 `OPENVAAS_` 前缀约定不一致。统一改名
（`OPENVAAS_S3_ENDPOINT` 等），不做旧名兼容——仓库内无外部消费者。

## D-03 真实 MinIO 测试模式用 `-p 1` 顺序跑包（M0）

多个测试包共用固定桶名（mps-1001、ovod-1001），文件系统模式下各包有独立临时根目录，
真实共享服务器则没有。`scripts/test-minio.sh` 用 `go test -p 1` 顺序执行包，恢复与 fs 模式
相同的隔离级别；每次运行用全新 MinIO 数据目录，避免跨运行的精确计数断言被污染。

## D-04 compose 默认内置 MinIO 作为对象存储（M0）

正式形态不再要求自备 S3 端点：默认指向 compose 内的 MinIO（quay.io 镜像，Docker Hub 已下架），
需要外部存储时改 `OPENVAAS_S3_*` 即可。与"业务方自带桶登记"不冲突——那是业务方登记自己的桶，
平台演示/一体化数据用平台自己的 MinIO。

## D-05 MySQL 驱动与迁移执行方式（M1.2）

驱动用 `go-sql-driver/mysql`（纯 Go，与现有纯 Go SQLite 驱动一致，容器构建不需要 CGO）。
迁移在 MySQL 上逐语句执行而不是包事务：MySQL 的 DDL 会隐式提交，包事务只是假象，
半截失败后重跑会撞上"索引已存在"。逐语句执行 + 容忍 1061 让每个迁移文件可重入。
不使用 multiStatements：一次 Exec 只带一条语句，任何语句都不可能被拼接。

## D-06 租户 ID 一律不低于 1001（M1.2）

DESIGN-PLATFORM.md 8.3 要求租户 ID 用自增、起始值 1001。现有 SQLite 写法 `MAX(id)+1` 在
只引导了服务账号（ID 2）时会给新租户发 3；MySQL 的 AUTO_INCREMENT 也会被显式插入的 2 拉低。
两个方言统一为"分配到的 ID 不低于 1001"：低于下限时取 1001（撞车则重试），否则走自增 / MAX+1。

## D-07 MySQL 轨道本机无法验证：用静态检查 + 环境门控顶上（M1.2）

本机没有 mysqld（brew 不兼容、官方 CDN 404、podman 在 macOS 12.7.6 上无法启动），
所以 MySQL 路径没有真实服务器证据。做法：测试用 `OPENVAAS_TEST_MYSQL_DSN` 门控并配脚本，
另在 `internal/sqlcheck` 里加三项静态检查（方言结构一致、5.7 约束、INSERT 覆盖无默认值列），
每项都做了变异验证。compose 默认仍走已验证的 SQLite，`OPENVAAS_DB_DRIVER=mysql` 一键切换——
不让未验证的路径成为默认路径。

## D-08 MySQL 兼容范围与已知语义差异（M1.2）

- 目标版本 5.7（按 DESIGN-PLATFORM.md 待定项 3 的建议）。**不支持 5.6**：utf8mb4 下 VARCHAR(255)
  主键占 1020 字节，依赖 5.7 默认的 DYNAMIC 行格式（3072 字节索引上限），5.6 的 COMPACT 只有 767。
- 表与键统一 `utf8mb4_bin`，保持与 SQLite 一致的区分大小写。差异：MySQL 的 `_bin` 排序规则比较时
  忽略尾部空格（`'a' = 'a '`），SQLite 不忽略。租户名、桶名在入库前已 trim，不受影响；
  其它自由文本键（如域名）若出现仅差尾部空格的重复，MySQL 会判为重复。
- 不改服务器默认的事务隔离级别（REPEATABLE READ）。按主键的条件更新在两种隔离下语义相同。

## D-09 Redis 客户端与队列键（M1.3）

客户端用 `github.com/redis/go-redis/v9`：同一套代码覆盖单机与集群（`redisx.Open` 按 `mode` 选
`NewClient` / `NewClusterClient`），依赖只有一个模块。队列键是 `openvaas:mps:queue:<能力类>`，
操作只有 LPUSH / BRPOP / LLEN（单键，集群下一个队列落在一个分片）。入队用 LPUSH、出队用 BRPOP，
保证先入队的 ID 先被取。DSN 不注入任何参数：驱动会把未知参数当 `SET <名>=<值>` 发给服务器。

## D-10 能力类映射全部做成配置（M1.3）

7.8 的待定项（容器标签的键名与取值）不阻塞：`worker.capability` 配"读哪个环境变量、哪些取值/前缀算 GPU、
类名怎么拼"，默认 `OPENVAAS_WORKER_CAPABILITY` + `gpu-` 前缀 + `gpu-{spec}` 模板。平台约定下来后只改配置。
管道上的 `CapabilityClass` 在提交时固化到作业行（`mps_jobs.capability_class`），分发器按它分队列，
worker 认领也按它过滤，数据库轮询模式同样生效——db 模式下非默认类的作业会一直等对应的 worker。

## D-11 分发器排序先实现两级（M1.3）

7.4 的排序是"优先级 → 租户在跑与排队数（公平）→ 提交时间"。目标把管道并发配额与租户公平归到 M2.1，
所以 M1.3 只实现前两级（优先级、提交时间），选择 SQL 留好了加配额/公平的位置。队列上限已按 7.6 实现
（正常 worker 总并发 ×2，最低 16，无健康 worker 为 0）。7.4 的"有新作业提交时立即触发"实现为 200ms 一轮：
API 可以多副本而分发器只在另一个进程，跨进程触发需要额外组件（目标明确不做消息队列），200ms 已是亚秒级。

## D-12 后台循环按角色单实例（M1.3）

`roles` 配置（`openmps -roles`）决定进程跑哪些循环：API 可多副本，分发器、回收器、通知、工作流推进只在一个进程。
不做主备选举、不用数据库锁（硬约束 1）。没有 api 角色的进程仍提供 `/healthz` 与 `/metrics`，不提供 OpenAPI。

## D-13 桶登记表按"租户 + 桶名"，平台桶的存储侧唯一性仍由平台保证（M1.4）

5.2 要求唯一键从"桶名"改成"租户 + 桶名"。这消除了抢注（普通租户不能再登记平台桶，
跨租户引用一律 NotFound），但平台桶最终落在平台自己的存储里：两个租户若被平台登记了同名平台桶，
在同一个存储实例里就是同一个桶。约定不变——平台桶沿用 `mps-<租户ID>` / `ovod-<租户ID>` 这类全局唯一的名字，
由平台管理员和服务账号负责。自有桶各自有端点和凭证，天然隔离。

## D-14 自有桶的寻址方式由平台按端点决定（M1.4）

5.3 的摸底项之一是"寻址方式、是否 HTTPS 能不能按端点区分配置"。实现为：白名单的每一项带
`path_style` / `use_ssl`，租户登记时只传端点、区域和密钥；使用时（包括 worker 跑作业时）都从
白名单解析寻址方式，不在登记表里存一份。好处是端点被移出白名单后引用它的桶立即不可用，
平台改寻址方式也不需要改数据。代价是策略变更对已有桶立即生效——这正是想要的行为。

登记与更新凭证的参数名用 `AccessKey` / `SecretKey`：`AccessKeyId` 是协议自身的公共参数，
绑定器会在业务参数之前把它过滤掉，业务参数不能重名。

## D-15 平台桶的停用与注销只给服务账号和 root（M1.4）

停用（`DisableBucket`）和注销（`DeleteBucket`）对自有桶由租户自己调用；平台桶是平台登记的，
租户停用或注销它会让依赖它的集成（例如 VOD 用服务账号登记的 `ovod-<租户ID>`）失效，所以只允许
服务账号与 root 操作，普通租户得到 `Forbidden`。

## D-16 限流：令牌桶、fail open、服务账号单独一档（M1.5）

4.2 的限流按"租户 × 动作"做令牌桶，超限返回 429 `Throttling` 和 `Retry-After`。
- 桶在 Redis 里（queue 模式，Lua 脚本单键原子更新，多个 API 副本共享一份额度）或在进程内（db 模式）。
  同一个算法两份实现，测试用同一组场景跑两边。
- 服务账号（VOD 调 MPS）按"服务账号 × 动作"单独一档，不占租户额度；root 不限流。
- 限流器本身不可用（Redis 挂了）时**放行**并告警：可用性优先，限流退化为单副本进程内额度。
- 默认开启：租户 50 QPS / 突发 100，服务账号 200 / 400，可在配置里按动作覆盖或整体关闭。

## D-17 Nonce 随 queue 模式放进 Redis，Redis 不可达时退回进程内（M1.5）

多副本下签名防重放的 Nonce 必须共享（4.2："多实例的限流和 Nonce 直接用它"）。queue 模式用 Redis 的
SET NX；Redis 不可达时退回进程内 Nonce——接口不中断，但防重放退化为单副本，和队列的降级取舍一致。

## D-18 审计：网关钩子 + 异步批量写，参数只留摘要（M1.5）

- 每次带 Action 的调用（成功或失败）记一条：时间、租户、AK、角色、动作、来源 IP、RequestId、状态码、
  错误码、耗时、参数摘要。写操作在后台批量落 `mps_operation_logs`，缓冲满时丢弃并计数，不阻塞请求。
- 参数摘要：去掉协议公共参数（签名、Nonce、时间戳等）；名字或内容像凭证的参数整项打码
  （`SecretKey`、含 `"Key"` 的 JSON 等）；长值截断。
- `DescribeOperationLogs`：租户看自己的，root 看全部（可带 `TenantId` 收窄）。动作过滤参数叫
  `ActionName`——`Action` 是协议公共参数，不能当业务参数用（同 D-14 的 `AccessKeyId`）。
- 保留期默认 30 天，由回收器小时级清理。

## D-19 密钥范围按动作名前缀判定，最后使用时间限频写入（M1.7）

- 4.1 定义 `readonly` 只能调查询类动作（`Query*`、`List*`、`Search*`、`Get*`）。实现为按动作名
  前缀推导（含 `Describe*`），不逐个动作声明：前缀规则和文档的定义一致，新增动作自动归类，
  身份管理与 VOD 的动作也一并覆盖。
- `last_used_at` 每把密钥每进程每分钟最多写一次，否则每次鉴权读都会变成一次写；多副本下以最后
  写入为准，误差一分钟。
- `CreateUser` 附带的首把密钥名为 `default`、范围 `full`。

## D-20 作业超时是终态；每路输出的结果随完成落库（M1.8）

- 超时按 worker 级配置 `worker.job_timeout`（默认 6 小时）实现，超时的作业被终止，状态 `Fail`、
  错误码 `JobTimeout`、不重试、并发位释放、回调发出。提交级的超时参数（管道和模板可设默认值）
  按设计排在阶段 2。
- 每路输出有自己的 `State` 和 `Percent`（`Output` 新增 `Percent`，只加不改）。每完成一路就把结果
  写进作业的 `result`（部分结果），所以后面失败时已完成的输出仍可查询；作业被取消或超时也一样。
  重试从"请求里的输出"重新开始，不带上一次尝试的结果。
- 作业失败或取消时：正在跑的输出落到作业的终态，没开始的输出保持 `Submitted`（它们确实没跑过）。

## D-21 分发顺序：租户负载优先于优先级（M2.1）

7.4 写的是"先按优先级；同一优先级内，按该租户正在运行和排队的作业数从少到多"。
但队列只放少量 ID（在线并发 ×2），高优先级租户的积压会一直把队列占满，
低优先级租户的作业永远进不来——与 9.1 的验收"租户 A 提交 100 个高优先级作业，
租户 B 的作业不会被饿死"冲突。所以实现为：**在飞作业最少的租户优先，租户内按优先级、
再按提交时间**。单租户时等价于原规则。测试用变异验证过（改回优先级优先，B 在 5 秒内进不了队列）。

## D-22 管道并发配额按"在飞"计：运行中 + 队列里现有的 ID（M2.1）

配额的分子不按入队时间窗口估算（ID 可能在队列里等很久，也可能是丢了），
而是直接读队列内容，查出这些作业的管道，再加上运行中的作业数。这样配额是精确的，
也不受对账阈值影响。`MaxConcurrency` 为 0 表示不限。

## D-23 稳定性：排空、中止、重试与通知（M2.1）

- **排空与中止**：worker 的 ctx 被取消 = 排空（不再领新作业、在跑的跑完、登记表置 Draining，
  空闲后置 Drained）；`Abort()` 立即中止在跑的作业（改回排队）。`openmps-worker` 第一次信号
  排空、第二次信号中止。作业的心跳和进度写入用作业自己的 ctx，不受排空影响。
- **重试分类**：分析作业保留 ffmpeg 的退出码和 stderr 尾部，坏片源第一次就判 `InvalidInput`、
  不重试（原来退出码被写成 -1，坏片源白跑 3 次）。下载和上传各重试 3 次，确定性错误
  （对象不存在、空间不足、取消）不重试。
- **磁盘空间**：下载前检查可用空间（留 64MB 余量），不足时作业以 `InsufficientStorage` 失败。
- **工作目录**：每个 worker 在工作目录下有自己的子目录，启动时清掉自己上次崩溃留下的残留，
  不会误删其他 worker 的在跑作业。
- **通知**：取消的作业（排队中取消、回收器取消）也发终态回调；投递并发 8 路，慢回调不阻塞其他；
  新增 `ListNotifications` 与 `ResendNotification`。
- **幂等键**：并发的相同 `ClientRequestId` 输掉插入竞争的一方回读胜出者的作业，不再返回 500。

## D-24 画质：去隔行、多音轨、HDR、可变帧率与 CODECS（M2.2）

- **去隔行**：`Video.Deinterlace` 为 `auto`（默认，源是隔行才处理）/ `on` / `off`，滤镜用 yadif，
  放在滤镜链最前面。`Video.Codec=Copy` 时不做任何滤镜。
- **多音轨**：`Audio.Tracks` 为 `all`（默认）/ `first`。默认从"只留第一条"改为"保留全部音轨"，
  模板可以指定只留第一条。
- **HDR**：`Video.HDR` 为空（SDR 输出：HDR 源经 zscale + tonemap 色调映射到 BT.709）、
  `HDR10` 或 `HLG`（保留源的 HDR 与标记，10 bit）。SDR 源不能转 HDR（直接拒绝，不做假标记）；
  HDR 输出要求编码器支持 10 bit（libx265 总是支持，libx264 取决于构建）。
- **可变帧率**：模板没指定 `Fps` 且源的平均帧率与标称帧率不同（可变帧率）时加 `-fps_mode vfr`，
  时长和帧数不变；指定了 `Fps` 就是恒定帧率。
- **CODECS**：主播放列表的每个变体写 RFC 6381 的 `CODECS`（H.264 / H.265 / AAC / AC-3 …）。
- **D3 回归集**：`internal/mps/media_test.go` 用 ffmpeg 合成隔行、可变帧率、HDR（PQ / HLG）、
  多音轨、非方形像素、带旋转、无音轨七类片源，经真实作业转码后用 ffprobe 断言。
  去隔行的断言是梳齿度量（相邻行差 ÷ 隔行差：源 > 1.1，输出 < 0.9）——只看 `field_order`
  会被"重新编码后标记丢了但梳齿还在"骗过（变异验证过）。

## D-25 可观测：worker 自带 HTTP、分阶段耗时、ffmpeg 日志与队列指标（M2.3）

- **worker 的 HTTP**：独立 worker 进程在 `worker.listen`（默认 `:8091`）上提供 `/metrics` 和
  `/healthz`，不提供 OpenAPI；控制面内嵌的 worker 的指标走控制面自己的 `/metrics`。
  排空期间 HTTP 仍在，收到 `StopBackground` 才关。
- **耗时统计**：作业总耗时、阶段耗时（download / probe / transcode / upload / analyze）和分发延迟
  的直方图桶最高到 8 小时，不再全部落在 60 秒的溢出桶里。
- **ffmpeg 日志**：每个输出的日志保留尾部 16KB，整个作业最多 64KB，存进作业行；工作目录在收集
  之后才删。`QueryJob` / `QueryJobList` 带 `IncludeFfmpegLog=true` 才返回 `FfmpegLog`。
- **队列与存活指标**：`openvaas_mps_queue_length`、`workers_online`、`slot_utilization`（弹性伸缩看
  的槽位利用率）、`dispatch_enqueued_total`、`dispatch_reconciled_total`、`dispatch_errors_total`、
  `dispatch_latency_seconds`、`claim_failures_total`、`lease_expired_total`、`jobs{state}`、
  `worker_running`、`worker_concurrency`、`worker_status`、`worker_degraded`，以及作业与阶段的
  计数和耗时。`ListWorkers` 查在线 worker 及其负载。
- 保留期与容量：日志按作业存一份（最近一次尝试），不按尝试累积。

## D-26 性能基线用合成片源起步，硬件编码器按名字直传（D4）

- 基准工具 `cmd/openvaas-bench` 在进程内起一个 OpenMPS，串行跑"片源 × 清晰度 × 预设 × 编码器"，
  报告产出分钟 / worker 小时和 CPU 秒 / 产出分钟（CPU 取进程与子进程的 rusage）。
- 片源默认是合成的测试图案，压缩代价远低于真实素材，报告里的数字是上限；`-files` 可以换成
  业务方的真实文件重跑，容量规划以那一次为准。
- 硬件编码器通过 `Video.Codec` 直接写编码器名（如 `h264_videotoolbox`）传给 ffmpeg，参数构建器对
  未知编码器透传码率、像素格式和 GOP。软件与硬件的数字分开列；硬件的 CPU 时间只含 CPU 侧。

## D-27 D1 用真实 MySQL / Redis / MinIO 上的宿主进程验证收口，本机不跑容器（M3，用户决定）

- 本机没有可用的容器运行时：podman 5.7.1 在 macOS 12.7.6 上只支持 applehv，vfkit 起不来，5.x 没有 qemu
  类型；磁盘也只剩 4.7 GiB。2026-12-22 用户决定：本机不跑容器（机器配置低），D1 以真实 MySQL / Redis /
  MinIO 上的证据收口。
- D1 的证据：四个测试轨道（默认、MinIO、Redis、MySQL 8.0.30）各 18 包全绿，加 `scripts/verify-topology.sh`——
  用同一份 `deploy/config/*.yaml` 和 compose 的同名环境变量（含默认值），以宿主进程把整套拓扑跑在真实
  MySQL / Redis / MinIO 上（上传 → 转码 → 回调 → 边缘播放，结果见进度文件 M3.4）。它不覆盖镜像、
  healthcheck 与 compose 本身。
- compose 容器内的端到端记录列为遗留项 L-1：`deploy/docker-compose.yaml` 与 `deploy/Dockerfile` 只有结构校验。
  有合适的机器时一条命令补上：`docker compose -f deploy/docker-compose.yaml up --build`。

MySQL 一侧：D-28 / D-29 / D-30。

## D-28 MySQL 连接固定带 clientFoundRows（M3.4）

- MySQL 的 `RowsAffected` 是"改动行数"：UPDATE 写入与现值相同的值时返回 0，SQLite 返回的则是"匹配行数"。
  代码把 0 行当作"没有这一行"（幂等 upsert 之后的 INSERT、worker 登记、把密钥置为已启用），在 MySQL 上就
  撞唯一键或误报 NotFound。`normalizeMySQLDSN` 因此固定设置 `clientFoundRows=true`，让两个方言语义一致。
- 全仓库的 `RowsAffected` 调用点都按"匹配数"理解（带状态条件的 UPDATE 条件不满足时匹配数同样是 0），
  没有依赖"改动数"的地方。
- 已在 `pkg/db` 的 DSN 测试里断言。

## D-29 真实 MySQL 用 8.0.30 验证，5.7 仍只有静态保证（M3.4）

- 本机装不到 MySQL 5.7（brew 的 formula API 不兼容、官方 CDN 与镜像都取不到包、conda-forge 没有 5.7 构建），
  用 conda-forge 的 `mysql-server=8.0.30` 装在临时目录跑的 `make test-mysql`。
- 脚本仍按 5.7 写（`internal/sqlcheck` 的 5.7 规则检查照旧），compose 里也仍是 mysql:5.7。8.0 与 5.7 的差异
  （默认字符集、保留字、JSON 函数、utf8mb4_bin 的 PAD SPACE 语义）没有在 5.7 上实测。
- 上线前应在目标版本的 MySQL 上重跑 `make test-mysql`（一条命令）。

## D-30 共享库的迁移：文件名跨服务唯一，并发启动不失败（M3.4）

- 部署拓扑把 MPS、VOD、身份库指向同一个 MySQL 库，三者共用一张 `schema_migrations`，版本就是文件名。
  同一方言下三个服务的迁移文件名必须互不相同：VOD 的 `0001_init.sql` 改名为 `0001_vod_init.sql`
  （身份库当初已为此加了 `identity` 前缀），`internal/sqlcheck` 把它变成构建期检查。
  改名的迁移在旧库上会再跑一次；两个方言的 VOD 迁移都可重入（`IF NOT EXISTS`，索引重复由迁移器容忍）。
- API 与 worker 同时启动、各自执行迁移：SQLite 在写锁内（事务为 IMMEDIATE）复查版本；MySQL 逐语句可重入，
  版本行的重复键按"已应用"处理，并容忍并发建表的 1050。不用命名锁（硬约束 1）。
- 两个行为各有一个回归测试：`TestSharedDatabaseMigrations`、`TestConcurrentMigrations`。

## 待用户确认

1. **云厂商对象存储的凭证**（M0.4）：选业务方实际会用的那一家，按 [S3-COMPAT.md](../ops/S3-COMPAT.md) 第 5 节
   的清单逐项复核后回填；不影响当前交付。
2. **生产 Redis 集群的注入方式**（7.8.1）：环境变量名（建议 `OPENVAAS_REDIS_ADDR` /
   `OPENVAAS_REDIS_PASSWORD` / `OPENVAAS_REDIS_TLS`）与负责人；控制面和 worker 两边都要注入。
   目前的默认值就是这三个名字。
3. **容器标签的键名与取值**（7.8.2）：平台用哪个标签区分 CPU 版与 GPU 版、GPU 规格怎么写；
   填进 `worker.capability`（`label_key` / `label_env` / `gpu_values` / `gpu_prefixes` / `class_template`）。
4. **扩缩容的阈值与持续时间**（7.8.3）：建议按 [OPERATIONS.md](../ops/OPERATIONS.md) 2.7 的口径
   （槽位利用率 > 85% 扩、< 30% 缩）起步，按业务量调整。
5. **生产用的 MySQL 版本**（D-29）：验证用的是 8.0.30；脚本与 compose 按 5.7 写。上线前在目标版本上
   重跑 `make test-mysql`。
