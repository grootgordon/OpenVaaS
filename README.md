# <img src="web/console/static/openvaas.svg" width="36" alt=""> OpenVaaS

[English](README.en.md) · [快速开始](#快速开始) · [应用接入](#接入你的应用) · [Agent 指南](#给-agent-的入口) · [选型与上线](#选型与上线) · [文档中心](docs/README.md)

[![MIT License](https://img.shields.io/badge/license-MIT-2563eb.svg)](LICENSE)
[![Go 1.26+](https://img.shields.io/badge/Go-1.26%2B-00add8.svg)](go.mod)
[![OpenAPI 3.0.3](https://img.shields.io/badge/OpenAPI-3.0.3-16865c.svg)](docs/openapi/vod.openapi.json)
[![Go, Java, Python, TypeScript SDKs](https://img.shields.io/badge/SDK-Go%20%7C%20Java%20%7C%20Python%20%7C%20TypeScript-475569.svg)](docs/api/SDK.md)

**OpenVaaS 是用 Go 编写的自托管视频点播平台。** 上传 MP4 后，你可以通过 `VideoId` 管理视频，按需生成多档清晰度的 HLS 视频流，再向获准观看的用户发放短期播放凭证。视频保存在你的存储里，FFmpeg 跑在你的机器上。

[![OpenVaaS 架构。业务后端通过 OpenVOD 管理上传，OpenMPS 接收签名请求或独立作业，Worker 读写媒体存储，播放器通过 Edge 访问签名 HLS。](docs/assets/openvaas-architecture.png)](docs/assets/openvaas-architecture.png)

- **搭建视频库**，从 [OpenVOD](docs/api/API-VOD.md) 开始。支持分片续传、URL 拉取、分类、封面、转码和播放授权。
- **处理已有文件**，可单独部署 [OpenMPS](docs/api/API-MPS.md)。直接对已登记桶中的对象做转码、截图、水印或工作流处理，无需重新上传。
- **分发视频**，用 [OpenVaaS Edge](docs/api/API-VOD.md#cdn-域名) 校验 HLS 清单和分片的签名，支持缓存、刷新、预热和 Range 请求。

## 快速开始

本机需要 Go 1.26+、Make、FFmpeg 5+（含 `ffprobe`、`libx264` 和 `aac`）。控制台已嵌入程序，SQLite 数据库和媒体文件默认保存在 `./data`。

在**终端一**启动服务，保持运行。

```sh
git clone https://github.com/grootgordon/OpenVaaS.git
cd OpenVaaS
make run
```

在**终端二**进入同一仓库根目录并运行演示（需要 Python 3）。每次运行都会在目标账号中保留一条 6 秒样片。

```sh
OPENVAAS_ENDPOINT=http://127.0.0.1:8080 make demo
```

看到 `task: success`、`cache HIT` 和 `unsigned HTTP 403` 就表示验证通过。脚本检查了 HLS 主清单、子清单和首个分片，确认重复请求命中缓存，去掉签名后请求被拒绝。

<details>
<summary>只想用浏览器体验？用 Docker Compose 启动单容器</summary>

在仓库根目录执行以下命令，替代 `make run`。服务绑定本机端口 8080、8090 和 8082，数据保存在命名卷中。

```sh
docker compose -f deploy/quickstart.yaml up --build
```

启动后按下方步骤上传自己的 MP4。停止并移除容器可运行 `docker compose -f deploy/quickstart.yaml down`，默认保留数据卷。

</details>

> [!WARNING]
> 本机演示 AK 为 `openvaas-demo`，SK 为 `openvaas-demo-secret`。密钥已公开，请勿将演示环境暴露到公网。正式部署前按[交付清单](docs/ops/VOD-DELIVERY.md)配置独立账号和密钥。

### 控制台

用演示账号登录 [VOD 控制台](http://127.0.0.1:8080/console/)。在「视频管理」中打开 **OpenVaaS demo**，切换自动码率或单档清晰度。也可以点击「上传视频」，选择 MP4 和 `standard` 模板组，在 [MPS 控制台](http://127.0.0.1:8090/console/) 查看处理进度。

| [媒资库](docs/ops/CONSOLE.md#点播工作流) | [播放预览](docs/api/API-VOD.md#播放) |
|:---:|:---:|
| [![按分类和状态筛选视频](docs/assets/vod-library.png)](docs/assets/vod-library.png) | [![查看封面、截图和各档清晰度](docs/assets/vod-playback.png)](docs/assets/vod-playback.png) |

[点播概览截图](docs/assets/vod-overview.png) · [媒体处理截图](docs/assets/mps-overview.png) · [控制台使用指南](docs/ops/CONSOLE.md)

## 接入你的应用

业务后端使用 AK/SK 签名。服务端从签名密钥识别账号，普通请求省略 `TenantId` 和 `UserId`。浏览器只接收短期上传或播放凭证。播放前由业务后端判断观看权限。

在本机演示环境中先查询视频概览，再用自己的 `movie.mp4` 运行 [Python 上传示例](examples/vod/upload.py)。

```sh
export OPENVAAS_ENDPOINT=http://127.0.0.1:8080
export OPENVAAS_VOD_ENDPOINT="$OPENVAAS_ENDPOINT"
export OPENVAAS_ACCESS_KEY_ID=openvaas-demo
export OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret
./bin/ovaas GetVodOverview
PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4
```

示例查找当前账号的默认模板组，调用 `CreateUploadVideo` 取得 `VideoId` 并上传文件，再用 `ListTranscodeTask` 等待转码，最后通过 `GetPlayInfo` 列出清晰度和尺寸。只需入库和探测时，创建上传凭证可省略 `TemplateGroupId`。详见[上传与续传](docs/api/API-VOD.md#上传)和[播放授权](docs/api/API-VOD.md#playauth-与播放器)。

[服务端 SDK 指南](docs/api/SDK.md)提供 [Go](sdk/go)、[Java](sdk/java)、[Python](sdk/python) 和 [TypeScript](sdk/typescript) 示例、错误处理与回调验签方法。运行 `make sdk-build` 可在 `bin/sdk/` 生成安装包。

### 给 Agent 的入口

[llms.txt](llms.txt) 汇总文档和契约。[Agent Guide](docs/api/AGENT-GUIDE.md) 说明权限、调用顺序和超时恢复。[动作索引](docs/api/API-ACTIONS.md) 可按名称搜索。修改仓库前参阅 [AGENTS.md](AGENTS.md)。

| 任务 | API 与首次查询 | 离线契约 |
|---|---|---|
| 按 `VideoId` 管理视频 | [VOD](docs/api/API-VOD-REFERENCE.md) · `GetVodOverview` | [VOD OpenAPI](docs/openapi/vod.openapi.json) |
| 处理桶中已有对象 | [MPS](docs/api/API-MPS-REFERENCE.md) · `ListBuckets` | [MPS OpenAPI](docs/openapi/mps.openapi.json) |
| 管理自己的密钥 | [Identity](docs/api/API-Identity-REFERENCE.md) · `ListAccessKeys` | [Identity OpenAPI](docs/openapi/identity.openapi.json) |
| 经授权管理业务账号 | [Admin](docs/api/API-Admin-REFERENCE.md) · `ListUsers` | [Admin OpenAPI](docs/openapi/admin.openapi.json) |

遇到同名动作时，按输入资源选择服务。例如 `SubmitSnapshotJob` 在 VOD 中接收 `VideoId`，在 MPS 中接收桶内对象和截图配置。

以部署实例的动作和契约为准。以下请求无需密钥，契约保存到临时目录。默认查询 VOD，查询 MPS 时将端口改为 `8090`。

```sh
base=http://127.0.0.1:8080
specs=$(mktemp -d)
curl -fsS "$base/healthz"
curl -fsS "$base/api/actions"
curl -fsS "$base/api/openapi.json" -o "$specs/service.openapi.json"
curl -fsS "$base/api/identity.openapi.json" -o "$specs/identity.openapi.json"
```

业务查询优先使用 `readonly` 密钥。SDK 默认发送 [V1 签名表单](docs/api/API-MPS.md#协议与签名)到 `POST /`。写请求超时后先查询资源状态，避免重复提交。

## 选型与上线

适合课程平台、企业视频库和需要自行控制媒体存储与播放权限的点播业务。从阿里云、腾讯云或百度智能云的点播服务迁移时，需要适配 API、鉴权和播放域名。项目提供可部署的边缘节点，全球 CDN 网络、直播、商业 DRM、内容审核和计费出账需要另行配套。

| 决策问题 | 试点时如何验证 |
|---|---|
| 不同业务能否安全共用平台？ | 用两个账号验证私有桶隔离、跨账号拒绝、只读限制、密钥轮换和停用。核对[验收记录](docs/ops/VOD-DELIVERY.md#验收记录)。 |
| 自建要承担哪些成本？ | 用代表性片源测算各档转码工时、源文件与产物存储量、缓存命中率和出口带宽，另计运维人力。[单 Worker 基线](docs/ops/BENCHMARK.md)只反映所列环境。 |
| 出现故障能否恢复？ | 在目标环境演练数据库、对象、主密钥和配置的配套恢复，验证旧视频播放和新增上传。参阅[升级与回退](docs/ops/VOD-DELIVERY.md#升级和回退)。 |

### 架构与部署

本地可单进程运行。分服务部署时，OpenVOD 通过签名 OpenAPI 提交作业，验证 OpenMPS 回调，回调丢失时主动查询状态。两者各自维护业务表。作业状态保存在数据库，Redis 队列只传作业 ID，FFmpeg Worker 可独立扩容。

建议从单个 VOD 实例开始。扩展到多实例前，验证会话保持和后台任务并发。对外开放前，在真实域名、HTTPS 和网络环境下完成压测、告警和回退演练。

[架构设计](docs/design/ARCHITECTURE.md) · [部署拓扑](docs/ops/DEPLOY.md) · [S3 兼容性](docs/ops/S3-COMPAT.md) · [运维手册](docs/ops/OPERATIONS.md) · [待验证事项](TODO.md)

## 参与开发

从[开发规则](AGENTS.md)、[需求与验收](docs/requirements/README.md)和[架构决策](docs/adr/README.md)开始。修改公开契约后运行 `make gen`，修改控制台或嵌入契约后运行 `make console`。提交前运行 `make test`、`make vet`、`make docs-check`，SDK 改动另跑 `make sdk-smoke`。

通过 [Issues](https://github.com/grootgordon/OpenVaaS/issues) 提交复现步骤和脱敏后的 `RequestId`。请勿粘贴密钥、上传凭证、签名 URL 或原始用户媒体。

[项目许可证 MIT](LICENSE) · [SDK 打包与许可说明](docs/api/SDK.md#本地打包)
