# OpenVaaS 架构设计

本文说明当前实现。产品边界见[需求与验收](../requirements/README.md)，技术取舍见[架构决策](../adr/README.md)。接口示例见 [MPS](../api/API-MPS.md) 和 [VOD](../api/API-VOD.md)。

---

## 1. 目标与范围

| 能力 | 实现 |
|---|---|
| **MPS 独立服务** | 只依赖 FFmpeg + 对象存储 + 自己的库；模板、作业、流水线、工作流、调度、通知；独立 OpenAPI |
| **VOD 媒资系统** | 视频 / 图片 / 辅助文件 / 分类 / 媒体信息 / 转码流；上传网关、转码编排、截图、播放、回调 |
| **CDN 加速** | 域名控制面（缓存规则、鉴权、Referer、刷新预热、用量）+ 自带边缘缓存节点 |
| **多租户** | RAM 风格用户与 AK/SK、桶级隔离、配额与计量；所有 API 以租户为边界 |
| **OpenAPI** | 阿里云 RPC 风格：`Action` + V1 签名（HMAC-SHA1），参数命名与语义对齐阿里云 |

**不做（首版）**：AI 智能生产（ASR / OCR / 审核 / 智能封面）、私有 DRM、直播、计费出账、K8s 弹性调度。

---

## 2. 总体架构

```
                 ┌──────────────────────────────────────────────────────────┐
                 │  租户 / 客户端：Console · 播放器 · SDK / CLI · 业务方服务    │
                 └────────┬──────────────────┬───────────────────┬──────────┘
              OpenAPI     │        上传       │        播放        │
                          ▼                  ▼                   ▼
                 ┌─────────────────┐  ┌──────────────┐  ┌──────────────────┐
                 │     openvod     │  │ 上传网关      │  │  openvaas-edge   │
                 │  媒资/编排/播放   │  │ (vod 内置)    │  │ Go管理+OpenResty │
                 │  CDN 控制面/租户  │  └──────┬───────┘  └────────┬─────────┘
                 └───────┬─────────┘         │                   │ 回源
          签名 API       │                   │                   │
                         ▼                   │                   │
                 ┌─────────────────┐         │                   │
                 │     openmps     │         │                   │
                 │  模板/作业/工作流 │         │                   │
                 │  调度/通知       │         │                   │
                 └───────┬─────────┘         │                   │
          租约领取        │                   │                   │
                         ▼                   │                   │
                 ┌─────────────────┐         │                   │
                 │ openmps-worker  │         │                   │
                 │ worker (FFmpeg) │         │                   │
                 └───────┬─────────┘         │                   │
                         │ 读写              │ 写                │ 读
                         ▼                   ▼                   ▼
                 ┌──────────────────────────────────────────────────────────┐
                 │     对象存储  ObjectStore：S3 / MinIO / Ceph / OSS / 本地FS   │
                 └──────────────────────────────────────────────────────────┘
                 ┌────────────────────┐   ┌────────────────────┐
                 │ DB: MPS 库 (作业)   │   │ DB: VOD 库 (媒资)   │   SQLite / MySQL
                 └────────────────────┘   └────────────────────┘
```

**关键边界**

- MPS 不知道 VOD 的存在。它眼里只有「租户、桶、对象、模板、作业」。
- VOD 通过 **MPS 的 OpenAPI**（服务账号 + `TenantId` 委派）提交作业，通过 **签名 Webhook + 定时对账** 拿结果，不依赖进程内调用。
- Edge 的 Go 管理进程从 VOD 控制面拉取并保存域名配置，执行刷新和预热任务，定期上报用量。管理进程默认启动并监管 OpenResty 子进程，由 OpenResty 处理播放请求。VOD 不可达时，Edge 继续使用本地配置和缓存服务。见 [ADR 0037](../adr/0037-openresty-edge.md)。
- MPS 和 VOD 联用时共享身份库，业务表由各自服务维护。两套业务表可以位于同一个 MySQL 实例。各组件使用同一套对象存储抽象。见 [ADR 0031](../adr/0031-mps-vod-boundary.md)。

---

## 3. 技术栈

| 层次 | 选型 | 理由 |
|---|---|---|
| VOD、MPS 和 Edge 管理进程 | **Go 1.26+** | 支持并发任务调度和子进程管理 |
| API 服务 | 标准库 `net/http`（1.22 增强路由） | RPC 路由本来就薄，不引框架 |
| 媒体处理 | **FFmpeg / ffprobe 5.x+**（libx264 / x265 / aac） | 业界事实标准，命令行可组合、易隔离和观测 |
| 边缘分发 | **OpenResty**（nginx + LuaJIT），Go 管理进程渲染配置并监督 | 缓存热路径留在 nginx C 实现（sendfile、共享内存索引、并发回源合并、原生条件与 Range 请求），Lua 负责路由、鉴权、缓存键计算和播放列表改写 |
| 对象存储 | 自研 `ObjectStore` 接口 + **本地 FS** / **S3**（minio-go） | 零依赖上手；生产接 MinIO / Ceph / 阿里云 OSS / AWS S3 |
| 数据库 | SQLite（本地快速启动）与 MySQL（联调、部署） | 两套迁移结构同步，应用层维护关联，禁止外键 |
| 配置 | YAML + 环境变量展开 | 运维习惯 |
| 日志 / 指标 | `log/slog` 结构化 JSON；自研 Prometheus 文本暴露 | 标准库，不引依赖 |
| 前端 | MPS 和 VOD 共用 Ant Design、React、TypeScript、Vite 控制台和会话网关 | 静态资源嵌入 Go 二进制，运行时无需 Node.js |
| 部署 | 多阶段 Dockerfile + docker-compose（快速上手配置 / 外部 S3 配置） | 本地/测试一键；生产可上 K8s |
| 测试 | `go test`；集成测试运行真实 FFmpeg 和 OpenResty，S3 用进程内 gofakes3 | 缺少 OpenResty 时跳过依赖它的测试 |

**为什么是 Go**：转码服务本质是「进程编排 + IO 密集 + 长任务」，goroutine、context 取消、exec 进程控制非常合适。

---

## 4. 服务与职责

### 4.1 openmps（OpenMPS 媒体处理控制面）

- **模板**：转码、截图、水印模板（增删改查）；模板 JSON 结构对齐阿里云。
- **作业**：Transcode / Snapshot / MediaInfo / Analysis，提交、查询、取消。
- **流水线 Pipeline**：队列开关（Active / Paused）+ 完成通知（Webhook）。
- **工作流 Workflow**：DAG 编排（转码 → 截图 / 媒体信息 / 分析），变量替换。
- **调度**：作业状态机、租约领取、心跳续租、超时回收、失败重试、幂等（`ClientRequestId`）。
- **通知**：签名 Webhook，失败退避重试，落库可查。
- **桶注册表**按账号和桶名定位存储。自有桶使用平台配置的端点白名单，凭证加密存储。
- **控制台**由 API 进程提供，登录后通过会话适配器进入原有签名网关，沿用权限和审计。见[控制台说明](../ops/CONSOLE.md)。

### 4.2 openmps-worker（OpenMPS 转码执行器）

领取作业 → 下载输入 → 由模板生成 FFmpeg argv → 执行并解析进度 → 上传产物 → 回写结果。
无状态、可水平扩展（靠数据库租约互斥）；心跳续租；支持取消（杀进程）；重试只针对崩溃 / 信号 / 存储故障。

### 4.3 openvod（OpenVOD 点播控制面）

- **媒资**：视频、图片、辅助文件、分类（最多三级）、媒体信息、转码流。
- **上传**：上传凭证（`UploadAddress` / `UploadAuth`）+ 上传网关（流式、MD5 校验、分片）；URL 拉取上传。
- **转码编排**：转码模板组同步映射为 MPS 模板；提交作业；结果回写为"流"；模板组级别的加密与水印。
- **截图**：普通截图 / 雪碧图 / 封面。
- **播放**：`GetPlayInfo` / `GetVideoPlayAuth`，HLS 多码率，URL 鉴权签名，HLS AES-128 标准加密。
- **CDN 控制面**：域名、配置函数、刷新 / 预热、用量；向边缘节点提供配置同步与任务接口。
- **多租户**：用户、AK/SK、配额、计量、回调；租户开通（桶、MPS 流水线、默认域名、默认模板组）。
- **Console + 播放器页**。

### 4.4 openvaas-edge（平台共用的边缘节点）

Edge 默认由两个部分组成，见 [ADR 0037](../adr/0037-openresty-edge.md)。**Go 管理进程**负责配置解析、控制面轮询（域名、任务、用量）、状态落盘（域名配置、任务游标与刷新代数、用量计数）、渲染 `nginx.conf`，并把 OpenResty 作为子进程启动、监督和重启。**OpenResty 数据面**承担请求热路径：nginx `proxy_cache` 提供磁盘缓存、并发回源合并、LRU 淘汰、条件与 Range 请求；Lua 在 rewrite 阶段按 `Host` 路由域名 → 租户桶，执行 URL 鉴权（A / B / C）、Referer 黑白名单、TTL 规则与缓存键计算，在输出过滤阶段补响应头。开启 URL 鉴权时，HLS 播放列表经缓冲子请求改写子 URI 并校验 `auth_path` 作用域。刷新 / 预热任务由管理进程执行：刷新递增缓存键代数，预热经 admin 套接字发起。访问日志为 JSON 行（不含查询串），按小时用量上报 VOD。请求阶段、缓存键、代数刷新、admin 接口与 nginx 配置规则的机制细节见[边缘数据面](EDGE.md)。

### 4.5 共享基础包 `pkg/`

| 包 | 职责 |
|---|---|
| `openapi` | 阿里云风格 RPC 服务端框架（签名、参数绑定、错误、分页、身份级别）+ 客户端 |
| `storage` | 对象存储抽象（fs / s3），两个后端跑同一套一致性测试 |
| `db` | SQLite 与 MySQL 连接、迁移、事务助手 |
| `ffmpeg` | 模板类型、参数构建（不拼 shell）、执行与进度、ffprobe、媒体分析 |
| `hlsutil` | m3u8 解析与改写 |
| `secret` | 密钥静态加密（AES-256-GCM） |
| `identity` | 用户与访问密钥模型（RAM 风格），MPS / VOD 共用 |
| `httpx` | 日志、恢复、CORS、请求 ID、指标 |
| `webhook` | 签名回调发送与校验 |
| `config` | YAML + 环境变量展开 |

---

## 5. 核心数据模型

账号与密钥存放在共享身份库中，`tenants.id` 对应对外的 `UserId`，每个账号可以有多条 `access_keys`。两个产品各自保存业务数据，通过 `tenant_id` 记录归属。

### 5.1 MPS

```
mps_buckets                 (tenant + name → store)
mps_templates_transcode / _snapshot / _watermark
mps_pipelines               (队列开关 + 通知配置)
mps_workflows               (DAG topology JSON)
mps_jobs                    (状态机、租约、重试、输入输出、结果、notify_pending)
mps_idempotency             (tenant + client_request_id → job)
mps_workflow_executions     (活动状态、租约)
mps_notifications           (回调重试队列)
```

### 5.2 VOD

```
vod_tenant_settings         (桶、MPS 流水线、配额、播放密钥、回调配置)
vod_categories              (树, 最多 3 级)
vod_videos ──< vod_streams            (每个转码产物一条)
         ├──< vod_transcode_tasks
         └──< vod_snapshot_jobs
vod_images / vod_attached_files
vod_upload_sessions / vod_url_upload_jobs / vod_ingest_jobs
vod_transcode_template_groups / vod_watermarks
vod_domains ──< vod_domain_configs / vod_edge_tasks / vod_domain_usage
vod_edge_tasks ──< vod_edge_task_acks
vod_refresh_tasks
vod_callbacks / vod_usage_daily / vod_operation_logs
```

时间以 Unix 毫秒保存，SQL 参数使用 `?` 占位符。表结构以 [MPS 迁移](../../internal/mps/migrations)、[VOD 迁移](../../internal/vod/migrations)和[身份库迁移](../../pkg/identity/migrations)为准。两种数据库的结构一致性由 [SQL 检查](../../internal/sqlcheck)验证。

---

## 6. 关键流程

### 6.1 上传

```
客户端                     VOD                      对象存储
  │ CreateUploadVideo        │                          │
  │─────────────────────────>│ 建视频(状态=Uploading)     │
  │<─────────────────────────│ UploadAddress/UploadAuth │
  │ PUT /upload/video/{id}   │                          │
  │─────────────────────────>│ 流式写入(可选 MD5 校验) ──>│
  │                          │ 入库与登记待处理任务          │
  │                          │ 提交 MPS MediaInfo 作业    │
  │                          │ (可选) 提交转码作业         │
  │                          │ 回调 UploadComplete        │
```

客户端用 `X-Upload-Token` 提交令牌。服务端只存哈希，默认 6 小时有效。刷新时轮换令牌，完成上传后不可再次写入。对象路径由服务端决定。每次分片写入使用独立对象。`vod_upload_parts` 按账号和上传 ID 记录分片大小、SHA-256 和状态。只有仍持有有效票据的写入才能发布分片。`/complete` 认领会话后按序拼接，再由事务发布媒资并标记待清理分片。后台回收退役对象和过期分片，删除失败的记录留待下次重试。参见[上传决策](../adr/0034-vod-ingest.md)。

文件上传与 URL 拉取在发布媒体时一并登记 `vod_ingest_jobs` 和订阅事件。提交 MPS 的首次尝试在上传完成时执行，后台每 3 秒恢复到期的未决请求。探测和转码使用各自稳定的 `ClientRequestId`。MPS 结果按账号、资源与作业 ID 匹配。详见 [ADR 0034](../adr/0034-vod-ingest.md)。

### 6.2 转码

```
VOD                     MPS                     Worker                对象存储
 │ SubmitJobs             │                        │                      │
 │───────────────────────>│ 建作业(Submitted)        │                      │
 │                        │<─── 租约领取 ───────────│                      │
 │                        │                        │ 下载输入 <───────────│
 │                        │                        │ ffmpeg               │
 │                        │                        │ 上传产物 ───────────>│
 │                        │<── 结果/进度 ──────────│                      │
 │<── Webhook(签名) ──────│                        │                      │
 │ 回写 vod_streams        │                        │                      │
 │ 回调 TranscodeComplete  │                        │                      │
 │                        │                        │                      │
 │ (兜底) 每 30s 对账超过 20s 未完成的任务：QueryJobList                       │
```

### 6.3 播放

```
播放器            VOD                  Edge               对象存储
 │ GetPlayInfo     │                    │                    │
 │────────────────>│ 选流、拼域名、算 auth_key                    │
 │<────────────────│ PlayURL           │                    │
 │ GET master.m3u8?auth_key            │                    │
 │────────────────────────────────────>│ 验签、回源/命中       │
 │<────────────────────────────────────│ 改写子 URI(带鉴权)   │
 │ GET hls_SD/index.m3u8?...           │                    │
 │ GET 00000.ts?...                    │ 命中缓存            │
```

**HLS 鉴权作用域**：签名针对播放列表路径；Edge 改写播放列表时给每个子 URI 追加同一个 `auth_key` 和
`auth_path=<被验签的播放列表路径>`。请求带 `auth_path` 时，Edge 要求"请求路径等于 `auth_path` 或位于其所在目录之下"，
并对 `auth_path` 验签。一个签名覆盖整个 HLS 包，又不会越权访问其他路径。

**两层缓存与代数刷新**：nginx 进程内有公共层（面向客户端、带磁盘缓存）和回源层（Unix 套接字上的内部 server，按存储实例回源，并把域名规则算出的 TTL 写成 `X-Accel-Expires` 交给公共层）。刷新与目录刷新不扫描缓存目录：管理进程递增该域名和路径节点的刷新代数（整域刷新递增域名级代数）并推送给数据面；缓存键包含从根到对象的代数链，被刷新对象的下一个请求自然回源，旧条目由 LRU 淘汰。

---

## 7. OpenAPI 设计

MPS 和 VOD 的 API 进程通过 `GET /api/actions` 提供当前动作和权限目录。`GET /api/openapi.json` 与 `GET /api/identity.openapi.json` 提供随二进制编译的业务与身份契约。原始 `POST /` 和 `POST /{Action}` 同用 V1 签名与授权流程。动作路径要求请求内的 `Action` 与路由一致。见 [ADR 0035](../adr/0035-api-discovery.md)。

网关负责验签、账号解析和授权，再分发到产品动作。调用约定见[签名与参数](../api/API-MPS.md#协议与签名)。普通用户和管理员的密钥管理接口分别生成契约，避免将内部委派参数暴露为普通用户的必填项。

[生成器](../../cmd/openvaas-apidoc/main.go)读取类型化的 Go 请求与响应，输出[接口契约与 SDK](../README.md#接口契约)。VOD 依赖的 MPS 字段还受[兼容性测试](../../internal/mps/frozen_test.go)保护。

---

## 8. 多租户与安全

普通请求只使用签名身份，见 [ADR 0032](../adr/0032-account-scope.md)。网关忽略用户试图指定的其他账号，不允许通过业务参数切换资源归属。更换或禁用某把密钥不会改变原有作业和媒资的归属。

- **平台管理员**用 `UserId` 选择资源所属用户，查询全部审计记录时可省略。旧版资源调用和审计筛选仍兼容 `TenantId`，两个字段同时提供时必须一致。管理员管理用户密钥只接受 `UserId`。
- **内部委派**由 VOD 的 `MPSClient.ForUser(userID)` 在签名前统一写入 `TenantId`。目标必须是已启用的普通用户。服务账号无权代管密钥。VOD 专用账号用于登记平台桶（`CreateBucket`）、管理流水线与转码模板、提交作业及批量查询结果。作业回调与对账仍使用 `Job.UserId`。
- **独立部署**时，MPS 可以使用自己的身份库。VOD 与 MPS 联用时，两者的 `identity.database` 应指向同一数据库，并使用一致的 `security.master_key`。使用 SQLite 时确认两个进程打开同一个文件，建议使用绝对路径。
- **旧库切换**前先暂停写入并备份。核对两套库中的用户 ID、角色、状态、密钥归属和加密主密钥。若同一个 ID 在两套库代表不同用户，先解决冲突并核对关联业务数据。将原有账号和密钥按原归属迁入共享库后再修改配置，并验证两端的资源可见性。启动引导只创建配置里的账号，不合并旧数据。

| 面 | 做法 |
|---|---|
| 身份 | 租户（UserId）+ 多把 AK/SK；AK → 租户解析在网关层完成 |
| 认证 | 请求签名、时间戳与 Nonce 防重放。VOD 可通过 `security.redis.addr` 共享 Nonce 和限流状态，MPS 队列模式使用 Redis，降级行为见[运维手册](../ops/OPERATIONS.md) |
| 授权 | 每个动作声明身份级别，业务查询按有效账号过滤。跨账号管理动作需要平台管理员权限 |
| 服务账号 | VOD 用一个受信任的服务账号调用 MPS，通过 `TenantId` 委派；普通租户无法使用 `TenantId` |
| 存储隔离 | 身份库 `tenant_ids` [永久保留已分配 ID](../adr/0036-account-lifetime.md)。VOD 对存储和桶名组合建立唯一索引。每租户独立桶（`ovod-<uid>` / `mps-<uid>`）；Edge 域名绑定租户桶；对象键禁止 `..` 与绝对路径 |
| 密钥 | 配置主密钥后，AK Secret、播放密钥、域名鉴权配置、拉取地址和回调密钥用 AES-256-GCM 静态加密（主密钥来自配置）；上传令牌只存 SHA-256 哈希 |
| 播放 | URL 鉴权（A / B / C）+ Referer + 可选 HLS AES-128；播放地址默认 1 小时有效 |
| 上传 | 一次性上传令牌、短有效期、对象路径由服务端决定、大小上限、可选 Content-MD5 |
| 出站访问 | 部署模板对 VOD 拉取、业务回调和自定义回源启用公网地址检查，校验目标解析与实际连接。演示环境可访问本机。回调不跟随重定向 |
| 配额 | 上传入库时按账号复查存储。按已知时长预估月转码配额，完成后按输出记录，允许在途任务带来偏差 |
| 计量 | 存储、转码秒数、CDN 流量 / 请求数，按天 / 小时聚合 |
| 内部接口 | VOD↔MPS 回调用 HMAC 签名；Edge↔VOD 配置同步用共享令牌（常量时间比较），并接受可选的 `X-OpenVaaS-Node` 节点标识（1–64 个字符，`[A-Za-z0-9._-]`）；任务按节点确认，用量按节点存储、读取时按小时汇总 |
| 边缘配置落盘 | 边缘运行目录（缓存目录同级的 `run`，权限 0700）保存渲染的 `nginx.conf`（不含存储凭证，0600）、仅回源层读取的 `stores.lua`（S3 访问密钥，0600）、权限 0600 的 admin 与回源层两个 Unix 套接字，以及状态文件（0600）：`domains.json` 含明文的 URL 鉴权密钥，以便控制面不可达时继续服务；`state.json` 存任务游标与刷新代数，`usage.json` 存待上报用量。缓存目录与运行目录应按机密数据对待 |
| 进程 | FFmpeg 参数始终以 argv 传入，不经过 shell |

---

## 9. 可靠性设计

- **分发**以数据库状态为准。`db` 模式轮询数据库，`queue` 模式由分发器将作业 ID 放入 Redis。worker 通过条件更新认领，对账补回遗漏的作业。
- **作业状态机**：`Submitted → Transcoding → Success | Fail`，任意阶段可 `Canceled`。
- **租约**：Worker 领取作业时写 `lease_until`，每 `lease/3` 心跳续租；控制面的回收器把过期租约的作业重新入队
  （超过最大次数则判 `WorkerLost`），并处理"取消后 worker 消失"的情况。
- **重试分类**：FFmpeg 崩溃 / 被信号杀死、存储与 IO 错误会重试；输入不存在、参数错误、FFmpeg 正常退出但失败等确定性错误不重试。
- **幂等**：`ClientRequestId` 在租户内唯一，重复提交返回同一作业。
- **取消**：控制面置取消标记，Worker 心跳感知后杀掉 FFmpeg 子进程。
- **回调 + 对账**：VOD 依赖 MPS Webhook，同时每 30 秒轮询超过 20 秒未完成的任务做兜底；回调处理幂等。
- **回调重试**：指数退避，落库可观测，超过上限放弃。
- **租户开通幂等**：桶、MPS 流水线、默认域名、默认模板组每一步都可重复执行；MPS 不可用时开通会推迟到下次请求。
- **Edge 高可用**：域名配置（`domains.json`）、任务游标与刷新代数（`state.json`）、用量计数（`usage.json`）落盘；控制面不可达时继续用本地配置和缓存服务。OpenResty 意外退出时，管理进程按 1s、2s、4s……（上限 30s）退避重启并重推状态，连续十次失败才结束进程；源站故障时按 `cache.serve_stale` 返回过期副本。管理进程短暂阻塞时，OpenResty 仍可使用内存中的状态和缓存应答。Linux 上管理进程退出会触发内核向 OpenResty 子进程发送 `SIGTERM`。数据面未确认的状态推送（域名配置、刷新代数）标记为待推送，在下一次同步时重试。
  刷新 / 预热任务先执行再确认，游标只在确认成功后推进，所以重复执行是安全的。

---

## 10. 演进与验证

变更公开行为时同步更新[需求与验收](../requirements/README.md)。部署方式与验证范围见[部署说明](../ops/DEPLOY.md)，已完成的 MPS 交付验证见[阶段证据](../archive/GOAL-MPS-PROGRESS.md)。待办统一记录在 [TODO](../../TODO.md)。
