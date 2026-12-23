# OpenMPS OpenAPI（openmps）

OpenMPS 是独立的媒体处理服务：只依赖 FFmpeg、对象存储和自身的数据库，不感知 VOD。
API 版本 `2014-06-18`，动作命名与参数风格对齐阿里云 MPS。全部动作见 [API-ACTIONS.md](API-ACTIONS.md)。

- [协议与签名](#协议与签名)
- [作业](#作业)
- [模板](#模板)
- [流水线与通知](#流水线与通知)
- [工作流](#工作流)
- [桶](#桶)
- [用户与访问密钥](#用户与访问密钥)
- [错误码](#错误码)

---

## 协议与签名

- 建议向 `/` 或 `/<Action>` 发送 `POST`（`application/x-www-form-urlencoded`），返回 `application/json`。后者要求路径和表单中的 `Action` 一致，签名规范路径仍为 `/`。旧的 `GET /` 查询串调用继续可用。
- 无需密钥即可通过 `GET /api/actions` 查看当前实例注册的用户动作与读写权限。`GET /api/openapi.json` 和 `GET /api/identity.openapi.json` 返回构建时的公开契约。应用侧使用[四语言 SDK](SDK.md)管理签名与错误。
- 公共参数：

| 参数 | 说明 |
|---|---|
| `Action` | 动作名，如 `SubmitJobs` |
| `Version` | `2014-06-18` |
| `Format` | `JSON` |
| `AccessKeyId` | 访问密钥 ID |
| `SignatureMethod` | `HMAC-SHA1` |
| `SignatureVersion` | `1.0` |
| `SignatureNonce` | 随机串，15 分钟内不可重复 |
| `Timestamp` | UTC，RFC3339，如 `2026-01-02T03:04:05Z`，允许 ±15 分钟偏差 |
| `Signature` | 见下 |

- 签名（阿里云 V1）：除 `Signature` 外的全部参数按键名排序、RFC3986 编码后拼成 `k1=v1&k2=v2`，
  `StringToSign = HTTPMethod + "&%2F&" + percentEncode(规范化查询串)`，
  `Signature = Base64(HMAC-SHA1(AccessKeySecret + "&", StringToSign))`。
- 参数风格：标量 `Name=value`；数组 `Outputs.1.TemplateId=…`；复杂结构也可直接传 JSON 字符串
  （`Outputs=[{"OutputObject":"out/a.mp4","TemplateId":"1"}]`）。两种写法等价。
- 响应：`{"RequestId":"…", …}`；列表带 `Total` / `PageNo` / `PageSize`。
- 错误：`{"RequestId":"…","Code":"InvalidParameter","Message":"…"}`，HTTP 状态码同步（400/403/404/409/429/5xx）。

使用账号的 AK/SK 签名即可。网关按签名密钥确定账号，业务请求无需用户 ID。
同一账号的多把密钥共享作业、模板、流水线和桶，`readonly` 密钥只能执行查询。
`AccessKeySecret` 只在客户端参与签名，不随请求发送。

---

## 作业

超时与每路输出：

- **作业超时**：一次尝试超过 `worker.job_timeout`（默认 6 小时）会被终止，作业状态 `Fail`、错误码 `JobTimeout`，
  不重试，并发位释放，回调照常发出。
- **每路输出**：`Outputs[]` 的每一路有自己的 `State`（与作业相同的取值）和 `Percent`（0–100）。已完成的输出
  随完成即落库：作业在第 3 路失败时，接口仍能查到前 2 路的产物和指标，第 3 路是 `Fail`，没开始的输出是 `Submitted`。
  作业整体 `Fail` 或 `Canceled` 时，正在跑的输出落到作业的终态。


作业类型：`Transcode`、`Snapshot`、`MediaInfo`、`Analysis`。
状态：`Submitted → Transcoding → Success | Fail`，任意阶段可 `Canceled`。

### SubmitJobs — 提交转码作业

| 参数 | 必填 | 说明 |
|---|---|---|
| `Input.Bucket` / `Input.Object` | 是 | 输入对象（`Input` 可写成 JSON 字符串 `{"Bucket":"b","Object":"k"}`） |
| `Outputs.N.OutputObject` | 是 | 输出对象路径；扩展名必须与模板容器一致（mp4 → `.mp4`，hls → `.m3u8`） |
| `Outputs.N.TemplateId` | 二选一 | 转码模板 ID |
| `Outputs.N.Template` | 二选一 | 内联模板 JSON（字段同 [转码模板](#转码模板)） |
| `Outputs.N.Variant` | 否 | 多码率 HLS 组的变体目录名；多个输出共用同一 `OutputObject`（`.m3u8`）时自动生成主播放列表 |
| `Outputs.N.Watermarks` | 否 | 本输出追加的水印（JSON 数组或 `Outputs.N.Watermarks.1.Content` 形式） |
| `Outputs.N.Encryption` | 否 | `{"Type":"AES128","Key":"<base64 16 字节>","KeyFile":"enc.key","IV":""}`，仅 HLS |
| `Outputs.N.UserData` | 否 | 原样回传到作业结果 |
| `OutputBucket` | 否 | 输出桶，默认与输入相同 |
| `OutputLocation` | 否 | 输出路径前缀 |
| `PipelineId` | 否 | 流水线；不传则使用账号默认流水线 |
| `UserData` | 否 | 作业级用户数据，原样返回 |
| `ClientRequestId` | 否 | 幂等键：同一账号内重复提交返回同一作业 |
| `Priority` | 否 | 0–9，越大越先调度 |

响应：`{"JobList":[{"JobId":"…","State":"Submitted",…}]}`。

多码率示例（两个模板输出到同一个 `out/a.m3u8`，生成主播放列表 `out/a.m3u8`、
变体 `out/a_t1/index.m3u8`、`out/a_t2/index.m3u8`）：

```
Action=SubmitJobs&Input.Bucket=my-bucket&Input.Object=in/movie.mp4
&Outputs.1.OutputObject=out/a.m3u8&Outputs.1.TemplateId=101
&Outputs.2.OutputObject=out/a.m3u8&Outputs.2.TemplateId=102&Outputs.2.Variant=720p
```

### SubmitTranscodeJob — 单输出转码

同 `SubmitJobs`，用 `Output.*` 代替 `Outputs.N.*`。

### SubmitSnapshotJob — 截图 / 雪碧图

| 参数 | 说明 |
|---|---|
| `Input.Bucket` / `Input.Object` | 输入对象 |
| `SnapshotConfig.OutputObject` | 输出路径基名；普通截图生成 `<基名>-00001.jpg`…，雪碧图生成该路径本身 |
| `SnapshotConfig.TemplateId` 或 `.Template` | 截图模板 ID 或内联模板 JSON |
| `SnapshotConfig.Type` | `Normal`（默认）/ `Sprite` |
| `SnapshotConfig.Count` / `.Interval` / `.Time` | 截图张数 / 间隔秒 / 指定时间点 |
| `SnapshotConfig.StartTime` / `.EndTime` | 截图时间范围 |
| `SnapshotConfig.Width` / `.Height` / `.Format` | 尺寸（等比缩放后补黑边）与格式（jpg / png） |
| `SnapshotConfig.Rows` / `.Cols` | 雪碧图行列数 |

响应：`{"Job":{"JobId":"…",…}}`。结果中的 `Snapshots`（`Id`、`Object`、`Time`、`Width`、`Height`、`Size`）
或 `Sprite`（`Object`、`Rows`、`Cols`、`Count`、`Interval`、`CellWidth`、`CellHeight`、`Frames[{Id,Time,X,Y}]`）。

### SubmitMediaInfoJob / SubmitAnalysisJob

- `SubmitMediaInfoJob`：ffprobe 媒体信息，结果在 `MediaInfo`（`Format`、`Streams.VideoStreamList`、
  `AudioStreamList`、`SubtitleStreamList`）。
- `SubmitAnalysisJob`：内容分析，`AnalysisConfig` 可选 `{"Scenes":true,"Black":true,"Silence":true,"Loudness":true}`，
  结果在 `Analysis`（场景切点、黑场、静音、EBU R128 响度）。

### QueryJobList / QueryJob / ListJobs / CancelJob

| 动作 | 参数 | 说明 |
|---|---|---|
| `QueryJobList` | `JobIds`（逗号分隔或 `JobIds.N`） | 批量查询，单次最多 100 个 |
| `QueryJob` | `JobId` | 查询单个作业 |
| `ListJobs` | `State`、`JobType`、`PipelineId`、`StartTime`、`EndTime`、`PageNo`、`PageSize` | 按创建时间倒序分页，起止时间为 RFC3339，包含两端 |
| `GetJobStatistics` | `TimeZone` | 返回各状态作业总数及最近七个自然日的提交数。默认使用 UTC，可传 `Asia/Shanghai` |
| `CancelJob` | `JobId` | 取消：排队中的作业立即取消；执行中的作业会终止 FFmpeg 进程 |

平台管理员还可使用 `ListAllJobs` 查询所有用户的任务，筛选条件与 `ListJobs` 相同。管理员通过 `ListStorageEndpoints` 查看当前 API 实例配置的存储端点白名单。

作业对象的主要字段：

```json
{
  "JobId": "0f3c…", "JobType": "Transcode", "State": "Success", "Percent": 100,
  "Input": {"Bucket": "my-bucket", "Object": "in/movie.mp4"},
  "Output": {"OutputObject": "out/a.m3u8", "TemplateId": "101", "State": "Success",
             "Size": 1234567, "Duration": 60.0, "Bitrate": 800000, "Width": 1280, "Height": 720,
             "Fps": 25, "Format": "hls", "VideoCodec": "H.264", "AudioCodec": "AAC",
             "Files": 7, "VariantObject": "out/a_t101/index.m3u8", "MasterObject": "out/a.m3u8"},
  "Outputs": [ … ],
  "CreateTime": "2026-01-02T03:04:05Z", "StartTime": "…", "FinishTime": "…"
}
```

`VariantObject` 是该输出实际生成的对象；多码率组里它指向变体播放列表，`MasterObject` 指向主播放列表。

---

## 模板

### 转码模板

`AddTranscodeTemplate(Name, Container, Video, Audio, TransConfig, MuxConfig, Watermarks)`，
`UpdateTranscodeTemplate(TranscodeTemplateId, …)`，`DeleteTranscodeTemplate`，
`ListTranscodeTemplate`，`QueryTranscodeTemplateList(TranscodeTemplateIds)`。
各结构可传 JSON 字符串，也可展开为 `Video.Codec=H.264&Video.Width=1280`。

```json
{
  "Container": {"Format": "hls"},
  "Video": {
    "Codec": "H.264", "Profile": "high", "Level": "4.0",
    "Bitrate": "800", "Crf": "", "Width": 1280, "Height": 720,
    "Fps": "25", "Gop": "50", "Preset": "medium", "PixFmt": "yuv420p",
    "Maxrate": "1200", "Bufsize": "1600", "Bframes": "2",
    "LongMode": "auto", "ShortMode": "auto", "Rotate": "auto", "Remove": false
  },
  "Audio": {"Codec": "AAC", "Bitrate": "128", "SampleRate": "44100", "Channels": "2", "Remove": false},
  "TransConfig": {"AdjDarMethod": "pad", "Duration": "", "Start": "", "End": ""},
  "MuxConfig": {"SegmentDuration": "10", "SegmentType": "ts", "PlaylistType": "vod"}
}
```

| 字段 | 取值 |
|---|---|
| `Container.Format` | `mp4`、`hls`、`flv`、`mkv`、`webm`、`mov`、`ts`、`mp3`、`m4a`、`aac`、`wav` |
| `Video.Codec` | `H.264`、`H.265`、`VP9`、`VP8`、`AV1`、`MPEG4`、`Copy`（不重编码）、`None` |
| `Audio.Codec` | `AAC`、`MP3`、`AC3`、`Opus`、`Copy`、`None` |
| `TransConfig.AdjDarMethod` | `pad`（默认，等比缩放后补黑边）、`crop`（裁切）、`stretch`（拉伸）、`none`（只等比缩放） |
| 码率 | `Bitrate` 单位 kbps；不填则用 `Crf`（默认 23）；HLS 固定 GOP（`Gop`）保证分片从关键帧开始 |

尺寸只给一边时按 `LongMode` / `ShortMode` 决定作用于长边还是短边；输出尺寸自动取偶数。
高清输出会按 BT.709 转换并打标，标清输出保持源色彩矩阵。

### 截图模板

`AddSnapshotTemplate(Name, SnapshotConfig)`（或平铺的 `Type`、`Count`、`Interval`、`Width`、`Height`、`Format`、`Rows`、`Cols`），
`UpdateSnapshotTemplate(SnapshotTemplateId, …)`，`DeleteSnapshotTemplate`，`ListSnapshotTemplate`，`QuerySnapshotTemplateList`。

```json
{"Type": "Sprite", "Rows": 4, "Cols": 5, "Width": 160, "Height": 90, "Interval": 1, "Format": "jpg"}
```

### 水印模板

`AddWatermarkTemplate(Name, WatermarkConfig)`，`UpdateWatermarkTemplate(WatermarkTemplateId, …)`，
`DeleteWatermarkTemplate`，`ListWatermarkTemplate`，`QueryWatermarkTemplateList`。

```json
{"Type": "Text", "Content": "OpenVaaS", "Position": "TopRight", "Opacity": 0.8, "FontSize": 24, "FontColor": "white"}
```

| 字段 | 说明 |
|---|---|
| `Type` | `Text` / `Image` |
| `Content` | 文本内容；或图片在输入桶中的对象路径 |
| `Position` | `TopLeft`、`TopRight`、`BottomLeft`、`BottomRight`、`Center` |
| `OffsetX` / `OffsetY` | 相对默认边距（10px）的偏移 |
| `StartTime` / `Duration` | 水印生效时间段（秒） |

转码输出里的 `Watermarks` 可用 `{"TemplateId":"1", …覆盖字段}` 引用水印模板。

---

## 流水线与通知

流水线 = 作业队列 + 通知策略。

| 动作 | 参数 |
|---|---|
| `AddPipeline` | `Name`、`State`（`Active` / `Paused`）、`NotifyConfig` |
| `UpdatePipeline` | `PipelineId`、`Name`、`State`、`NotifyConfig` |
| `DeletePipeline` / `ListPipeline` / `SearchPipeline(Name)` / `QueryPipelineList(PipelineIds)` | |

```json
{"Type": "Webhook", "URL": "https://example.com/mps-callback", "Secret": "shared-secret",
 "Events": ["TranscodeComplete", "SnapshotComplete"]}
```

- `Paused` 的流水线只入队不调度。
- 作业进入终态（`Success` / `Fail`）后，MPS 向 `URL` 发起 `POST`：

```
X-OpenVaaS-Timestamp: 1767322445
X-OpenVaaS-Signature: hex(HMAC-SHA1(Secret, timestamp + "\n" + body))
X-OpenVaaS-Event: TranscodeComplete
X-OpenVaaS-Delivery: <uuid>
```

```json
{"Events": [{
  "EventType": "TranscodeComplete", "UserId": 1001, "JobId": "0f3c…", "JobType": "Transcode",
  "State": "Success", "Code": "", "Message": "",
  "Input": {"Bucket": "my-bucket", "Object": "in/movie.mp4"},
  "Outputs": [ … ], "Snapshots": [], "Sprite": null, "MediaInfo": null, "Analysis": null,
  "UserData": "", "CreateTime": "…", "StartTime": "…", "FinishTime": "…"
}]}
```

- 接收方应校验签名（允许 5 分钟偏差）并按 `X-OpenVaaS-Delivery` 去重。
- 投递失败按指数退避重试（2s、4s、8s…，最多 5 分钟一次），超过上限后放弃并记录在通知表里。

---

## 工作流

工作流是活动（Activity）组成的有向无环图：转码 → 截图 / 媒体信息 / 分析。

| 动作 | 参数 |
|---|---|
| `AddMediaWorkflow` | `Name`、`Topology` |
| `UpdateMediaWorkflow` | `MediaWorkflowId`、`Name`、`Topology` |
| `DeleteMediaWorkflow` / `ListMediaWorkflow` / `SearchMediaWorkflow(Name)` | |
| `ActivateMediaWorkflow` / `DeactivateMediaWorkflow` | `MediaWorkflowId`（新建的工作流默认未激活） |
| `SubmitMediaWorkflowJob` | `MediaWorkflowId`、`Input`、`UserData`、`ClientRequestId` → `RunId` |
| `QueryMediaWorkflowJob` | `RunIds` |
| `ListMediaWorkflowExecution` | `MediaWorkflowId`、`PageNo`、`PageSize` |

```json
{
  "Activities": {
    "transcode": {"Type": "Transcode", "Parameters": {
      "Outputs": [{"OutputObject": "wf/${InputBaseNameNoExt}.mp4", "TemplateId": "101"}]}},
    "snapshot": {"Type": "Snapshot", "Parameters": {
      "SnapshotConfig": {"OutputObject": "wf/${InputBaseNameNoExt}", "Count": 3}}},
    "info": {"Type": "MediaInfo", "Parameters": {}}
  },
  "Dependencies": {"snapshot": ["transcode"], "info": ["transcode"]}
}
```

- 活动类型：`Transcode`（`Parameters.Outputs` 必填）、`Snapshot`（`Parameters.SnapshotConfig`）、
  `MediaInfo`、`Analysis`（`Parameters.AnalysisConfig`）。
- 有依赖的活动以第一个依赖的首个输出作为输入；无依赖的活动以工作流输入为输入。
- 可用变量：`${InputObject}`、`${InputObjectNoExt}`、`${InputBaseName}`、`${InputBaseNameNoExt}`、`${RunId}`、`${ActivityId}`。
- `Parameters` 里还可用 `OutputBucket`、`OutputLocation`、`PipelineId`。
- 依赖失败时下游活动标记为 `Skipped`，整个执行以 `Fail` 结束。

---

## 桶

MPS 通过"桶注册表"把桶名映射到对象存储。登记表按"账号 + 桶名"唯一：`Input.Bucket` 只在当前账号内解析，
其他账号登记过的名字对它不存在（返回 `InvalidBucket.NotFound`）。桶有两类：

| 类别 | 谁能登记 | 存储 | 凭证 |
|---|---|---|---|
| 平台桶 | 平台管理员、服务账号 | 平台配置的存储实例（`Store`，默认实例可省略） | 平台持有 |
| 自有桶 | 账号自己 | 业务方自己的 S3 兼容存储 | 业务方的密钥，加密保存在平台，接口永不返回 |

| 动作 | 身份 | 参数 |
|---|---|---|
| `RegisterBucket` | 用户 | `Bucket`、`Endpoint`、`Region`（可省）、`AccessKey`、`SecretKey`；登记自有桶 |
| `UpdateBucketCredentials` | 用户 | `Bucket`、`AccessKey`、`SecretKey`；先探测再保存 |
| `ValidateBucket` | 用户 | `Bucket`；重新做兼容性探测并记录时间 |
| `DisableBucket` / `EnableBucket` | 用户 | `Bucket`；停用后新作业不能再引用（`InvalidBucket.Disabled`） |
| `ListBuckets` | 用户 | 返回类别、端点、状态、最近校验时间 |
| `DeleteBucket` | 用户 | `Bucket`；只注销登记，不删桶内对象 |

自有桶的登记约束：

- **端点白名单**：`Endpoint` 必须在平台配置的 `storage.endpoint_allowlist` 里；寻址方式（路径式 / 虚拟主机式）和
  是否 HTTPS 由平台按端点配置，账号不能指定。端点被移出白名单后，引用它的桶立即不可用。
- **密钥加密**：密钥用平台主密钥加密后入库；平台没有配置主密钥时拒绝登记。
- **登记即探测**：桶必须已存在，并各做一次写、读、列目录、删除；不通过返回 `InvalidBucket.NotAccessible`。
- **凭证不落日志**：平台的日志和审计里不出现密钥。

登记与更新凭证的参数名是 `AccessKey` / `SecretKey`：`AccessKeyId` 是协议自身的公共参数（调用方的密钥 ID），不能用作业务参数。

---

## 用户与访问密钥

MPS 和 VOD 提供同一套密钥管理动作，版本为 `2015-05-01`。用户管理自己的密钥时无需指定用户 ID。

| 动作 | 业务参数 |
|---|---|
| `CreateAccessKey` | 可选 `Name` 和 `Scope`，范围为 `full`（默认）或 `readonly`。新密钥的 Secret 仅在创建时返回 |
| `ListAccessKeys` | 无参数。列表不包含 Secret |
| `UpdateAccessKey` | `TargetAccessKeyId` 和 `Status`，状态为 `Active` 或 `Disabled` |
| `DeleteAccessKey` | `TargetAccessKeyId` |

**密钥轮换**时，先创建并验证新密钥，再用它签名停用旧密钥的请求。公共参数 `AccessKeyId` 标识签名密钥，`TargetAccessKeyId` 明确指定要操作的旧密钥。升级旧调用时必须补齐目标字段，省略会返回 `MissingParameter`。

### 平台管理

以下用户管理动作仅限平台管理员。管理员代用户管理密钥时，需在上表的参数之外提供 `UserId`。

| 动作 | 参数 | 说明 |
|---|---|---|
| `CreateUser` | `UserName`、`Role`（`user` / `service`）、`UserId`（可选） | 返回 `User` 与第一把 `AccessKey`（含 Secret，只此一次） |
| `GetUser` | `UserId` 或 `UserName` | |
| `ListUsers` | `PageNo`、`PageSize` | |
| `UpdateUser` | `UserId`、`Status`（`Active` / `Disabled`）、`NewUserName` | |
| `DeleteUser` | `UserId` | 同时删除其全部访问密钥 |

用户 ID 从 1001 开始分配。Secret 使用主密钥 AES-256-GCM 加密存储。

---

## 错误码

| Code | HTTP | 含义 |
|---|---|---|
| `IncompleteSignature` | 400 | 缺少签名公共参数 |
| `SignatureDoesNotMatch` | 400 | 签名不匹配 |
| `SignatureNonceUsed` | 400 | Nonce 重放 |
| `InvalidTimeStamp.Expired` | 400 | 时间戳超出 ±15 分钟 |
| `InvalidAccessKeyId.NotFound` / `.Disabled` | 404 / 403 | 密钥不存在 / 被禁用 |
| `Forbidden` | 403 | 身份级别不足，或访问了其他账号的资源 |
| `MissingParameter` / `InvalidParameter` | 400 | 参数缺失或非法 |
| `InvalidAction.NotFound` / `InvalidVersion` | 404 / 400 | 动作或版本不存在 |
| `InvalidJobId.NotFound` / `InvalidTemplateId.NotFound` / `InvalidPipelineId.NotFound` / `InvalidBucket.NotFound` … | 404 | 资源不存在（或不属于当前账号） |
| `InvalidInput.NotFound` | 404 | 输入对象不存在 |
| `EntityAlreadyExists.*` | 409 | 资源已存在 |
| `InvalidJob.State` / `InvalidMediaWorkflow.State` | 409 | 状态不允许该操作 |
| `Throttling` / `InternalError` / `ServiceUnavailable` | 429 / 500 / 503 | 可重试 |

作业失败时 `Code` 取值为 `InvalidInput`、`TranscodeFail`、`SnapshotFail`、`MediaInfoFail`、`AnalysisFail`、
`WorkerLost`、`Canceled`，详情在 `Message`。
