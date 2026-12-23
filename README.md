# OpenVaaS

[llms.txt](llms.txt) ([raw](https://raw.githubusercontent.com/grootgordon/OpenVaaS/main/llms.txt)) · [Agent 接入指南](docs/api/AGENT-GUIDE.md) · [AGENTS.md](AGENTS.md) · [文档](docs/README.md) · [English](README.en.md)

OpenVaaS 是用 Go 编写的自托管视频点播服务。OpenVOD 管理视频和播放授权，OpenMPS 用 FFmpeg 转码，Edge 校验播放签名并缓存 HLS 清单和分片。

如果只需要给对象存储里的视频转码或截图，可以[单独运行 OpenMPS](docs/api/API-MPS.md)。登记存储桶后，按对象路径提交作业即可，无需重新上传。

## 快速开始

需要 Go 1.26+、Make、FFmpeg 5+ 和 ffprobe。FFmpeg 需要支持 `libx264` 和 `aac` 编码。

```sh
git clone https://github.com/grootgordon/OpenVaaS.git
cd OpenVaaS
make run
```

`make run` 在同一个进程里启动 VOD、MPS 和 Edge。控制台已嵌入可执行文件，SQLite 数据库和媒体文件保存在 `./data`。

打开 [VOD 控制台](http://127.0.0.1:8080/console/)，用本地演示账号登录。上传 MP4 时选择 `standard` 模板组，转码完成后就能在「视频管理」里播放。[MPS 控制台](http://127.0.0.1:8090/console/)可以查看每个作业的进度和错误信息。

> [!WARNING]
> 演示账号的 AK 是 `openvaas-demo`，SK 是 `openvaas-demo-secret`。这组密钥是公开的，请勿把演示服务暴露到公网。

没有现成的 MP4，可以另开一个终端，在仓库根目录运行[演示脚本](scripts/demo.sh)（需要 Python 3）。

```sh
OPENVAAS_ENDPOINT=http://127.0.0.1:8080 make demo
```

脚本会生成并上传一段 6 秒的视频，转码后通过 Edge 读取第一个分片。输出中的 `cache HIT` 表示第二次读取命中了缓存，`unsigned HTTP 403` 表示去掉签名后请求被拒绝。样片会留在视频库里，标题是 `OpenVaaS demo`。

<details>
<summary>用 Docker Compose 运行</summary>

在仓库根目录运行以下命令。它和 `make run` 使用相同的本机端口（8080、8090、8082），两种方式任选一种。

```sh
docker compose -f deploy/quickstart.yaml up --build
```

运行 `docker compose -f deploy/quickstart.yaml down` 停止服务。数据保留在命名卷里。

</details>

<details>
<summary>控制台截图</summary>

[![视频管理](docs/assets/vod-library.png)](docs/assets/vod-library.png)
[![播放预览与各档转码结果](docs/assets/vod-playback.png)](docs/assets/vod-playback.png)

[点播概览](docs/assets/vod-overview.png) · [媒体处理概览](docs/assets/mps-overview.png) · [控制台使用说明](docs/ops/CONSOLE.md)

</details>

## API 和 SDK

同一个动作在两个服务上的参数可能不同。以 `SubmitSnapshotJob` 为例，[VOD](docs/api/API-VOD.md#截图) 用 `VideoId` 指定视频，[MPS](docs/api/API-MPS.md#作业) 则需要存储桶、对象路径和截图配置。

[动作索引](docs/api/API-ACTIONS.md)列出了仓库当前版本的接口。接入已有实例时，以实例提供的动作列表和 OpenAPI 文件为准。下面的命令无需签名，查询 MPS 时将端口改为 `8090`。

```sh
base=http://127.0.0.1:8080
specs=$(mktemp -d)
curl -fsS "$base/api/actions" -o "$specs/actions.json"
curl -fsS "$base/api/openapi.json" -o "$specs/service.openapi.json"
curl -fsS "$base/api/identity.openapi.json" -o "$specs/identity.openapi.json"
ls "$specs"
```

业务请求由后端用 AK/SK 签名。服务端根据密钥确定账号，普通请求省略 `TenantId` 和 `UserId`。后端检查用户权限后，只向浏览器发放短期上传凭证或[播放凭证](docs/api/API-VOD.md#播放)。

仓库包含 [Go](sdk/go)、[Java](sdk/java)、[Python](sdk/python) 和 [TypeScript](sdk/typescript) 的[服务端 SDK](docs/api/SDK.md)。在本地运行 `make run` 后，可以用下面的命令查询视频概览，再上传自己的 `movie.mp4`。

```sh
export OPENVAAS_ENDPOINT=http://127.0.0.1:8080
export OPENVAAS_VOD_ENDPOINT="$OPENVAAS_ENDPOINT"
export OPENVAAS_ACCESS_KEY_ID=openvaas-demo
export OPENVAAS_ACCESS_KEY_SECRET=openvaas-demo-secret
./bin/ovaas GetVodOverview
PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4
```

[上传示例](examples/vod/upload.py)会打印 `VideoId`，等待转码完成，再列出各档视频的分辨率。若等待超时，先用这个 `VideoId` 调用 `ListTranscodeTask` 查看进度，避免重复上传。只做入库和媒体探测时，调用 `CreateUploadVideo` 可省略 `TemplateGroupId`。

## 部署

[![OpenVOD 通过签名 API 调用 OpenMPS。FFmpeg Worker 读写媒体存储，Edge 从存储回源并向播放器提供签名 HLS。](docs/assets/openvaas-architecture.png)](docs/assets/openvaas-architecture.png)

OpenVOD 通过签名 API 向 OpenMPS 提交作业，并校验回调签名。即使回调丢失，OpenVOD 也会定期查询未完成的作业。两个服务各自维护业务表。OpenMPS 将作业状态写入数据库，可选的 Redis 队列只传递作业 ID。

转码积压时可以单独增加 FFmpeg Worker。建议先运行一个 VOD 实例。控制台会话保存在进程内，增加 VOD 副本前需要配置会话保持，并验证后台任务在多实例下的行为。详见[架构设计](docs/design/ARCHITECTURE.md)和[部署指南](docs/ops/DEPLOY.md)。

项目提供 Edge 节点，分发网络、域名和 TLS 由部署方负责。直播、商业 DRM、内容审核和计费不在项目范围内。

- 估算成本时，用实际片源测量各档转码耗时，计入原片和转码文件的存储量、出口流量及运维成本。[性能基线](docs/ops/BENCHMARK.md)记录了单个 Worker 槽位的测试条件和结果。
- 上线前，按[交付清单](docs/ops/VOD-DELIVERY.md)验证账号隔离、密钥轮换、备份恢复和版本回退。日常排障见[运维手册](docs/ops/OPERATIONS.md)。

## 参与开发

开发约定和测试命令见 [AGENTS.md](AGENTS.md)。公开接口从 Go 类型和注册信息生成。修改接口后运行 `make gen`，将契约和 SDK 一起提交。修改控制台或嵌入的契约后，还需运行 `make console`。

[报告问题](https://github.com/grootgordon/OpenVaaS/issues)时请附上版本、复现步骤和脱敏后的 `RequestId`。请勿贴出密钥、上传凭证、签名 URL 或用户视频。

[MIT 许可证](LICENSE) · [SDK 打包与许可说明](docs/api/SDK.md#本地打包)
