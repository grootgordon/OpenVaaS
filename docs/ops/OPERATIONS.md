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

### 2.9 VOD 请求与任务排查

1. 分别检查 VOD 与 MPS 的 `/healthz`，对照 `/api/actions` 和 `DescribeOperationLogs`。审计异步入库，按时间、动作和状态查询后用 `RequestId` 关联。请勿记录签名请求、回调原文或临时 URL。
2. VOD 默认按进程限流。配置 `security.redis.addr` 后，多实例共用 Nonce 和账号限流。Nonce 存储不可达时签名请求和健康检查返回 503。若仅限流脚本执行失败，网关放行并计数 `openvaas_vod_ratelimit_errors_total`。检查 Redis 地址、TLS、权限和连接容量。避免直接清空仍在防重放窗口内的状态。
3. 上传成功但探测或转码尚未出现时，用视频 ID 查 `ListTranscodeTask` 和 MPS 健康状态。自动处理请求存入 `vod_ingest_jobs`，启动后会继续提交。MPS 短暂不可用时按退避策略重试，普通服务错误或限流最多尝试 5 次。提交持续失败时检查 VOD 日志与转码失败原因，核实后再人工提交。
4. 回调丢失时，VOD 默认每 30 秒对超过 20 秒未更新的处理任务执行查询。排查签名配置、MPS 流水线及回调路径。`ListURLUploadJobs` 查看拉取历史。`ListVodCallbacks` 查看业务投递记录。接收端恢复并具备幂等能力后，对失败记录执行 `RetryVodCallback`。
5. 预览失败先确认播放域名启用、指向正确 Edge、协议与证书匹配。检查主播放列表、变体及分片的 HTTP 状态，使用新签发的链接复核。域名同步存在间隔，删除、轮换和停用后需验证各节点已经更新。
6. 上传被中断时，先查 `GetVideoInfo` 确认是否已经入库。待上传的视频可按[续传步骤](../api/API-VOD.md#中断后续传)刷新票据。合并完成后服务立即尝试删除分片，失败的记录由后台每分钟重试。若 `vod_upload_parts` 中的 `Retired` 记录持续增长，检查删除对象的权限和存储连接。请勿按对象名前缀批量删除仍在使用的分片。

### 2.10 Edge 数据面与多节点

**启动检查**

默认配置下，Go 管理进程启动 OpenResty 并推送初始状态。Edge 的 `GET /healthz` 在状态就绪前返回 HTTP 503 和 `starting`，就绪后返回 HTTP 200 和 `ok`。若持续未就绪，检查管理进程日志和 `run/error.log`。

如果日志出现 `too long path in the unix domain socket`，说明 `run/admin.sock` 或 `run/origin.sock` 的绝对路径超过系统限制。`run` 与 `cache.dir` 同级，新部署可选用较短的缓存目录或一体化 `--data` 路径。macOS 默认临时目录较长，运行本地验证脚本时可临时指定 `TMPDIR=/tmp`，例如 `TMPDIR=/tmp make sdk-smoke`。

**日志位置**：访问日志是 JSON 行，默认写进程标准输出（容器里即容器日志），可用 `log.access_log` 指定文件；行内没有查询串，`Referer` 只保留 scheme、host 和 path。nginx 错误日志在缓存目录同级的 `run/error.log`。独立部署的 `openvaas-edge` 将管理日志写入标准错误。一体化部署的 `openvaas serve` 将管理日志写入标准输出。

**`X-Cache` 取值**：

| 值 | 含义 |
|---|---|
| `HIT` | 命中缓存；等待其他请求回源填充的请求也算 `HIT` |
| `MISS` | 未命中，回源读取并写入缓存 |
| `EXPIRED` | 缓存条目过期，回源取回了新内容 |
| `REVALIDATED` | 条目过期，源站以 304 确认未变化，继续用旧内容并刷新 TTL |
| `BYPASS` | 按规则不缓存（TTL 为 0、超过大小上限的对象），直接回源 |
| `STALE` | 源站故障时返回的过期副本（响应带 `Cache-Control: no-store`）；未缓存过的对象仍返回 502 |

**域名不服务时**，依次确认：域名在 VOD 侧已启用；边缘已拿到该配置（`/healthz` 返回的 `domains` 数量，注意域名同步存在间隔）；播放链接签名未过期且 `Host` 与域名一致。Referer 或 URL 鉴权拒绝时返回 403，响应体是纯文本的英文原因（如 `url auth failed`）。

**多节点的刷新与预热**：每个节点独立拉取、执行并确认任务。VOD 任务列表在第一个节点确认后就显示成功，其余节点随后完成；排查缓存不一致时逐个节点核对 `X-Cache` 结果，不要假设一次刷新同时到达全部节点。

**用量与节点标识**：用量按节点分列存储、读取时按小时汇总，多节点不会互相覆盖。节点标识来自 `node_id`（默认主机名），可在 VOD 库 `vod_edge_task_acks` 与 `vod_domain_usage` 的 `node_id` 列核对各节点的任务确认和用量。

**限流与 429**：`server.limits` 默认关闭。开启后，超过每客户端 IP 请求速率或并发连接上限的请求返回 429，响应体为 `request limit exceeded`；`/healthz` 与 `/metrics` 不受限。`/metrics` 的 `openvaas_edge_rejections_total{reason="rate"}` 与 `{reason="conn"}` 是被拒绝的请求数。限流按日志中的客户端地址计算：Edge 位于入口代理之后时，代理必须在 `server.trusted_proxies` 中，否则所有访客都按代理地址计数，等同于对整个入口限流。未缓存的路径首次访问会向源站发一次 HEAD 探测，探测在限流之后执行，被拒绝的请求不产生回源。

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
- Redis 的队列可由数据库对账重建。Nonce 和限流状态丢失会影响当前防重放窗口和限流额度，恢复流量前需单独评估。
- 对象存储：业务方的数据，由业务方自己负责。
