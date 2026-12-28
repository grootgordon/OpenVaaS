# OpenVaaS 服务端 SDK

四种语言都提供 VOD、MPS、Identity 和 Admin 客户端。SDK 处理表单编码、签名、错误、重试和回调验签。上传助手使用一次性票据传输实际文件。客户端源代码随仓库交付，接入时固定到已验证的提交或版本。

| 用途 | 客户端 | 版本与参考 |
|---|---|---|
| 视频上传、媒资、转码、截图、播放、域名、用量和回调 | `VodClient`，Go 使用 `VODClient` | [2017-03-21](API-VOD-REFERENCE.md) · [OpenAPI](../openapi/vod.openapi.json) |
| 独立处理存储桶中的媒体 | `MpsClient`，Go 使用 `NewMPSClient` | [2014-06-18](API-MPS-REFERENCE.md) · [OpenAPI](../openapi/mps.openapi.json) |
| 管理当前账号密钥 | `IdentityClient` | [2015-05-01](API-Identity-REFERENCE.md) · [OpenAPI](../openapi/identity.openapi.json) |
| 管理账号和指定用户的密钥 | `AdminClient` | [2015-05-01](API-Admin-REFERENCE.md) · [OpenAPI](../openapi/admin.openapi.json) |

## 本地打包

在仓库根目录运行 `make sdk-build`。构建机需要 Go、JDK 11+、Python 3 和 pip、Node.js 与 npm，首次构建需要获取构建依赖。脚本在临时目录构建并重新加载四个包，校验成功后复制到 `bin/sdk/`。在 `bin/sdk/` 运行 `shasum -a 256 -c SHA256SUMS` 或 `sha256sum -c SHA256SUMS` 核对文件。交付时附带本次 Git 提交号和校验清单。

仓库根目录附有 [MIT 许可证](../../LICENSE)。TypeScript 包原有 [package.json](../../sdk/typescript/package.json) 声明 `Apache-2.0`，对外发布前由维护者确认各包的许可信息和随附文件。构建过程不发布到公共包仓库。

| 交付文件 | 接入方式 |
|---|---|
| `openvaas-go.tar.gz` | 解包后在消费项目中使用 `go mod edit -replace=github.com/grootgordon/OpenVaaS/sdk/go=./go`，导入后运行 `go mod tidy` |
| `openvaas-java.jar` | 加入编译和运行时 classpath |
| `openvaas-*.whl` | 在业务虚拟环境运行 `python3 -m pip install ./openvaas-*.whl` |
| `openvaas-sdk-*.tgz` | 在业务项目运行 `npm install ./openvaas-sdk-*.tgz`，从 `@openvaas/sdk` 导入 JavaScript 和类型声明 |

## 凭证与端点

| 环境变量 | 含义 |
|---|---|
| `OPENVAAS_ACCESS_KEY_ID` 和 `OPENVAAS_ACCESS_KEY_SECRET` | 业务后端从密钥管理系统注入的凭证 |
| `OPENVAAS_MPS_ENDPOINT` | 默认 `http://127.0.0.1:8090` |
| `OPENVAAS_VOD_ENDPOINT` | 默认 `http://127.0.0.1:8080` |

普通调用省略 `TenantId` 和 `UserId`。同一身份库下的账号可以同时访问两个服务，业务资源归属随账号保持稳定。Identity 与 Admin 默认使用 MPS 端点。要改用 VOD，可在 Go 配置 `Endpoint`、Java 构造函数首参、Python `endpoint` 或 TypeScript `vodEndpoint` 显式指定。

下面的例子从可信服务端上传 `movie.mp4` 并返回 `VideoId`。如需自动转码，先用 `ListTranscodeTemplateGroups` 查本账号的 `TranscodeTemplateGroupId`，在 `CreateUploadVideo` 中传入 `TemplateGroupId`。上传成功后，按 `VideoId` 调用 `ListTranscodeTask`，转码成功后调用 `GetPlayInfo`。参考[完整示例](../../examples/vod/upload.py)和[上传协议](API-VOD.md#流程)。

## Go

[独立模块](../../sdk/go)使用 `github.com/grootgordon/OpenVaaS/sdk/go` 包。可在该目录执行 `go test ./...`。以下函数使用 `context`、`os` 和 `openvaas` 包。

```go
func upload(ctx context.Context, path string) (string, error) {
    file, err := os.Open(path)
    if err != nil { return "", err }
    defer file.Close()
    info, err := file.Stat()
    if err != nil { return "", err }

    vod := openvaas.NewVODClient(openvaas.Config{})
    ticket, err := vod.CreateUploadVideo(ctx, &openvaas.CreateUploadVideoRequest{
        FileName: info.Name(), FileSize: info.Size(),
    })
    if err != nil { return "", err }
    _, err = vod.Upload(ctx, ticket.UploadAddress, ticket.UploadAuth, file, info.Size())
    return ticket.VideoId, err
}
```

[Go 冒烟程序](../../sdk/go/cmd/smoke/main.go)还演示 `NewIdentityClient`、`NewAdminClient`、`NewMPSClient`、`WaitJob` 和 `VerifyCallback`。同名的 MPS、VOD 或管理员结构体在 Go 包内有独立名称，以生成的方法签名为准。

## Java

[Java 源码](../../sdk/java/src/main/java/com/openvaas)仅依赖 JDK 11+。在 `sdk/java` 下运行 `javac -d out $(find src -name '*.java')`。

```java
import com.openvaas.core.Upload;
import com.openvaas.vod.CreateUploadVideoRequest;
import com.openvaas.vod.VodClient;
import java.nio.file.Path;

class UploadVideo {
    static String upload(Path file) throws Exception {
        var vod = new VodClient();
        var ticket = vod.createUploadVideo(
            new CreateUploadVideoRequest().fileName(file.getFileName().toString()));
        Upload.putFile(ticket.UploadAddress, ticket.UploadAuth, file);
        return ticket.VideoId;
    }
}
```

独立媒体处理使用 `com.openvaas.mps.MpsClient`。回调验签使用 `OpenVaaSClient.verifyCallback(headers, body, secret)`。完整用法见 [Java 冒烟程序](../../sdk/java/src/main/java/com/openvaas/smoke/Smoke.java)。

## Python

[Python 包](../../sdk/python)需要 Python 3.8+，使用标准库。可在仓库根目录运行 `PYTHONPATH=sdk/python python3 examples/vod/upload.py ./movie.mp4`，或在项目虚拟环境中 `python3 -m pip install ./sdk/python`。

```python
from openvaas import VodClient, upload_file

vod = VodClient()
ticket = vod.create_upload_video(file_name="movie.mp4")
upload_file(ticket, "movie.mp4")
video = vod.get_video_info(video_id=ticket["VideoId"])["Video"]
```

方法参数使用 snake_case，嵌套对象和响应保留 OpenAPI 字段名。对于已在 MPS 登记的桶和已有文件，可以直接提交探测作业。

```python
from openvaas import MpsClient

mps = MpsClient()
result = mps.submit_media_info_job(input={"Bucket": "media", "Object": "src/movie.mp4"})
job = mps.wait_job(result["Job"]["JobId"])
```

## TypeScript / Node.js

在可信后端使用 [TypeScript 源码](../../sdk/typescript/src/index.ts)。下例使用支持 `openAsBlob` 和 TypeScript 类型剥离的 Node.js 22.6+，从 `sdk/typescript` 目录运行。请勿把长期密钥打包进前端。

```ts
import { openAsBlob } from 'node:fs'
import { VodClient, uploadFile } from './src/index.ts'

const vod = new VodClient()
const ticket = await vod.createUploadVideo({ FileName: 'movie.mp4' })
await uploadFile(ticket, await openAsBlob('movie.mp4'))
const video = await vod.getVideoInfo({ VideoId: ticket.VideoId })
```

[TypeScript 冒烟程序](../../sdk/typescript/smoke.ts)还验证签名回调和只读密钥。浏览器端上传仅需业务后端签发的短期票据。

## 管理访问密钥

| 操作 | 客户端 | 说明 |
|---|---|---|
| 首次开通 | `AdminClient.createUser` | 管理员创建普通用户。检查 `ProvisioningWarning`，安全保存一次性返回的初始密钥。 |
| 签发新密钥 | `IdentityClient.createAccessKey` | 可选 `Name`，`Scope` 取 `readonly` 或 `full`。只读密钥不能签发新密钥。 |
| 盘点 | `listAccessKeys` | 响应不返回 SK。管理员使用 Admin 客户端并传目标 `UserId`。 |
| 停用或恢复 | `updateAccessKey` | `TargetAccessKeyId` 选择被操作的密钥，`Status` 取 `Disabled` 或 `Active`。 |
| 删除 | `deleteAccessKey` | 先确认应用已切换，再删除停用的旧密钥。 |

```ts
import { IdentityClient } from './src/index.ts'

const identity = new IdentityClient({ vodEndpoint: process.env.OPENVAAS_VOD_ENDPOINT })
const created = await identity.createAccessKey({ Name: 'metrics', Scope: 'readonly' })
// Store created.AccessKey.AccessKeySecret in the application's secret manager.
const keys = await identity.listAccessKeys({})
```

签名使用 `AccessKeyId`，被操作的密钥使用 `TargetAccessKeyId`。密钥停用后，原控制台会话的下一次请求也会被拒绝。`DescribeVodPlayerAccessKey` 会返回签名密钥，仅限完整权限。只读查询仍可能包含临时播放地址，请勿直接记录整个响应。

## 约定

- 四种语言的文件助手使用单次上传。需要断点续传时，按[分片协议](API-VOD.md#中断后续传)发送各片。`RefreshUploadVideo` 返回的 `UploadedParts` 可用于核对分片编号、长度和 SHA-256。
- 对象和数组可编码为 JSON 字符串，声明为 indexed 的 ID 列表按 `JobIds.1`、`JobIds.2` 等发送。接口使用 V1 签名，SDK 默认向 `POST /` 发送表单。
- 遇到 429 可按 `Retry-After` 或指数退避重试。网络错误和 5xx 只自动重试查询及携带 `ClientRequestId` 的 MPS 提交。每次尝试重新签名。写入结果不明确时先查当前状态，避免重复创建。文件传输由调用方决定是否刷新票据后重试。
- 成功响应也包含 `RequestId`，便于与服务端操作日志关联。API 错误包含 `Code`、`Message`、`RequestId` 和 HTTP 状态。错误处理记录动作、状态、错误码与请求 ID，避免记录请求正文、凭证和签名 URL。
- MPS 与 VOD 回调共用 `X-OpenVaaS-Timestamp` 和 `X-OpenVaaS-Signature`。使用业务回调密钥、原始字节和 5 分钟时间容差验签。验签成功后解析 JSON 并持久化事件 ID 去重。见 [VOD 回调](API-VOD.md#回调)。

## 重新生成与冒烟

```sh
make gen
make console
make openresty  # 本机尚无 OpenResty 时执行一次
TMPDIR=/tmp make sdk-smoke  # 缩短 Edge 的 Unix 套接字路径
```

`make sdk-smoke` 在本机启动包含 Edge 的临时一体化服务，使用隔离的演示凭证。需要 Go、FFmpeg、ffprobe、curl 和 [OpenResty](../ops/DEPLOY.md#本地联调)。安装 Python 3、Node.js 22.6+ 和 JDK 11+ 后应看到 `4/4`。测试覆盖实际文件上传、视频查询、两端密钥接口、只读拒绝、MPS 作业和签名回调。CI 或发版时应检查运行数量和跳过项。
