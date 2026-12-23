<p align="center">
  <img src="web/console/static/openvaas.svg" width="72" alt="OpenVaaS">
</p>

<h1 align="center">OpenVaaS</h1>

<p align="center">
  <strong>把视频点播、媒体处理和播放分发部署到自己的基础设施上。</strong><br>
  Self-hosted video on demand · FFmpeg processing · Signed HLS delivery
</p>

<p align="center">
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/license-MIT-2563eb.svg"></a>
  <a href="go.mod"><img alt="Go 1.26+" src="https://img.shields.io/badge/Go-1.26%2B-00add8.svg"></a>
  <a href="docs/openapi/vod.openapi.json"><img alt="OpenAPI 3.0.3" src="https://img.shields.io/badge/OpenAPI-3.0.3-16865c.svg"></a>
  <a href="docs/api/SDK.md"><img alt="Go, Java, Python and TypeScript SDKs" src="https://img.shields.io/badge/SDK-Go%20%7C%20Java%20%7C%20Python%20%7C%20TypeScript-475569.svg"></a>
</p>

<p align="center">
  简体中文 · <a href="README.en.md">English</a> · <a href="#快速开始">快速开始</a> · <a href="docs/README.md">文档</a> · <a href="docs/api/AGENT-GUIDE.md">Agent Guide</a> · <a href="docs/ops/VOD-DELIVERY.md">交付清单</a>
</p>

**OpenVaaS** 是用 Go 编写的开源视频云。上传一个 MP4，拿到 `VideoId`，就能在控制台管理封面、查看转码进度、切换清晰度播放，也能把整条流程接进自己的产品。

如果你在寻找阿里云视频点播、腾讯云点播或百度智能云视频点播的**自托管开源替代方案**，可以从这里开始。视频留在自己的对象存储里，转码跑在自己的机器上，应用决定谁能拿到播放凭证。

[![OpenVOD 控制台，查看最近上传的视频、转码结果、存储和配额](docs/assets/vod-overview.png)](docs/ops/CONSOLE.md)

## 快速开始

本机需要 Go 1.26+、Make 和包含 `ffprobe`、`libx264`、`aac` 的 FFmpeg 5+。控制台已嵌入二进制，首次运行使用 SQLite 和本地文件系统。

```sh
git clone https://github.com/grootgordon/OpenVaaS.git
cd OpenVaaS
make run
```

1. 打开 [VOD 控制台](http://127.0.0.1:8080/console/)，用本地演示 AK `openvaas-demo` 和 SK `openvaas-demo-secret` 登录。
2. 点击 **上传视频**，选择 MP4 和 `standard` 模板组，可勾选「上传后截取首帧作为封面」。
3. 在 **视频管理** 中打开视频，等待转码完成，选择自动、HD、SD 或 LD 播放。[MPS 控制台](http://127.0.0.1:8090/console/)可查看每个处理作业的进度。

没有现成的视频文件时，在第二个终端运行 `make demo`。它用 FFmpeg 生成 6 秒样片，通过 CLI 上传，验证多码率 HLS、第一段视频、缓存命中和未签名请求返回 `403`。需要 Python 3，样片会保留在视频库中。

<details>
<summary>用 Docker Compose 启动本地体验环境</summary>

```sh
docker compose -f deploy/quickstart.yaml up --build
```

单容器映射本机的 8080、8090、8082 端口，数据保存在命名卷中。使用上面的演示账号登录。停止时执行 `docker compose -f deploy/quickstart.yaml down`。

</details>

> [!IMPORTANT]
> 演示密钥公开，仅供本机体验。新建的一体化环境使用 `play-1001.localhost:8082`，浏览器可直接访问。升级保留原有域名。接入真实业务前请完成[账号、域名、HTTPS、网络和备份检查](docs/ops/VOD-DELIVERY.md)。

## 控制台

| 媒资库 | 视频详情与多码率预览 |
|:---:|:---:|
| [![视频管理，按分类和状态筛选卡片或列表](docs/assets/vod-library.png)](docs/assets/vod-library.png) | [![播放预览，查看源文件、截图、封面和各路转码](docs/assets/vod-playback.png)](docs/assets/vod-playback.png) |

| 工作场景 | 可用能力 |
|---|---|
| 业务系统接入 | AK/SK 签名、账号隔离、只读密钥、密钥轮换、操作审计、签名回调与失败重投 |
| 运营管理媒资 | 单文件上传、分片断点续传、URL 拉取、图片和附件、分类、标签、封面、搜索、播放预览 |
| 视频处理 | 多档 HLS 和 MP4、截图与雪碧图、水印、HLS AES-128、媒体信息、模板组、FFmpeg Worker |
| 播放与分发 | 短期 PlayAuth、URL 鉴权、Referer、Range、HLS 子资源签名、缓存刷新和预热、用量统计 |
| 独立处理已有文件 | 单独部署 [OpenMPS](docs/api/API-MPS.md)，对已登记存储桶中的文件提交作业，配置管道、工作流和通知 |

<details>
<summary>展开查看 OpenMPS 控制台</summary>

[![OpenMPS 控制台，查看任务趋势和计算节点](docs/assets/mps-overview.png)](docs/ops/CONSOLE.md)

</details>

## 接入你的应用

同一账号的密钥可以访问 VOD 和 MPS。服务端从签名密钥确定账号，普通请求无需传 `TenantId` 或 `UserId`。应用后端保存 AK/SK，浏览器只接收短期上传或播放凭证。

```sh
# 仅针对上面的本地演示实例
export OPENVAAS_ACCESS_KEY_ID=openvaas-demo
export OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret
./bin/ovaas GetVodOverview
./bin/ovaas ListVideos --PageSize 5
PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4
```

[完整 Python 示例](examples/vod/upload.py)会查找默认模板组、上传文件、等待转码并查询播放信息。只想先入库时可以省略模板组。

```python
from pathlib import Path
from openvaas import VodClient, upload_file

vod = VodClient()
source = Path("movie.mp4")
ticket = vod.create_upload_video(file_name=source.name, file_size=source.stat().st_size)
upload_file(ticket, source)
video = vod.get_video_info(video_id=ticket["VideoId"])["Video"]
print(video["VideoId"], video["Status"])
```

**服务端 SDK** 同步生成 [Go](sdk/go) · [Java](sdk/java) · [Python](sdk/python) · [TypeScript](sdk/typescript)。运行 `make sdk-build` 可在 `bin/sdk/` 生成 Go 模块压缩包、Java JAR、Python wheel 和 npm 包。[接入指南](docs/api/SDK.md)包含四种语言的上传方法、错误处理、密钥管理和回调验签。

| 需要做什么 | 接口参考 | OpenAPI 3.0.3 |
|---|---|---|
| 上传、管理、转码和播放 | [VOD 的 65 个动作](docs/api/API-VOD-REFERENCE.md) | [vod.openapi.json](docs/openapi/vod.openapi.json) |
| 独立处理媒体 | [MPS 的 52 个公开动作](docs/api/API-MPS-REFERENCE.md) | [mps.openapi.json](docs/openapi/mps.openapi.json) |
| 管理自己的密钥 | [Identity](docs/api/API-Identity-REFERENCE.md) | [identity.openapi.json](docs/openapi/identity.openapi.json) |
| 开通业务账号与管理密钥 | [Admin](docs/api/API-Admin-REFERENCE.md) | [admin.openapi.json](docs/openapi/admin.openapi.json) |

### 给 Agent 的入口

先读 [llms.txt](llms.txt) 和 [Agent Guide](docs/api/AGENT-GUIDE.md)。对接运行中的服务时，先获取动作目录、权限和实际部署的契约。下面三条请求均无需密钥。

```sh
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/api/actions
curl -fsS http://127.0.0.1:8080/api/openapi.json -o /tmp/openvaas-vod.openapi.json
```

业务调用使用 V1 签名表单。SDK 默认请求 `POST /`，也可使用与 `Action` 同名的 POST 路径，两者签名中的规范路径均为 `/`。详见[签名与错误格式](docs/api/API-MPS.md#协议与签名)。

## 架构与部署

```mermaid
flowchart LR
  App[业务后端] -->|AK/SK| VOD[OpenVOD]
  App -->|独立作业| MPS[OpenMPS]
  VOD -->|签名 OpenAPI| MPS
  MPS -.->|签名回调| VOD
  MPS -->|作业 ID| Workers[FFmpeg Workers]
  VOD -->|上传| Storage[(本地或 S3 存储)]
  Workers -->|转码与截图| Storage
  Player[播放器] -->|短期签名| Edge[OpenVaaS Edge]
  Edge -->|回源| Storage
```

一体化进程适合本机开发。分服务部署时，VOD 只通过签名 OpenAPI 调用 MPS，回调丢失时主动查询任务状态。Worker 可以独立扩容。任务状态保存在数据库，Redis 队列只传递作业 ID。

- [部署指南](docs/ops/DEPLOY.md)涵盖 MySQL、SQLite、MinIO、Redis 和容器拓扑。[架构设计](docs/design/ARCHITECTURE.md)列出服务边界和数据流。
- [交付清单](docs/ops/VOD-DELIVERY.md)涵盖内部试用、外部接入、租户验收、升级与回滚。[运维手册](docs/ops/OPERATIONS.md)列出排障步骤。
- [存储兼容性](docs/ops/S3-COMPAT.md)与[性能基线](docs/ops/BENCHMARK.md)说明测试条件。上线前请用自己的视频、机器和网络验证。

**适用边界** 适合课程、企业视频库、内容平台和私有化点播。迁移时需要适配接口、鉴权和域名。项目提供可部署的边缘节点，全球 CDN 网络、直播、商业 DRM、内容审核和计费出账需自行配套。

## 参与开发

从 [AGENTS.md](AGENTS.md)、[需求与验收](docs/requirements/README.md)和[架构决策](docs/adr/README.md)开始。修改公开契约运行 `make gen`，修改控制台或嵌入契约后运行 `make console`。提交前运行 `make test`、`make vet`、`make docs-check`，SDK 改动另跑 `make sdk-smoke`。

欢迎通过 [Issues](https://github.com/grootgordon/OpenVaaS/issues) 提交复现步骤和脱敏后的 RequestId。请勿粘贴密钥、上传凭证、签名 URL 或原始用户媒体。

[项目许可证 MIT](LICENSE) · [SDK 打包与许可说明](docs/api/SDK.md#本地打包)
