# OpenVaaS 架构设计

> OpenVaaS 是一套对标阿里云 **MPS（媒体处理）** + **VOD（视频点播）** 的点播视频云：OpenMPS 独立可服务、OpenVOD 以 OpenMPS 和对象存储为底座、
> 自带可运行的 CDN 边缘节点、端到端多租户。目标是在一个晚上跑通全链路，同时让代码结构可以直接作为 10 人团队继续演进的起点。
>
> 本文按"已实现"的状态撰写；验证范围见第 11 节。API 细节见 [API-MPS.md](API-MPS.md)、[API-VOD.md](API-VOD.md)。

---

## 1. 目标与范围

| 能力 | 实现 |
|---|---|
| **MPS 独立服务** | 只依赖 FFmpeg + 对象存储 + 自己的库；模板、作业、流水线、工作流、调度、通知；独立 OpenAPI |
| **VOD 媒资系统** | 视频 / 图片 / 辅助文件 / 分类 / 媒体信息 / 转码流；上传网关、转码编排、截图、播放、回调 |
| **CDN 加速** | 域名控制面（缓存规则、鉴权、Referer、刷新预热、用量）+ 自带边缘缓存节点 |
| **多租户** | RAM 风格用户与 AK/SK、桶级隔离、配额与计量；所有 API 以租户为边界 |
| **OpenAPI** | 阿里云 RPC 风格：`Action` + V1 签名（HMAC-SHA1），参数命名与语义对齐阿里云 |

**不做（首版）**：AI 智能生产（ASR / OCR / 审核 / 智能封面）、私有 DRM、直播、计费出账、K8s 弹性调度。第 10 节给出接入点。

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
                 │  媒资/编排/播放   │  │ (vod 内置)    │  │  缓存·鉴权·回源   │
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
                 │ DB: MPS 库 (作业)   │   │ DB: VOD 库 (媒资)   │   SQLite → MySQL/PG
                 └────────────────────┘   └────────────────────┘
```

**关键边界**

- MPS 不知道 VOD 的存在。它眼里只有「租户、桶、对象、模板、作业」。
- VOD 通过 **MPS 的 OpenAPI**（服务账号 + `TenantId` 委派）提交作业，通过 **签名 Webhook + 定时对账** 拿结果，不依赖进程内调用。
- Edge 只认「域名 → 租户桶」和域名配置，配置从 VOD 控制面拉取并落盘；VOD 挂了 Edge 继续用本地配置和缓存服务。
- 三个组件共享同一套对象存储抽象，但各自有独立数据库，互不耦合。

---

## 3. 技术栈

| 层次 | 选型 | 理由 |
|---|---|---|
| 语言 | **Go 1.26+** | 云原生基础设施事实标准；单二进制、并发与进程控制好、招聘容易 |
| HTTP | 标准库 `net/http`（1.22 增强路由） | RPC 路由本来就薄，不引框架 |
| 媒体处理 | **FFmpeg / ffprobe 5.x+**（libx264 / x265 / aac） | 业界事实标准，命令行可组合、易隔离和观测 |
| 对象存储 | 自研 `ObjectStore` 接口 + **本地 FS** / **S3**（minio-go） | 零依赖上手；生产接 MinIO / Ceph / 阿里云 OSS / AWS S3 |
| 数据库 | **SQLite**（modernc 纯 Go 驱动，WAL）起步；SQL 保持可移植 | 一个文件即可跑；后续换 MySQL/PostgreSQL 只换驱动 |
| 配置 | YAML + 环境变量展开 | 运维习惯 |
| 日志 / 指标 | `log/slog` 结构化 JSON；自研 Prometheus 文本暴露 | 标准库，不引依赖 |
| 前端 | 内嵌静态资源（`embed`）：Console + 播放器页 | 无构建链 |
| 部署 | 多阶段 Dockerfile + docker-compose（快速上手配置 / 外部 S3 配置） | 本地/测试一键；生产可上 K8s |
| 测试 | `go test`；集成测试跑真实 FFmpeg；S3 用进程内 gofakes3 | 不依赖外部服务即可回归 |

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
- **桶注册表**：把桶名映射到对象存储实例，并记录归属租户。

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

按 `Host` 路由域名 → 租户桶；URL 鉴权（A / B / C）、Referer 黑白名单；磁盘缓存（TTL 规则、ETag 条件回源、Range、LRU 淘汰、并发回源合并）；
HLS 播放列表 URI 改写与 `auth_path` 作用域校验；刷新 / 预热任务执行；访问日志与按小时用量上报。

### 4.5 共享基础包 `pkg/`

| 包 | 职责 |
|---|---|
| `openapi` | 阿里云风格 RPC 服务端框架（签名、参数绑定、错误、分页、身份级别）+ 客户端 |
| `storage` | 对象存储抽象（fs / s3），两个后端跑同一套一致性测试 |
| `db` | SQLite 打开（WAL、busy timeout、immediate 事务）、迁移、事务助手 |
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
mps_buckets                 (name → store, owner tenant)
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
vod_upload_sessions / vod_url_upload_jobs
vod_transcode_template_groups / vod_watermarks
vod_domains ──< vod_domain_configs / vod_edge_tasks / vod_domain_usage
vod_refresh_tasks
vod_callbacks / vod_usage_daily
```

约定：时间戳一律 INTEGER（Unix 毫秒），JSON 一律 TEXT，布尔用 0/1，占位符用 `?`，不使用厂商专有的 upsert 语法。

---

## 6. 关键流程

### 6.1 上传

```
客户端                     VOD                      对象存储
  │ CreateUploadVideo        │                          │
  │─────────────────────────>│ 建视频(状态=Uploading)     │
  │<─────────────────────────│ UploadAddress/UploadAuth │
  │ PUT /upload/{id}?token   │                          │
  │─────────────────────────>│ 流式写入(可选 MD5 校验) ──>│
  │                          │ 收尾：状态 Normal          │
  │                          │ 提交 MPS MediaInfo 作业    │
  │                          │ (可选) 提交转码作业         │
  │                          │ 回调 UploadComplete        │
```

上传令牌只存哈希，一次性、默认 6 小时有效；对象路径由服务端决定。分片上传先把分片存为 `<key>.part.NNNNN`，
`/complete` 时按序拼接后删除分片。

### 6.2 转码

```
VOD                     MPS                     Worker                对象存储
 │ SubmitTranscodeJobs    │                        │                      │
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

---

## 7. OpenAPI 设计

- **协议**：HTTP POST / GET，表单或查询串参数，JSON 响应。
- **公共参数**：`Action`、`Version`、`Format`、`AccessKeyId`、`SignatureMethod=HMAC-SHA1`、`SignatureVersion=1.0`、
  `SignatureNonce`、`Timestamp`、`Signature`。
- **签名**：阿里云 V1 —— 参数按键排序、RFC3986 编码，`StringToSign = Method&%2F&percentEncode(canonicalQuery)`，
  `HMAC-SHA1(Secret+"&")` 后 Base64。测试用阿里云文档的示例请求做了向量校验。
- **参数风格**：标量 `Title=x`；数组 `Outputs.1.TemplateId=…`；复杂结构可直接传 JSON 字符串。两种写法由同一个绑定器解析。
- **响应**：`{"RequestId":"…", …}`；分页 `Total / PageNo / PageSize`。
- **错误**：`{"RequestId":"…","Code":"…","Message":"…"}`，HTTP 状态码同步。错误码沿用阿里云命名。
- **版本**：MPS `2014-06-18`；VOD `2017-03-21`；用户与访问密钥 `2015-05-01`。
- **身份级别**：每个动作声明所需级别（用户 / 服务账号 / root）；服务账号必须传 `TenantId` 代表租户操作。

---

## 8. 多租户与安全

普通请求只使用签名身份。网关忽略用户试图指定的其他账号，不允许通过业务参数切换资源归属。更换或禁用某把密钥不会改变原有作业和媒资的归属。

- **平台管理员**用 `UserId` 选择资源所属用户，查询全部审计记录时可省略。旧版资源调用和审计筛选仍兼容 `TenantId`，两个字段同时提供时必须一致。管理员管理用户密钥只接受 `UserId`。
- **内部委派**由 VOD 的 `MPSClient.ForUser(userID)` 在签名前统一写入 `TenantId`。目标必须是已启用的普通用户。服务账号无权代管密钥。VOD 专用账号用于登记平台桶（`CreateBucket`）、管理流水线与转码模板、提交作业及批量查询结果。作业回调与对账仍使用 `Job.UserId`。
- **独立部署**时，MPS 可以使用自己的身份库。VOD 与 MPS 联用时，两者的 `identity.database` 应指向同一数据库，并使用一致的 `security.master_key`。使用 SQLite 时确认两个进程打开同一个文件，建议使用绝对路径。
- **旧库切换**前先暂停写入并备份。核对两套库中的用户 ID、角色、状态、密钥归属和加密主密钥。若同一个 ID 在两套库代表不同用户，先解决冲突并核对关联业务数据。将原有账号和密钥按原归属迁入共享库后再修改配置，并验证两端的资源可见性。启动引导只创建配置里的账号，不合并旧数据。

| 面 | 做法 |
|---|---|
| 身份 | 租户（UserId）+ 多把 AK/SK；AK → 租户解析在网关层完成 |
| 认证 | 请求签名（HMAC-SHA1）+ 时间戳 ±15 分钟 + Nonce 防重放（单机内存；多实例应换 Redis） |
| 授权 | 每个动作声明身份级别；所有数据访问带 `tenant_id` 条件；跨租户访问一律返回 NotFound，不泄露资源是否存在 |
| 服务账号 | VOD 用一个受信任的服务账号调用 MPS，通过 `TenantId` 委派；普通租户无法使用 `TenantId` |
| 存储隔离 | 每租户独立桶（`ovod-<uid>` / `mps-<uid>`）；Edge 域名绑定租户桶；对象键禁止 `..` 与绝对路径 |
| 密钥 | AK Secret、播放密钥、回调密钥用 AES-256-GCM 静态加密（主密钥来自配置）；上传令牌只存 SHA-256 哈希 |
| 播放 | URL 鉴权（A / B / C）+ Referer + 可选 HLS AES-128；播放地址默认 1 小时有效 |
| 上传 | 一次性上传令牌、短有效期、对象路径由服务端决定、大小上限、可选 Content-MD5 |
| URL 拉取 | 只允许 http/https；默认拒绝解析到回环 / 私网地址的 URL（防 SSRF），重定向逐跳校验 |
| 配额 | 存储字节数、转码时长（按月）；超限拒绝 |
| 计量 | 存储、转码秒数、CDN 流量 / 请求数，按天 / 小时聚合 |
| 内部接口 | VOD↔MPS 回调用 HMAC 签名；Edge↔VOD 配置同步用共享令牌（常量时间比较） |
| 边缘配置落盘 | 最近一次域名配置保存在边缘缓存目录的 `domains.json`（权限 0600），其中含明文的 URL 鉴权密钥，以便控制面不可达时继续服务；缓存目录应按机密数据对待 |
| 进程 | FFmpeg 参数始终以 argv 传入，不经过 shell |

---

## 9. 可靠性设计

- **作业状态机**：`Submitted → Transcoding → Success | Fail`，任意阶段可 `Canceled`。
- **租约**：Worker 领取作业时写 `lease_until`，每 `lease/3` 心跳续租；控制面的回收器把过期租约的作业重新入队
  （超过最大次数则判 `WorkerLost`），并处理"取消后 worker 消失"的情况。
- **重试分类**：FFmpeg 崩溃 / 被信号杀死、存储与 IO 错误会重试；输入不存在、参数错误、FFmpeg 正常退出但失败等确定性错误不重试。
- **幂等**：`ClientRequestId` 在租户内唯一，重复提交返回同一作业。
- **取消**：控制面置取消标记，Worker 心跳感知后杀掉 FFmpeg 子进程。
- **回调 + 对账**：VOD 依赖 MPS Webhook，同时每 30 秒轮询超过 20 秒未完成的任务做兜底；回调处理幂等。
- **回调重试**：指数退避，落库可观测，超过上限放弃。
- **租户开通幂等**：桶、MPS 流水线、默认域名、默认模板组每一步都可重复执行；MPS 不可用时开通会推迟到下次请求。
- **Edge 高可用**：域名配置、任务游标、用量计数落盘；控制面不可达时继续用本地配置和缓存服务。
  刷新 / 预热任务先执行再确认，游标只在确认成功后推进，所以重复执行是安全的。

---

## 10. 演进路线（10 人团队）

| 阶段 | 内容 |
|---|---|
| M1（本项目） | 单机全链路：MPS + VOD + Edge，SQLite + FS / S3 |
| M2 | MySQL / PostgreSQL；Redis（Nonce、缓存、分布式锁）；对象存储上 MinIO / Ceph；K8s 部署；边缘节点 TLS |
| M3 | 消息队列（Kafka / RocketMQ）替代数据库队列；转码 Worker 池按队列分片；GPU 转码（NVENC） |
| M4 | AI 能力接入（ASR 字幕、OCR、审核、智能封面）作为 MPS 新作业类型；内容审核 |
| M5 | 边缘：OpenResty / 自研多级缓存、P2P、DRM（Widevine / FairPlay）、实时日志（ClickHouse） |
| M6 | 计费出账、运营后台、监控告警体系（Prometheus + Grafana）、混沌演练 |

**已预留的扩展点**：MPS 作业类型（在 `processor.go` 增加一个分支与模板类型）；`ObjectStore` 接口（新增后端）；
Edge 源站类型（`OriginType`）；VOD 回调事件类型（`validEvents`）；CDN 配置函数（`validateFunction`）。

---

## 11. 验证状态

| 项 | 状态 |
|---|---|
| 基础包单元测试（签名、参数绑定、FFmpeg 参数、m3u8、存储双后端、加密、回调、身份、迁移、指标） | 已通过 |
| MPS 集成测试（真实 FFmpeg） | 已通过，文件系统和 S3 协议两种后端各跑一遍 |
| VOD 集成测试（内嵌真实 MPS） | 已通过，两种后端各跑一遍 |
| 三服务端到端（经边缘节点播放 HLS） | 已通过 |
| 一体化进程 + CLI 的真实冒烟 | 已通过（上传 → 转码 → 经边缘取 HLS、缓存命中、鉴权、Range） |
| 真实对象存储（MinIO / Ceph / 云厂商 S3） | **未实测**，S3 后端只在 S3 协议模拟服务（gofakes3）上验证 |
| 容器镜像与 docker-compose | **未实测**（构建机没有可用的容器运行时） |
| 边缘节点 HTTPS | 未实测（需要自备证书） |
| MySQL / PostgreSQL | 未接入 |
