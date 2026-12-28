<p align="center">
  <img src="web/console/static/openvaas.svg" width="72" alt="OpenVaaS logo">
</p>

<h1 align="center">OpenVaaS</h1>

<p align="center">
  <strong>云厂商视频点播（VOD）与媒体处理（MPS）服务的开源替代方案</strong><br>
  自托管部署 · FFmpeg 转码 · HLS 播放鉴权 · Agent 友好 API
</p>

<p align="center">
  <a href="go.mod"><img alt="Go 1.26+" src="https://img.shields.io/badge/Go-1.26%2B-008eac?logo=go&amp;logoColor=white"></a>
  <a href="docs/api/API-MPS.md"><img alt="FFmpeg 5+" src="https://img.shields.io/badge/FFmpeg-5%2B-168246?logo=ffmpeg&amp;logoColor=white"></a>
  <a href="web/console/package.json"><img alt="React 19" src="https://img.shields.io/badge/React-19-087ea4?logo=react&amp;logoColor=61dafb"></a>
  <a href="docs/ops/CONSOLE.md#前端开发"><img alt="Ant Design 6" src="https://img.shields.io/badge/Ant%20Design-6-1677ff?logo=antdesign&amp;logoColor=white"></a>
  <a href="docs/openapi/vod.openapi.json"><img alt="OpenAPI 3.0.3" src="https://img.shields.io/badge/OpenAPI-3.0.3-54842f?logo=openapiinitiative&amp;logoColor=white"></a>
  <a href="llms.txt"><img alt="llms.txt" src="https://img.shields.io/badge/llms.txt-ready-0f172a"></a>
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/License-MIT-475569"></a>
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="#从云厂商迁移">下云迁移对照</a> ·
  <a href="#api-和-sdk">API 和 SDK</a> ·
  <a href="#部署">部署</a> ·
  <a href="docs/README.md">文档</a> ·
  <a href="docs/api/AGENT-GUIDE.md">Agent 指南</a> ·
  <a href="llms.txt">llms.txt</a> ·
  <a href="README.md">English</a>
</p>

**OpenVaaS 是用 Go、FFmpeg 和 OpenResty 构建的自托管视频平台。** 你可以在自己的服务器或私有云上搭建视频库。视频只需上传一次，平台就能按模板生成多个清晰度版本。用户获得播放授权后，HLS 播放器可根据网速自动切换画质。已有视频库的团队也可以单独部署 **OpenMPS**，直接处理对象存储中的存量文件，无需重新上传。

**一条命令即可启动三个服务和内嵌控制台。** 在一体化模式下，Go 进程运行 OpenVOD、OpenMPS 和 [Edge 管理模块](docs/design/EDGE.md)。管理模块负责启动和监管 OpenResty 子进程，播放请求由 OpenResty 处理。业务增长后，可以[分开部署各服务](docs/ops/DEPLOY.md)，按转码需求增加 Worker，按播放流量增加 Edge 节点。

| 业务需求 | 从哪里接入 | 怎么用 |
|---|---|---|
| 从上传到播放，管理整个视频库 | [OpenVOD · 视频点播](docs/api/API-VOD.md) | 上传后用 `VideoId` 管理分类和封面、跟踪转码进度、获取签名播放地址。 |
| 处理已有文件，无需重新上传 | [OpenMPS · 媒体处理](docs/api/API-MPS.md) | 登记 S3 兼容存储桶（如 MinIO、Ceph、OSS、S3），用桶名和对象路径提交异步作业，完成转码、截图或添加水印。 |
| 让播放器按权限访问视频，减少重复回源 | [Edge · 边缘分发](docs/api/API-VOD.md#播放) | 播放器直接使用 VOD 返回的地址。Edge 校验签名，缓存 HLS 播放列表和分片。 |

[![OpenVOD 视频库，可按分类和处理状态筛选视频](docs/assets/vod-library.png)](docs/ops/CONSOLE.md#点播工作流)

## 快速开始

### 用 Docker Compose 运行（推荐）

镜像内含 FFmpeg 和 OpenResty。本机安装 Docker 和 Compose 后，运行以下命令。

```sh
git clone https://github.com/grootgordon/OpenVaaS.git
cd OpenVaaS
docker compose -f deploy/quickstart.yaml up --build
```

启动后默认绑定以下本机端口：
- **VOD 控制台与 API**：`http://127.0.0.1:8080/console/`
- **MPS 控制台与 API**：`http://127.0.0.1:8090/console/`
- **Edge 播放节点**：`http://127.0.0.1:8082`

打开 VOD 控制台，用本地演示账号登录。上传 MP4 时选择 `standard` 模板组，转码完成后就能在「视频管理」里播放。MPS 控制台可以查看每个作业的进度和错误信息。

运行 `docker compose -f deploy/quickstart.yaml down` 停止服务，数据保留在命名卷里。

> [!WARNING]
> 演示账号的 AK 是 `openvaas-demo`，SK 是 `openvaas-demo-secret`。这组密钥是公开的，请勿把演示服务暴露到公网。

### 用演示脚本验证完整链路

没有现成的 MP4，可以另开一个终端，在仓库根目录运行[演示脚本](scripts/demo.sh)。即使服务运行在容器里，`make demo` 仍需在本机安装 Make、Go 1.26+、FFmpeg 和 Python 3。

```sh
OPENVAAS_ENDPOINT=http://127.0.0.1:8080 make demo
```

脚本会生成并上传一段 6 秒的视频，转码后通过 Edge 读取第一个分片。输出中的 `cache HIT` 表示第二次读取命中了缓存，`unsigned HTTP 403` 表示去掉签名后请求被拒绝。样片会留在视频库里，标题是 `OpenVaaS demo`。

<details>
<summary>从源码本地运行（不用 Docker）</summary>

需要 Go 1.26+、Make、FFmpeg 5+ 和 ffprobe。FFmpeg 需要支持 `libx264` 和 `aac` 编码。构建 OpenResty 所需的工具和依赖见[本地联调](docs/ops/DEPLOY.md#本地联调)。源码运行和 Docker Compose 使用相同的本机端口（8080、8090、8082），两种方式任选一种。

```sh
make openresty   # 只需一次：把 OpenResty 构建到 ./bin/openresty，约 5 分钟
make run
```

`make run` 会自动启动 OpenResty。SQLite 数据库和媒体文件保存在 `./data`。

</details>

<details>
<summary>更多控制台截图</summary>

[![播放预览与各档转码结果](docs/assets/vod-playback.png)](docs/assets/vod-playback.png)

[点播概览](docs/assets/vod-overview.png) · [媒体处理概览](docs/assets/mps-overview.png) · [控制台使用说明](docs/ops/CONSOLE.md)

</details>

### Agent 请先读这里

把下面的提示词复制给 Cursor、Claude Code、Codex 或其他 AI 助手，即可了解完整流程和本地演示方式：

```markdown
Read the OpenVaaS llms.txt and the integration guide linked from it.
In my language, explain when to use OpenVOD with a VideoId and when
to use OpenMPS directly with a bucket and object path. Then show me
how to run the local demo from upload to signed playback through Edge.

https://raw.githubusercontent.com/grootgordon/OpenVaaS/main/llms.txt
```

## 从云厂商迁移

自托管让你决定视频存在哪里、在哪里处理、谁能观看。相应的基础设施、出口流量和运维成本也由你承担。项目提供 [Edge 节点软件](docs/design/EDGE.md)。分发网络、域名和 TLS 由部署方负责。

| 常见云端概念（阿里云 / 腾讯云 / AWS） | OpenVaaS 对应 |
|---|---|
| 视频点播库 / `MediaId` / `FileId` | `OpenVOD` / `VideoId` |
| 转码模板组 / MediaConvert Preset | `TemplateGroupId`（如 `standard`） |
| 异步媒体处理作业（转码 / 截图 / 水印） | `OpenMPS`（`Submit*Job` + 桶名与对象路径） |
| 回调通知 / EventBridge / MNS | 签名回调 + 失败重试 + 主动轮询 |
| 私有播放鉴权 + CDN 缓存 | `Edge` 校验签名，缓存 HLS 播放列表和分片 |

迁移前请对照[接口清单](docs/api/API-ACTIONS.md)和服务文档核对现有调用、参数和回调格式。

**能力边界（非目标）：** 直播、商业 DRM、内容审核和计费不在项目范围内。

## API 和 SDK

平台按账号隔离资源。业务请求由后端用 AK/SK 签名。服务端根据密钥确定账号，普通请求省略 `TenantId` 和 `UserId`。后端检查用户权限后，只向浏览器发放短期上传凭证或[播放凭证](docs/api/API-VOD.md#播放)。

仓库包含 [Go](sdk/go)、[Java](sdk/java)、[Python](sdk/python) 和 [TypeScript](sdk/typescript) 的[服务端 SDK](docs/api/SDK.md)。本地启动后，可以用下面的命令查询视频概览，再上传自己的 `movie.mp4`：

```sh
export OPENVAAS_ENDPOINT=http://127.0.0.1:8080
export OPENVAAS_VOD_ENDPOINT="$OPENVAAS_ENDPOINT"
export OPENVAAS_ACCESS_KEY_ID=openvaas-demo
export OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret

./bin/ovaas GetVodOverview
PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4
```

[上传示例](examples/vod/upload.py)会打印 `VideoId`，等待转码完成，再列出各档视频的分辨率。若等待超时，先用这个 `VideoId` 调用 `ListTranscodeTask` 查看进度，避免重复上传。只做入库和媒体探测时，调用 `CreateUploadVideo` 可省略 `TemplateGroupId`。

### Agent 接入

- **完整上下文**：[llms.txt](llms.txt)（[纯文本](https://raw.githubusercontent.com/grootgordon/OpenVaaS/main/llms.txt)）与[接入指南](docs/api/AGENT-GUIDE.md)
- **开发约定**：修改仓库代码前请阅读 [AGENTS.md](AGENTS.md)
- **服务边界提示**：同一个动作在两个服务上的参数可能不同。以 `SubmitSnapshotJob` 为例，[VOD](docs/api/API-VOD.md#截图) 用 `VideoId` 指定视频，[MPS](docs/api/API-MPS.md#作业) 则需要存储桶、对象路径和截图配置。

[动作索引](docs/api/API-ACTIONS.md)列出了仓库当前版本的接口。接入已有实例时，以实例提供的动作列表和 OpenAPI 文件为准。以下命令无需签名，查询 MPS 时将端口改为 `8090`：

```sh
base=http://127.0.0.1:8080
specs=$(mktemp -d)
curl -fsS "$base/api/actions" -o "$specs/actions.json"
curl -fsS "$base/api/openapi.json" -o "$specs/service.openapi.json"
curl -fsS "$base/api/identity.openapi.json" -o "$specs/identity.openapi.json"
ls "$specs"
```

## 部署

[![OpenVOD 通过签名 API 调用 OpenMPS。FFmpeg Worker 读写媒体存储，Edge 从存储回源并向播放器提供签名 HLS。](docs/assets/openvaas-architecture.png)](docs/assets/openvaas-architecture.png)

OpenVOD 通过签名 API 向 OpenMPS 提交异步作业，并校验回调签名。OpenMPS 会重试投递失败的通知，OpenVOD 也会定期查询未完成的作业。两个服务各自维护业务表。OpenMPS 将作业状态写入数据库，可选的 Redis 队列只传递作业 ID。

- **横向扩展**：转码积压时可以单独增加 FFmpeg Worker。Edge 节点按播放流量增加实例，每个节点的 `node_id` 必须唯一，刷新与用量按节点记录。建议先运行一个 VOD 实例。控制台会话保存在进程内，增加 VOD 副本前需要配置会话保持，并验证后台任务在多实例下的行为。详见[架构设计](docs/design/ARCHITECTURE.md)和[部署指南](docs/ops/DEPLOY.md)。
- **安全播放**：支持 [HLS AES-128 加密](docs/api/API-VOD.md#转码)和签名播放 URL。
- **成本与压测**：估算成本时，用实际片源测量各档转码耗时，计入原片和转码文件的存储量、出口流量及运维成本。[转码性能基线](docs/ops/BENCHMARK.md)记录了单个 Worker 槽位的测试条件和结果，[边缘性能基线](docs/ops/EDGE-BENCHMARK.md)记录了播放数据面的结果。
- **上线前检查**：按[交付清单](docs/ops/VOD-DELIVERY.md)验证账号隔离、密钥轮换、备份恢复和版本回退。日常排障见[运维手册](docs/ops/OPERATIONS.md)。

## 参与开发

开发约定和测试命令见 [AGENTS.md](AGENTS.md)。公开接口从 Go 类型和注册信息生成。修改接口后运行 `make gen`，将契约和 SDK 一起提交。修改控制台或嵌入的契约后，还需运行 `make console`。

[报告问题](https://github.com/grootgordon/OpenVaaS/issues)时请附上版本、复现步骤和脱敏后的 `RequestId`。请勿贴出密钥、上传凭证、签名 URL 或用户视频。

[MIT 许可证](LICENSE) · [SDK 打包与许可说明](docs/api/SDK.md#本地打包)