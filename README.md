# OpenVaaS

从 0 到 1 构建的视频云平台：对标阿里云 **MPS（媒体处理）** + **VOD（视频点播）**，含 CDN 边缘节点与多租户。
平台名是 OpenVaaS，下面有两套服务：**OpenMPS**（媒体处理）和 **OpenVOD**（视频点播）；身份、对象存储抽象、OpenAPI 框架、SDK 内核和边缘节点是平台共用的部分。
一套代码同时提供这些独立服务和一条"一条命令跑起来"的快速上手路径。

```
上传 ──▶ openvod ──(签名 OpenAPI)──▶ openmps ──▶ FFmpeg Worker ──▶ 对象存储
            │  媒资 / 转码编排 / 播放 / CDN 控制面 / 租户                 │
            └─────────────── 回调 + 定时对账 ◀──────────────────────────┘
播放 ──▶ openvaas-edge（缓存 · URL 鉴权 · Referer · HLS 改写 · 回源）──▶ 对象存储
```

| 服务 | 二进制 | 职责 |
|---|---|---|
| OpenMPS 媒体处理 | `openmps`、`openmps-worker` | 独立的媒体处理服务和控制台，支持模板、作业、流水线、工作流、FFmpeg 执行、通知。只依赖 FFmpeg + 对象存储 + 自己的库 |
| OpenVOD 视频点播 | `openvod` | 媒资（视频/图片/辅助文件/分类）、上传网关、转码编排、截图、播放鉴权、CDN 域名控制面、多租户、Console |
| CDN 边缘（平台共用） | `openvaas-edge` | 按 Host 路由的缓存代理：URL 鉴权（A/B/C）、Referer、缓存规则、Range、HLS 播放列表改写、刷新/预热、用量上报 |
| 一体化 | `openvaas` | 单进程启动以上全部组件（开发/演示用） |
| CLI（平台共用） | `ovaas` | 阿里云 V1 签名的命令行客户端：调用任意动作、上传、等转码、取播放地址 |

设计文档见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)，API 文档见 [docs/API-MPS.md](docs/API-MPS.md)、[docs/API-VOD.md](docs/API-VOD.md)、[docs/API-ACTIONS.md](docs/API-ACTIONS.md)（动作索引）。
**同一账号的 AK/SK 可以调用 MPS 和 VOD。** 只需为客户端指定服务地址，业务请求会自动使用签名密钥所属账号。一个账号可以有多把密钥，轮换密钥不会改变作业和媒资的归属。

[Go、Java、Python 和 TypeScript SDK](docs/SDK.md) 由契约生成器产出，覆盖 [MPS 用户接口](docs/API-MPS-REFERENCE.md) 以及 [VOD 上传、视频查询和播放接口](docs/API-VOD-REFERENCE.md)。
部署见 [docs/DEPLOY.md](docs/DEPLOY.md)，运维处置见 [docs/OPERATIONS.md](docs/OPERATIONS.md)，性能基线见 [docs/BENCHMARK.md](docs/BENCHMARK.md)。
对标阿里云 MPS / VOD 的差距与取舍见 [docs/GAP-ALIYUN.md](docs/GAP-ALIYUN.md)，MPS 优先的路线图与平台设计（多租户接入、存储接入、作业分发、MySQL 改造、SDK、控制台）见 [docs/DESIGN-PLATFORM.md](docs/DESIGN-PLATFORM.md)，MPS 独立交付的目标与验收标准见 [docs/GOAL-MPS.md](docs/GOAL-MPS.md)。

---

## 快速开始

**依赖**：Go 1.26+、FFmpeg 5+（含 libx264 / libx265 / aac）。不需要数据库服务、不需要容器。

```bash
make build                      # 编译全部二进制到 ./bin
./bin/openvaas serve --data ./data
```

启动后：

| 入口 | 地址 |
|---|---|
| OpenVOD OpenAPI / 上传网关 / 播放器页 | http://127.0.0.1:8080/ |
| OpenMPS OpenAPI | http://127.0.0.1:8090/ |
| [OpenMPS 控制台](web/console/README.md) | http://127.0.0.1:8090/console/ |
| CDN 边缘节点（按 Host 路由） | http://127.0.0.1:8082/ |
| 演示账号 AccessKey | `openvaas-demo` / `openvaas-demo-secret` |
| 平台管理员 AccessKey | `openvaas-root` / `openvaas-root-secret` |

演示账号已自动开通：对象桶 `ovod-1001`、默认播放域名 `play-1001.openvod.local`、
默认转码模板组 `standard`（LD/SD/HD 三档 HLS）。

### 查看 MPS 控制台

打开 [MPS 控制台](http://127.0.0.1:8090/console/)，使用上表的演示账号登录。选择「提交任务」，选取已登记的存储桶，输入桶内已有文件的路径。选择「媒体信息提取」可直接提交，转码还需要选择模板和输出路径。任务详情展示各路输出和 FFmpeg 日志。

管理员登录后可在「用户管理」中选择「管理资源」，也可直接查看全部任务、存储端点白名单和全局审计。默认凭证仅用于本机开发。生产环境请更换默认密钥并通过 HTTPS 提供控制台。

### 上传 → 转码 → 播放

```bash
export OPENVAAS_ACCESS_KEY_ID=openvaas-demo
export OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret

# 1. 上传并自动转码（TemplateGroupId=1 是默认模板组）
./bin/ovaas upload ./movie.mp4 --Title "我的视频" --TemplateGroupId 1
# → {"VideoId":"5655...","Size":95625,"Upload":{"Status":"Completed"},...}

# 2. 等待转码完成
./bin/ovaas wait 5655...

# 3. 取播放地址（带 URL 鉴权签名）
./bin/ovaas play 5655...
# → PlayURL: http://play-1001.openvod.local:8082/video/5655.../hls_LD/index.m3u8?auth_key=...

# 4. 播放器页（浏览器打开）
./bin/ovaas play 5655... --auth      # 打印 /play?playauth=... 地址
```

播放域名需要解析到本机，二选一：

```bash
# 方式一：/etc/hosts
echo "127.0.0.1 play-1001.openvod.local" | sudo tee -a /etc/hosts

# 方式二：curl --resolve
curl --resolve play-1001.openvod.local:8082:127.0.0.1 \
  "http://play-1001.openvod.local:8082/video/<videoId>/hls.m3u8?auth_key=..."
```

不带 `auth_key` 的请求会被边缘节点拒绝（403）；带签名的请求可以取到主播放列表、变体播放列表和分片，
播放列表里的子 URI 会被边缘节点自动改写为带签名的地址。

### 调用任意 OpenAPI 动作

```bash
./bin/ovaas ListVideos --PageSize 10
./bin/ovaas GetPlayInfo --VideoId <id> --Formats '["hls"]'
./bin/ovaas SubmitSnapshotJob --VideoId <id> --Count 3 --CoverSnapshot true
./bin/ovaas --json '{"Outputs":[{"OutputObject":"out/a.m3u8","TemplateId":"1"}]}' SubmitJobs ...

# OpenMPS：mps 子命令默认用 MPS 的地址（OPENVAAS_MPS_ENDPOINT）和版本
./bin/ovaas mps ListBuckets
./bin/ovaas mps SubmitMediaInfoJob --Input.Bucket mps-1001 --Input.Object input/sample.mp4
./bin/ovaas mps wait <jobId> --poll 2s --max 30m
```

每个服务的 `GET /api/actions` 列出该服务可供普通用户调用的动作。平台管理员可查阅[账号管理接口](docs/API-MPS.md#平台管理)。

---

## 目录结构

```
cmd/                      各服务入口
  openvaas/              一体化进程（快速上手）
  openmps/               OpenMPS 控制面（可内嵌 worker）
  openmps-worker/        OpenMPS 独立转码 worker
  openvod/               OpenVOD 控制面
  openvaas-edge/         CDN 边缘节点
  ovaas/                 CLI
  openvaas-apidoc/       契约生成器（动作索引、契约快照、OpenAPI、接口参考、四语言 SDK）
pkg/                      共享基础包
  openapi/                阿里云风格 RPC 框架：签名、参数绑定、错误、分页、客户端
  storage/                对象存储抽象：本地 FS / S3（MinIO、Ceph、OSS、AWS）
  ffmpeg/                 模板类型、FFmpeg 参数构建、执行与进度、ffprobe、媒体分析
  hlsutil/  secret/  webhook/  identity/  db/  httpx/  config/  idgen/
internal/
  mps/                    MPS 领域：模板、作业状态机、租约调度、流水线、工作流、通知
  vod/                    VOD 领域：媒资、上传、转码编排、播放、CDN 控制面、回调、租户
  edge/                   边缘：缓存、鉴权、回源、HLS 改写、任务同步
  e2e/                    三服务联调的端到端测试
config/                   单机配置文件样例（mps.yaml / vod.yaml / edge.yaml）
deploy/                   Dockerfile、docker-compose 与容器配置
scripts/                  demo.sh、真实 MinIO / MySQL / Redis 测试脚本、SDK 冒烟脚本
sdk/                      Go / Java / Python / TypeScript SDK（接口层由生成器产出）
docs/                     架构、API、契约快照（contract/）、OpenAPI（openapi/）与 SDK 文档
```

## 配置

每个服务一个 YAML 文件，`${VAR}` / `${VAR:-default}` 会从环境变量展开。完整样例见 `config/`。

| 关注点 | 配置项 | 说明 |
|---|---|---|
| 对象存储 | `storage.stores.<name>` | `type: fs`（`root`）或 `type: s3`（`endpoint`、`access_key`、`secret_key`、`use_ssl`、`region`） |
| 数据库 | `database.path` | SQLite 文件；SQL 保持可移植，可换 MySQL/PostgreSQL |
| 共享账号 | `identity.database.path` 或 `identity.database.dsn` | MPS 和 VOD 使用同一个身份库及相同的主密钥。单机示例默认使用 `./data/identity.db`，可用 `OPENVAAS_IDENTITY_DB` 覆盖 |
| 密钥加密 | `security.master_key` | Base64 的 32 字节主密钥，用于加密 AK Secret、播放密钥、回调密钥；为空时明文存储（仅开发） |
| 转码并发 | `worker.concurrency` | 单个 worker 进程同时执行的作业数 |
| 回调 | `mps.callback_url` / `mps.callback_secret` | MPS 把作业结果推给 VOD 的地址与签名密钥 |
| 边缘同步 | `control_plane.endpoint` / `internal_token` | 边缘节点拉取域名配置、上报用量的控制面地址与令牌 |
| 配额 | `quota.storage_bytes` / `quota.transcode_seconds` | 每个账号的存储与每月转码时长上限，0 为不限 |

**升级已有部署前**，请核对两个服务的身份库。原先分别存放账号的部署需要先备份并合并用户、密钥及资源归属，切换配置不会自动迁移数据。已使用共享库的一体化部署无须迁移。详见[身份与委派](docs/ARCHITECTURE.md#8-多租户与安全)。

生产环境务必设置 `security.master_key`、修改所有演示 AccessKey、关闭 `upload.allow_private_urls`。

## 测试

```bash
make test                               # 全部测试（集成测试需要 ffmpeg）
go test ./pkg/...                       # 基础包单元测试
OPENVAAS_TEST_S3=1 go test ./internal/.. # 对象存储切换为 S3 协议（进程内 gofakes3）再跑一遍集成测试
make test-minio                         # 起本地真实 MinIO，全套测试对着真实对象存储再跑一遍
make test-mysql                         # 起本地 MySQL（或给 OPENVAAS_TEST_MYSQL_DSN），全套测试对着 MySQL 再跑一遍
make test-redis                         # 起本地 Redis（或给 OPENVAAS_TEST_REDIS_ADDR），队列分发测试对着真实 Redis 跑
make gen                                # 重新生成契约快照、OpenAPI、接口参考与四语言 SDK
make sdk-smoke                          # 起一体化进程，四个 SDK 各跑一遍"提交 → 查询 → 收回调（含验签）"
make bench                              # 性能基线：产出分钟 / worker 小时、CPU 秒 / 产出分钟（写入 docs/BENCHMARK.md）
OPENVAAS_TEST_VERBOSE=1 go test ./internal/vod -run TestVODEndToEnd -v
```

| 层次 | 覆盖内容 |
|---|---|
| 单元 | 签名（含阿里云文档向量）、参数绑定、FFmpeg 参数构建、m3u8 解析改写、存储后端一致性（FS + S3）、密钥加密、回调签名、身份存储、迁移、指标输出 |
| MPS 集成（真实 FFmpeg） | 多码率 HLS + MP4、水印、AES-128 加密、截图/雪碧图、媒体信息、内容分析、幂等、取消、暂停流水线、租户隔离、服务账号委派、签名 Webhook、工作流 DAG |
| VOD 集成（内嵌真实 MPS） | 租户开通、单次/分片上传、媒体信息、转码、播放鉴权、PlayAuth、截图与封面、分类、CDN 域名与配置、刷新预热、边缘同步接口、用量、回调、URL 拉取、图片、租户隔离、删除 |
| 端到端 | 上传 → 转码 → 播放地址 → 经边缘节点取 HLS（MISS/HIT、Range、鉴权、刷新、预热、用量上报） |

## 部署

```bash
# 容器快速上手：一个容器跑全部组件（本地文件系统存储，不依赖外部服务）
docker compose -f deploy/docker-compose.yaml --profile quickstart up --build

# 正式形态：MySQL + Redis + MinIO 基础设施，mps / mps-worker / vod / edge 四类容器
cp deploy/.env.example deploy/.env        # 填写密钥；对象存储默认用内置 MinIO，可改指向外部 S3 兼容服务
docker compose -f deploy/docker-compose.yaml up --build
docker compose -f deploy/docker-compose.yaml up --build --scale mps-worker=3   # worker 水平扩容
```

`deploy/config/*.yaml` 是面向 S3 的容器配置，`config/*.yaml` 是单机文件系统配置。
镜像由 `deploy/Dockerfile` 构建（多阶段，运行时镜像自带 FFmpeg）。

生产建议：MPS 控制面与 worker 分离部署（worker 无状态，靠数据库租约互斥，可水平扩容）；
对象存储使用 S3 兼容服务；数据库换 MySQL/PostgreSQL；多实例部署时把签名防重放的 Nonce 存储换成 Redis。
详见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) 第 10 节"演进路线"。

## 与阿里云的对应关系

| OpenVaaS | 阿里云 |
|---|---|
| `openmps` | MPS（媒体处理），API 版本 `2014-06-18`，动作命名与模板 JSON 结构借鉴阿里云 |
| `openvod` | VOD（视频点播），API 版本 `2017-03-21`，动作命名与参数风格借鉴阿里云 |
| 用户 / AccessKey 管理动作 | RAM 风格的动作名（`CreateUser`、`CreateAccessKey`…），API 版本 `2015-05-01`；支持一个账号多把密钥，权限范围为 `full` 或 `readonly` |
| 请求签名 | V1 签名（HMAC-SHA1），算法与阿里云 V1 一致 |
| URL 鉴权 | CDN 的 A / B / C 三种方式 |

接口借鉴阿里云的领域模型和风格，但没有逐一对齐：同名动作的参数和返回结构大多不同，**不能直接用阿里云官方 SDK 调用**，以 OpenVaaS 自己的接口文档和 SDK 为准。

## 已知限制

- AI 能力（ASR、OCR、审核、智能封面）、私有 DRM、直播、计费出账尚未实现，预留了扩展点。
- 数据库默认是 SQLite（一体化进程与单机开发零依赖）；MySQL 5.7 驱动与 `migrations-mysql` 脚本已就位，但尚未在真实 MySQL 服务器上跑过——需要时执行 `make test-mysql`（本机没有 mysqld）。
- `make test` 里包含构建期数据库规范检查（`internal/sqlcheck`）：禁止外键、锁读、命名锁、触发器、存储过程、定时事件；并校验 SQLite 与 MySQL 两套迁移结构一致、MySQL 脚本符合 5.7 约束。
- S3 后端在真实 MinIO 上验证过（`make test-minio` 起本地 MinIO 重放全套测试）；云厂商对象存储需要真实凭证，尚未实测，复核清单见 [docs/S3-COMPAT.md](docs/S3-COMPAT.md)。
- 作业分发默认是数据库轮询（`dispatch.mode=db`，零依赖）；Redis 队列模式（`dispatch.mode=queue`，按能力类分队列、分发器对账、Redis 不可用时降级轮询）已实现并有测试，但尚未在生产 Redis 集群上验证。
- `deploy/` 下的镜像与 compose 编排未在本机实测（构建机没有可用的容器运行时）；配置文件的 YAML 与环境变量展开已校验。
- MinIO 官方镜像已从 Docker Hub 下架，compose 从 quay.io 拉取 MinIO。
- 边缘节点的 HTTPS 需要自行提供证书。
