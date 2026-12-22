# OpenVaaS 运维手册

> 部署见 [DEPLOY.md](DEPLOY.md)。本文是日常处置：看什么指标、出问题怎么办。
> 指标名以 `openvaas_` 开头，由控制面（`:8090/metrics`）和每个 worker（`:8091/metrics`）暴露。

## 1. 关键指标

| 指标 | 含义 | 怎么看 |
|---|---|---|
| `openvaas_mps_jobs{state}` | 按状态的作业数 | `Submitted` 只涨不落 = 积压，该扩 worker |
| `openvaas_mps_queue_length{class}` | 能力类队列里等待的 ID 数 | 持续贴近上限 = 分发跟不上或 worker 不够 |
| `openvaas_mps_slot_utilization{class}` | 在跑作业 ÷ 在线正常 worker 的槽位 | 持续 > 85% 扩，< 30% 缩 |
| `openvaas_mps_workers_online{class}` | 每类在线的正常 worker | 掉到 0 = 该类作业永远排队 |
| `openvaas_mps_dispatch_latency_seconds` | 提交到入队的等待 | 升高 = 分发被配额或公平性挡住 |
| `openvaas_mps_dispatch_errors_total` | 分发轮次失败 | 增长 = Redis 有问题 |
| `openvaas_mps_dispatch_reconciled_total` | 对账补入的 ID 数 | 持续增长 = 队列在丢 ID（Redis 被清空、worker 取到后崩溃） |
| `openvaas_mps_claim_failures_total` | 取到 ID 但认领失败 | 少量正常（已取消、管道暂停、重复 ID）；大量要查 |
| `openvaas_mps_lease_expired_total{outcome}` | 租约过期回收 | 增长 = worker 假死或被杀 |
| `openvaas_mps_jobs_total{outcome}` | 作业结局 | `fail` 比例升高要查 `openvaas_mps_job_phase_seconds` 定位阶段 |
| `openvaas_mps_worker_degraded` | worker 因队列不可达而降级 | 1 = 正在数据库轮询 |
| `openvaas_mps_worker_status` | worker 登记的状态 | `Draining` / `Drained` |
| `openvaas_mps_ratelimit_errors_total` | 限流器失败（已放行） | 增长 = Redis 有问题 |

排障入口：`QueryJob`（带 `IncludeFfmpegLog=true` 取最近一次尝试的 ffmpeg 日志尾部）、
`ListWorkers`、`ListNotifications`、`DescribeOperationLogs`（按 `RequestId` 查调用记录）。

## 2. 处置手册

### 2.1 Redis 失效

**现象**：`openvaas_mps_dispatch_errors_total` 增长；worker 的 `openvaas_mps_worker_degraded` 变 1；
作业仍在完成，只是变慢。

**自动行为**：分发器暂停入队并告警；worker 退回数据库轮询（2 秒一轮），Redis 恢复后自动切回；
限流器放行并计数；Nonce 退回进程内。**作业不会丢**——数据库是唯一事实。

**处置**：
1. 确认是 Redis 而不是网络：`redis-cli -h … ping`。
2. 恢复 Redis（重启、故障切换）。队列内容丢了没关系，对账会补：分发器每 15 秒把
   "排队中、上次入队超过 30 秒、且 ID 不在队列里"的作业重新入队。
3. 恢复后确认：`openvaas_mps_worker_degraded` 回到 0，`openvaas_mps_dispatch_errors_total` 停止增长，
   `openvaas_mps_jobs{state="Submitted"}` 开始下降。
4. 若 Redis 长时间不可用，可以把 `dispatch.mode` 改成 `db` 重启控制面（worker 同样），
   恢复后再切回 `queue`。

**注意**：多副本下 Redis 不可用期间 Nonce 只在各进程内生效，防重放降级。

### 2.2 worker 假死

**现象**：作业长期停在 `Transcoding`；`openvaas_mps_lease_expired_total` 增长；`ListWorkers` 里少了一个 worker。

**自动行为**：worker 每 10 秒写一次心跳（`mps_workers`），每 1/3 租约续租一次作业；
租约（默认 30 秒）过期后回收器把作业改回 `Submitted`（超过 `max_attempts` 则 `Fail`、错误码 `WorkerLost`），
分发器重新入队。假死的 worker 超过 30 秒没心跳就不再计入队列上限。

**处置**：
1. `ListWorkers` 看哪些 worker 在线、负载多少。
2. 进程还在但不干活：先排空（`SIGTERM`），再不行就 `SIGKILL`；被杀的 worker 上的作业由回收器兜底。
3. 机器 OOM / 磁盘满：看 worker 的 `openvaas_mps_job_phase_seconds` 和作业的 `FfmpegLog`；
   磁盘不足时作业以 `InsufficientStorage` 失败。
4. 升级或缩容：发 `SIGTERM` 排空，确认 `openvaas_mps_worker_status{status="Drained"}` 后再销毁容器；
   **不要直接杀**——在跑的作业会从零重跑。

### 2.3 重跑语义

| 场景 | 行为 |
|---|---|
| 可重试的失败（ffmpeg 崩溃 / 被信号杀死、存储与 IO 错误） | 作业回到 `Submitted`，`attempts` 加一，重新入队；超过 `max_attempts`（默认 3）判 `Fail` |
| 确定性失败（输入不存在、参数错误、ffmpeg 正常退出但失败、空间不足） | 第一次就 `Fail`，不重试 |
| 作业超时 | `Fail`、`JobTimeout`，不重试 |
| worker 崩溃 / 被杀 | 租约过期后回收器改回 `Submitted`，从零重跑 |
| 排空 | 在跑的作业跑完，不重跑 |
| 中止（第二个信号 / `Abort`） | 在跑的作业改回 `Submitted`，从零重跑 |
| 相同 `ClientRequestId` 再次提交（含并发） | 返回第一次的作业，不会重复建 |
| 手动重跑 | 重新提交（换 `ClientRequestId`），或对已有作业不做任何事——没有"重跑"接口 |

**没有断点续转**：任何重跑都从零开始。多输出作业里已完成的输出在作业失败后仍可查询
（`Outputs[].State`），重跑时从请求里的输出重新开始。

### 2.4 存储故障

- 下载和上传各重试 3 次（指数退避）；对象不存在等确定性错误不重试。
- 业务方登记自有桶时做探测（桶存在 + 写 / 读 / 列 / 删），不通过则 `InvalidBucket.NotAccessible`。
- 端点被移出 `storage.endpoint_allowlist` 后，引用它的桶立即不可用。
- 平台桶（服务账号登记的 `ovod-<租户ID>` 等）由平台保证存储侧名字唯一。

### 2.5 通知失败

`ListNotifications`（按 `JobId`、`Status=Failed` 过滤）查失败的回调；`ResendNotification` 重发。
取消的作业、租约回收取消的作业也会发终态回调。慢回调不会阻塞其他通知（并发 8 路）。

### 2.6 限流

超限返回 429 `Throttling` 和 `Retry-After`。租户默认每动作 50 QPS、突发 100；服务账号 200 / 400；
root 不限。限流器不可用时放行并计 `openvaas_mps_ratelimit_errors_total`。
调整：`ratelimit.user`、`ratelimit.service`、`ratelimit.actions.<动作>`。

### 2.7 容量

用 [BENCHMARK.md](BENCHMARK.md) 的"产出分钟 / worker 小时"估算：
需要的 worker 数 = 目标每小时要转的分钟数 ÷ 单 worker 产出，再留两三成余量。
之后交给弹性伸缩：槽位利用率持续高于 85% 扩、低于 30% 缩；`Submitted` 只涨不落也要扩。
能力类（GPU）没有健康 worker 时队列上限为 0，该类作业会一直排队——这是预期行为。

### 2.8 密钥

- AK 可以带名称和范围（`full` / `readonly`）；`readonly` 只能调查询类动作。`ListAccessKeys` 看最后使用时间。
- 主密钥用于加密 AK Secret、回调密钥和自有桶密钥；轮换主密钥需要重新写入这些密文（当前没有在线轮换接口）。
- 停用租户后它的全部密钥立即失效。

## 3. 常见错误码

| 错误码 | 含义 | 处置 |
|---|---|---|
| `InvalidInput.NotFound` | 输入对象不存在 | 业务方检查桶和对象键 |
| `InvalidBucket.NotFound` / `.Disabled` / `.NotAccessible` | 桶未登记 / 已停用 / 探测不通过 | 登记或启用桶；自有桶检查端点白名单与凭证 |
| `InsufficientStorage` | worker 磁盘空间不足 | 清理或扩容 worker 的工作目录 |
| `JobTimeout` | 超过 `worker.job_timeout` | 看 `FfmpegLog`；调大超时或修片源 |
| `WorkerLost` | 租约过期且重试次数用尽 | 查 worker 稳定性 |
| `TranscodeFail` / `SnapshotFail` / `MediaInfoFail` / `AnalysisFail` | 处理失败 | `QueryJob` 带 `IncludeFfmpegLog=true` 看 ffmpeg 输出 |
| `Throttling` | 限流 | 按 `Retry-After` 重试；必要时调配额 |
| `SignatureNonceUsed` | 重放 | 客户端复用 Nonce；多副本且 Redis 不可用时防重放降级 |
| `InvalidNotificationId.NotFound` | 通知记录不存在 | `ListNotifications` 查 ID |

## 4. 备份

- 数据库（MySQL）：作业状态、模板、桶登记、身份、审计的唯一事实；按常规备份。
- Redis：不需要备份，丢了由对账补回。
- 对象存储：业务方的数据，由业务方自己负责。
