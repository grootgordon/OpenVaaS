# OpenVaaS 服务端 SDK

四种语言的 SDK（Go、Java、Python、TypeScript / Node.js）都由契约生成器产出接口层，核心（凭证、V1 签名、
重试、错误、回调验签）每种语言手写一份、只有几百行。接口层与 [契约快照](contract/mps.json) 绑定：
契约变了，`make gen` 重新生成，CI 里对比生成物，漂移即失败。

| 语言 | 目录 | 接口层（生成） | 核心（手写） |
|---|---|---|---|
| Go | `sdk/go` | `types.go`、`actions.go` | `core.go` |
| Java | `sdk/java` | `com/openvaas/mps/*.java` | `com/openvaas/core/*.java` |
| Python | `sdk/python` | `openvaas/mps.py` | `openvaas/core.py` |
| TypeScript | `sdk/typescript` | `src/types.ts`、`src/mps.ts` | `src/core.ts` |

生成的接口参考见 [API-MPS-REFERENCE.md](API-MPS-REFERENCE.md)，OpenAPI 文档见
[openapi/mps.openapi.json](openapi/mps.openapi.json)。

## 凭证与端点

所有 SDK 都读同一组环境变量，构造时也可以显式传入：

| 变量 | 含义 |
|---|---|
| `OPENVAAS_ACCESS_KEY_ID` / `OPENVAAS_ACCESS_KEY_SECRET` | 租户的 AK/SK |
| `OPENVAAS_MPS_ENDPOINT` | MPS 服务地址，默认 `http://127.0.0.1:8090` |

服务账号代租户操作时，在请求里加 `TenantId`（各语言都是请求对象的一个字段）。

## Go

```bash
cd sdk/go && go build ./...
```

```go
client := openvaas.NewClient(openvaas.Config{}) // 读环境变量
job, err := client.SubmitMediaInfoJob(ctx, &openvaas.SubmitMediaInfoJobRequest{
    Input: openvaas.Input{Bucket: "media", Object: "src/movie.mp4"},
})
done, err := client.WaitJob(ctx, job.Job.JobId, openvaas.WaitOptions{})
ok := openvaas.VerifyCallback(r.Header, body, callbackSecret)
```

## Java（11+，无第三方依赖）

```bash
cd sdk/java && javac -d out $(find src -name '*.java')
```

```java
MpsClient client = new MpsClient();
SubmitMediaInfoJobResponse job = client.submitMediaInfoJob(
        new SubmitMediaInfoJobRequest().input(new Input().bucket("media").object("src/movie.mp4")));
Job done = client.waitJob(job.Job.JobId);
boolean ok = OpenVaaSClient.verifyCallback(headers, body, callbackSecret);
```

## Python（3.8+）

```python
from openvaas import MpsClient, verify_callback

client = MpsClient()  # 读环境变量
job = client.submit_media_info_job(input={"Bucket": "media", "Object": "src/movie.mp4"})
done = client.wait_job(job["Job"]["JobId"])
ok = verify_callback(headers, body, callback_secret)
```

## TypeScript / Node.js（Node 18+；浏览器也可用）

类型剥离直接运行：`node --experimental-strip-types smoke.ts`。

```ts
import { MpsClient, verifyCallback } from './src/index.ts';

const client = new MpsClient({ accessKeyId, accessKeySecret, mpsEndpoint: 'https://mps.example.com' });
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
make sdk-smoke    # 起一体化进程，四个 SDK 各跑一遍"提交 → 查询 → 收回调（含验签）"
```

`make sdk-smoke` 需要 go、ffmpeg；python3、node、javac 有哪个就跑哪个。
