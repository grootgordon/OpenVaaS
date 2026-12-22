# OpenVaaS 服务端 SDK

使用同一组 AK/SK 即可调用 MPS 和 VOD。SDK 负责签名，服务端从签名密钥确定账号。请求里只需填写业务参数。一个账号可以创建多把密钥，例如为查询脚本单独签发 `readonly` 密钥。

| 服务 | 已生成的方法 | 接口契约 |
|---|---|---|
| MPS | [50 个用户操作](API-MPS-REFERENCE.md) | [OpenAPI](openapi/mps.openapi.json) · [完整快照](contract/mps.json) |
| VOD | [创建和刷新视频上传凭证、查询视频、获取播放信息](API-VOD-REFERENCE.md) | [OpenAPI](openapi/vod.openapi.json) · [快照](contract/vod.json) |

两种客户端共用所在语言的凭证读取、签名、错误和重试逻辑。其他 VOD 操作可通过 [VOD OpenAPI](API-VOD.md) 调用。

## 凭证与端点

所有 SDK 都读同一组环境变量，构造时也可以显式传入：

| 变量 | 含义 |
|---|---|
| `OPENVAAS_ACCESS_KEY_ID` / `OPENVAAS_ACCESS_KEY_SECRET` | 账号的 AK/SK |
| `OPENVAAS_MPS_ENDPOINT` | MPS 服务地址，默认 `http://127.0.0.1:8090` |
| `OPENVAAS_VOD_ENDPOINT` | VOD 服务地址，默认 `http://127.0.0.1:8080` |

下列示例分别申请 VOD 上传凭证，并提交独立的 MPS 媒体信息作业。前者还需按[上传流程](API-VOD.md#流程)将文件发到上传网关，后者要求源文件已存在于登记的桶中。仅在可信服务端保存 AK/SK。

## Go

```bash
cd sdk/go && go build ./...
```

```go
cfg := openvaas.Config{} // 从环境变量读取凭证和各自的端点
vod := openvaas.NewVODClient(cfg)
ticket, err := vod.CreateUploadVideo(ctx, &openvaas.CreateUploadVideoRequest{FileName: "movie.mp4"})
if err != nil { return err }

client := openvaas.NewMPSClient(cfg) // 也可沿用 NewClient
job, err := client.SubmitMediaInfoJob(ctx, &openvaas.SubmitMediaInfoJobRequest{
    Input: openvaas.Input{Bucket: "media", Object: "src/movie.mp4"},
})
if err != nil { return err }
done, err := client.WaitJob(ctx, job.Job.JobId, openvaas.WaitOptions{})
ok := openvaas.VerifyCallback(r.Header, body, callbackSecret)
```

## Java（11+，无第三方依赖）

```bash
cd sdk/java && javac -d out $(find src -name '*.java')
```

```java
VodClient vod = new VodClient();
CreateUploadVideoResponse ticket = vod.createUploadVideo(
        new CreateUploadVideoRequest().fileName("movie.mp4"));
MpsClient client = new MpsClient();
SubmitMediaInfoJobResponse job = client.submitMediaInfoJob(
        new SubmitMediaInfoJobRequest().input(new Input().bucket("media").object("src/movie.mp4")));
Job done = client.waitJob(job.Job.JobId);
boolean ok = OpenVaaSClient.verifyCallback(headers, body, callbackSecret);
```

## Python（3.8+）

```python
from openvaas import MpsClient, VodClient, verify_callback

vod = VodClient()
ticket = vod.create_upload_video(file_name="movie.mp4")

client = MpsClient()  # 读环境变量
job = client.submit_media_info_job(input={"Bucket": "media", "Object": "src/movie.mp4"})
done = client.wait_job(job["Job"]["JobId"])
ok = verify_callback(headers, body, callback_secret)
```

## TypeScript / Node.js（Node 18+）

使用支持 TypeScript 类型剥离的 Node.js 22.6+ 可直接运行 `node --experimental-strip-types smoke.ts`。

```ts
import { MpsClient, VodClient, verifyCallback } from './src/index.ts';

const credentials = { accessKeyId, accessKeySecret };
const vod = new VodClient({ ...credentials, vodEndpoint: 'https://vod.example.com' });
const ticket = await vod.createUploadVideo({ FileName: 'movie.mp4' });
const client = new MpsClient({ ...credentials, mpsEndpoint: 'https://mps.example.com' });
const job = await client.submitMediaInfoJob({ Input: { Bucket: 'media', Object: 'src/movie.mp4' } });
const done = await client.waitJob(job.Job.JobId);
const ok = await verifyCallback(headers, body, callbackSecret);
```

## 约定

- **参数**：对象和数组按 JSON 字符串发送（服务端也接受 `Input.Bucket` 这样的扁平字段）；ID 列表
  （`JobIds` 等）按 `JobIds.1`、`JobIds.2` … 发送。
- **重试**：429、5xx 和网络错误按指数退避重试，遵守 `Retry-After`；提交类动作带 `ClientRequestId`
  保证重试不会重复建作业。
- **错误**：统一带 `Code`、`Message`、`RequestId`、HTTP 状态码；`RequestId` 可直接拿去查操作审计。
- **回调验签**：`hex(HMAC-SHA1(密钥, 时间戳 + "\n" + 请求体))`，头是 `X-OpenVaaS-Timestamp` 与
  `X-OpenVaaS-Signature`，时间戳容差 5 分钟。

## 重新生成与冒烟

```bash
make gen          # 契约快照、OpenAPI、接口参考、TS 类型、四语言接口层
make sdk-smoke    # 验证每种 SDK 能用同一份凭证申请上传、查询视频、提交作业及验证回调
```

`make sdk-smoke` 需要 go、ffmpeg；python3、node、javac 有哪个就跑哪个。
