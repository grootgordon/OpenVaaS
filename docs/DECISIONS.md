# 设计决策记录（DECISIONS）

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

## 待用户确认

1. **MySQL 实例或可跑容器的机器**（D-07）：需要一个 MySQL 5.7 实例（或容器运行时）来跑
   `make test-mysql` 和 compose 验证，这是 D1 的证据缺口。本机三条路都不通（brew formula API 不兼容、
   cdn.mysql.com 全部 404、podman vfkit 报 `unsupported macOS version`）。
