# VOD 接口参考（生成）

> 本文件由 `go run ./cmd/openvaas-apidoc -write` 从 Go 契约类型生成，请勿手改。
> 完整接入流程与示例见 [API-VOD.md](API-VOD.md)。

- 服务：VOD，版本 `2017-03-21`
- 本页列出已生成 SDK 的点播接口。支持 HTTP POST 表单或 GET 查询串，使用 V1 签名。
- 公共参数包括 `Action`、`Version`、`AccessKeyId`、`Signature`、`SignatureNonce` 和 `Timestamp`。使用用户访问密钥签名，请求在该用户账号下执行。

## 动作

### Uploads

#### CreateUploadVideo

Registers a video and returns an upload credential.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Title` | string | 否 | Defaults to the source file name without its extension. |
| `FileName` | string | 是 | Source file name with a supported extension, for example movie.mp4. |
| `FileSize` | integer \| string | 否 | Expected upload size in bytes. |
| `Description` | string | 否 |  |
| `Tags` | string | 否 | Comma-separated tags. |
| `CoverURL` | string | 否 |  |
| `CategoryId` | integer \| string | 否 |  |
| `TemplateGroupId` | integer \| string | 否 | Optional template group for automatic transcoding after upload. |
| `WorkflowId` | integer \| string | 否 |  |
| `UserData` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `VideoId` | string |  |
| `UploadAddress` | string | Base64-encoded JSON containing the upload gateway address and object path. |
| `UploadAuth` | string | Base64-encoded JSON containing the temporary upload token and expiry. |

#### RefreshUploadVideo

Issues a new upload credential for a pending video.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `VideoId` | string |  |
| `UploadAddress` | string | Base64-encoded JSON containing the upload gateway address and object path. |
| `UploadAuth` | string | Base64-encoded JSON containing the temporary upload token and expiry. |

### Videos

#### GetPlayInfo

Returns the playable renditions of a video.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |
| `Formats` | string[] | 否 | Filter by container formats such as hls and mp4. |
| `Definition` | string | 否 | Filter by rendition definition. |
| `PlayDomain` | string | 否 | Defaults to an enabled playback domain of this account. |
| `AuthTimeout` | integer | 否 | Playback URL lifetime in seconds. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `VideoBase` | VideoBase |  |
| `PlayInfoList` | PlayInfo[] |  |
| `Total` | integer |  |

#### GetVideoInfo

Queries a video.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Video` | VideoDTO |  |

## 类型

### PlayInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PlayURL` | string | 是 |  |
| `Format` | string | 是 |  |
| `Definition` | string | 是 |  |
| `Height` | integer | 是 |  |
| `Width` | integer | 是 |  |
| `Bitrate` | string | 是 |  |
| `Duration` | string | 是 |  |
| `Size` | integer | 是 |  |
| `StreamType` | string | 是 |  |
| `Encrypt` | integer | 是 |  |
| `Fps` | string | 是 |  |
| `Codec` | string | 是 |  |
| `MasterPlayURL` | string | 否 |  |
| `CreationTime` | time | 是 |  |

### SourceInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `SourceType` | string | 是 |  |
| `SourceLocation` | string | 是 |  |
| `SourceCover` | string | 是 |  |
| `SourceDuration` | string | 是 |  |
| `SourceSize` | integer | 是 |  |
| `SourceFormat` | string | 是 |  |
| `SourceBitrate` | string | 是 |  |
| `SourceWidth` | string | 是 |  |
| `SourceHeight` | string | 是 |  |
| `SourceFPS` | string | 是 |  |
| `SourceStreamInfo` | map<string, any>[] | 否 |  |

### VideoBase

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |
| `Title` | string | 是 |  |
| `Duration` | string | 是 |  |
| `Status` | string | 是 |  |
| `CoverURL` | string | 是 |  |
| `CreationTime` | time | 是 |  |
| `MediaType` | string | 是 |  |
| `CategoryId` | integer | 是 |  |
| `Tags` | string | 是 |  |

### VideoDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |
| `Title` | string | 是 |  |
| `Description` | string | 是 |  |
| `CategoryId` | integer | 是 |  |
| `CategoryName` | string | 否 |  |
| `Tags` | string | 是 |  |
| `Status` | string | 是 |  |
| `CreationTime` | time | 是 |  |
| `ModificationTime` | time | 是 |  |
| `CoverURL` | string | 是 |  |
| `Duration` | string | 是 |  |
| `MediaType` | string | 是 |  |
| `SourceInfo` | SourceInfo \| null | 否 |  |
