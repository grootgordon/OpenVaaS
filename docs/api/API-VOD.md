# OpenVOD OpenAPI（openvod）

OpenVOD 是点播控制面：媒资、上传、转码编排（通过 MPS 的 OpenAPI）、截图、播放鉴权、CDN 域名控制面。
API 版本 `2017-03-21`，动作命名与参数风格对齐阿里云 VOD。全部动作见 [API-ACTIONS.md](API-ACTIONS.md)。

签名、参数风格、错误格式与 [MPS](API-MPS.md#协议与签名) 完全相同（阿里云 V1 签名）。使用与 MPS 相同的账号 AK/SK 签名，业务请求无需用户 ID。VOD 在服务端完成后续的 MPS 调用。

[四种语言的 SDK](SDK.md) 已提供 [上传、视频查询与播放方法](API-VOD-REFERENCE.md)，其余动作可按本文直接调用。

- [上传](#上传)
- [媒资](#媒资)
- [分类](#分类)
- [转码](#转码)
- [截图](#截图)
- [播放](#播放)
- [回调](#回调)
- [CDN 域名](#cdn-域名)
- [播放密钥与用量](#播放密钥与用量)
- [图片与辅助文件](#图片与辅助文件)
- [用户与访问密钥](#用户与访问密钥)
- [对象路径约定](#对象路径约定)
- [错误码](#错误码)

---

## 上传

### 流程

```
1. CreateUploadVideo            → VideoId、UploadAddress、UploadAuth
2. PUT <Endpoint>/video/<VideoId>?token=<UploadToken>   （文件内容作为请求体）
3. 上传完成即自动收尾：状态 Normal → 提交 MPS 媒体信息作业 → （可选）自动转码 → 回调 UploadComplete
```

`UploadAddress` / `UploadAuth` 是 Base64 编码的 JSON：

```json
// UploadAddress
{"Endpoint": "http://127.0.0.1:8080/upload", "Bucket": "ovod-1001", "Object": "video/<id>/source.mp4", "Id": "<id>", "Kind": "video"}
// UploadAuth
{"Id": "<id>", "Kind": "video", "UploadToken": "<一次性令牌>", "Expiration": "2026-01-02T09:00:00Z"}
```

上传网关：

| 方式 | 请求 |
|---|---|
| 单次上传 | `PUT /upload/{kind}/{id}?token=…`，请求体为文件内容；`Content-MD5` 可选，校验失败返回 400 |
| 表单上传 | `POST /upload/{kind}/{id}?token=…`，`multipart/form-data`，字段名 `file`（浏览器直接可用） |
| 分片上传 | `PUT /upload/{kind}/{id}?token=…&part=N&parts=M`，然后 `POST /upload/{kind}/{id}/complete?token=…&parts=M` |
| 只上传不收尾 | 追加 `complete=false` |

`kind` 取 `video`、`image`、`attached`。令牌一次性、默认 6 小时有效；对象路径由服务端决定，客户端无法指定。

### 动作

| 动作 | 参数 | 说明 |
|---|---|---|
| `CreateUploadVideo` | `Title`、`FileName`（必填）、`FileSize`、`Description`、`Tags`（逗号分隔）、`CoverURL`、`CategoryId`、`TemplateGroupId`、`WorkflowId`、`UserData` | 指定 `TemplateGroupId` 时上传完成后自动转码 |
| `RefreshUploadVideo` | `VideoId` | 为未完成的上传重新签发凭证 |
| `CreateUploadImage` | `Title`、`ImageExt`（或 `FileName`）、`Description`、`Tags`、`CategoryId` | 返回 `ImageId` |
| `CreateUploadAttachedFile` | `Title`、`FileName`（或 `FileExt`）、`VideoId` | 返回 `FileId` |
| `UploadMediaByURL` | `UploadURLs.N.{SourceURL, Title, FileName, CategoryId, Tags, Description, CoverURL, TemplateGroupId}`、`TemplateGroupId`、`UserData` | 服务端拉取 URL 入库，返回 `UploadJobIds` |
| `GetURLUploadInfo` | `UploadJobIds` | 返回每个拉取任务的状态与 `VideoId` |

URL 拉取只接受 http/https；默认拒绝解析到回环或私网地址的 URL（`upload.allow_private_urls` 可放开，仅开发环境）。
未指定 `FileName` 时从 URL 路径推断扩展名。

---

## 媒资

| 动作 | 参数 | 说明 |
|---|---|---|
| `GetVideoInfo` | `VideoId` | 返回 `Video`（含 `SourceInfo`） |
| `GetVideoInfos` | `VideoIds` | 批量，最多 20 个 |
| `UpdateVideoInfo` | `VideoId`、`Title`、`Description`、`CategoryId`、`Tags`、`CoverURL` | |
| `DeleteVideo` / `DeleteVideos` | `VideoId` / `VideoIds` | 软删除并清理对象存储中的源文件、转码产物、封面 |
| `ListVideos` | `Status`、`CategoryId`、`StartTime`、`EndTime`、`SortBy`（`CreationTime:Desc` / `:Asc`）、`PageNo`、`PageSize` | |
| `SearchMedia` | `Title`（或 `Match`）关键字、`Status`、`CategoryId`、`PageNo`、`PageSize` | 在标题、描述、标签中检索 |
| `GetMediaInfo` | `MediaId` | 返回 `MediaInfo`，含 `SourceInfo` 与 `TranscodeInfo.TranscodeStreamInfos` |

视频状态：`Uploading`、`Normal`、`Transcoding`、`Blocked`、`Deleted`。

```json
{
  "VideoId": "5655…", "Title": "我的视频", "CategoryId": 12, "CategoryName": "动作",
  "Tags": "demo,test", "Status": "Normal", "Duration": "6", "MediaType": "video",
  "CoverURL": "http://play-1001.openvod.local/video/5655…/snapshot/abc-00001.jpg?auth_key=…",
  "SourceInfo": {
    "SourceType": "oss", "SourceLocation": "ovod-1001/video/5655…/source.mp4",
    "SourceDuration": "6", "SourceSize": 95625, "SourceFormat": "mp4", "SourceBitrate": "127500",
    "SourceWidth": "640", "SourceHeight": "360", "SourceFPS": "25.000",
    "SourceStreamInfo": [{"Type": "video", "Codec": "h264", "…": "…"}]
  }
}
```

`CoverURL` 与播放地址都是带 URL 鉴权签名的地址。

---

## 分类

最多三级，按 `SortValue` 排序。

| 动作 | 参数 |
|---|---|
| `AddCategory` | `ParentId`（0 为根）、`CategoryName`、`SortValue` |
| `UpdateCategory` | `CategoryId`、`CategoryName`、`SortValue` |
| `DeleteCategory` | `CategoryId`（必须为空分类） |
| `GetCategories` | `CategoryId`（不传返回根分类及其 `SubCategories`；传则返回其子分类） |

---

## 转码

VOD 的转码模板组会同步映射为 MPS 的转码模板（`MpsTemplateId`），转码作业通过 MPS OpenAPI 提交，
结果经回调与定时对账写回为"流"。

### 模板组

| 动作 | 参数 |
|---|---|
| `CreateTranscodeTemplateGroup` | `Name`、`TranscodeTemplateList`（JSON 数组）、`IsDefault` |
| `UpdateTranscodeTemplateGroup` | `TranscodeTemplateGroupId`、`Name`、`TranscodeTemplateList`、`IsDefault` |
| `DeleteTranscodeTemplateGroup` / `GetTranscodeTemplateGroup` | `TranscodeTemplateGroupId` |
| `ListTranscodeTemplateGroups` | `PageNo`、`PageSize` |

```json
[
  {
    "Definition": "SD", "Container": "hls",
    "Video": {"Codec": "H.264", "Width": 1280, "Height": 720, "Bitrate": "1500", "Fps": "25", "Gop": "50", "Preset": "medium"},
    "Audio": {"Codec": "AAC", "Bitrate": "128", "SampleRate": "44100", "Channels": "2"},
    "MuxConfig": {"Segment": {"Duration": "10"}},
    "WatermarkIds": ["1"],
    "EncryptConfig": {"EncryptType": "HLS"}
  },
  {"Definition": "MP4", "Container": "mp4", "Video": {"Codec": "H.264", "Bitrate": "1000"}, "Audio": {"Codec": "AAC"}}
]
```

`Video` / `Audio` 字段与 [MPS 转码模板](API-MPS.md#转码模板) 相同。`EncryptConfig.EncryptType: HLS` 表示
HLS AES-128 标准加密（每个视频生成独立密钥，密钥文件随播放列表存放在同一目录，通过 CDN 鉴权访问）。

每个账号开通时自动创建默认模板组 `standard`（LD 640×360 / SD 1280×720 / HD 1920×1080 三档 HLS）。

### 水印

| 动作 | 参数 |
|---|---|
| `AddWatermark` | `Name`、`WatermarkConfig`（字段同 [MPS 水印模板](API-MPS.md#水印模板)） |
| `UpdateWatermark` / `DeleteWatermark` / `GetWatermark` | `WatermarkId`、`Name`、`WatermarkConfig` |
| `ListWatermark` | `PageNo`、`PageSize` |

### 作业

| 动作 | 参数 | 说明 |
|---|---|---|
| `SubmitTranscodeJobs` | `VideoId`、`TemplateGroupId`、`EncryptConfig`（本次作业强制加密）、`WatermarkData.N.WatermarkId`、`UserData`、`Priority` | 返回 `TranscodeTaskList: [{TaskId, VideoId}]` |
| `GetTranscodeTask` | `TaskId` | `Status`：`submitted` / `processing` / `success` / `fail` / `canceled` |
| `ListTranscodeTask` | `VideoId`、`PageNo`、`PageSize` | |

同一视频重新转码时，相同 `Definition` + `Format` 的旧流会被新流替换。

---

## 截图

| 动作 | 参数 |
|---|---|
| `SubmitSnapshotJob` | `VideoId`、`SnapshotType`（`Normal` / `Sprite`）、`Count`、`Interval`、`CoverSnapshot`、`NormalSnapshotConfig`、`SpriteSnapshotConfig` |
| `ListSnapshotJob` | `VideoId`、`PageNo`、`PageSize` |

```json
// NormalSnapshotConfig
{"Count": 3, "Interval": 5, "Time": 1.5, "StartTime": 0, "EndTime": 60, "Width": 640, "Height": 360}
// SpriteSnapshotConfig
{"Rows": 4, "Columns": 5, "CellWidth": 160, "CellHeight": 90, "Interval": 1}
```

`CoverSnapshot: true` 时把第一张截图设为视频封面。结果：

```json
{"JobId": "…", "VideoId": "…", "SnapshotType": "Normal", "Status": "success",
 "Result": {"Snapshots": [{"Id": 1, "Object": "video/…/snapshot/…-00001.jpg", "Time": 0, "Width": 640, "Height": 360, "Size": 12345, "URL": "http://…?auth_key=…"}]}}
```

---

## 播放

| 动作 | 参数 | 说明 |
|---|---|---|
| `GetPlayInfo` | `VideoId`、`Formats`（`["hls","mp4"]`）、`Definition`、`PlayDomain`、`AuthTimeout`（秒） | 返回 `VideoBase` 与 `PlayInfoList` |
| `GetVideoPlayAuth` | `VideoId`、`AuthTimeout`、`PlayDomain` | 返回 `PlayAuth`（Base64 JSON），供播放器换取播放信息 |

```json
{
  "VideoBase": {"VideoId": "5655…", "Title": "我的视频", "Duration": "6", "Status": "Normal", "CoverURL": "…"},
  "PlayInfoList": [{
    "PlayURL": "http://play-1001.openvod.local/video/5655…/hls_SD/index.m3u8?auth_key=1797877766-yQdN-1001-7e2a…",
    "Format": "hls", "Definition": "SD", "Width": 1280, "Height": 720, "Bitrate": "1.500",
    "Duration": "6", "Size": 1234567, "StreamType": "video", "Encrypt": 0, "Fps": "25", "Codec": "H.264",
    "MasterPlayURL": "http://play-1001.openvod.local/video/5655…/hls.m3u8?auth_key=…"
  }],
  "Total": 3
}
```

- 多码率 HLS：每个档位一条记录，`PlayURL` 指向变体播放列表，`MasterPlayURL` 指向主播放列表（播放器做自适应码率）。
- 尚未转码且源文件可直接播放（mp4 / mov / webm / flv / m3u8 / mkv）时，返回一条 `Definition: Source` 的记录。
- `PlayDomain` 不传时使用账号的第一个可用域名（优先自动开通的 `play-<uid>.<cname_suffix>`）。
- `AuthTimeout` 控制签名有效期，默认 3600 秒。

### PlayAuth 与播放器

`PlayAuth` 解码后是 `{"VideoMeta":{…},"PlayDomainList":[…],"PlayKey":"<ts>-<rand>-<uid>-<md5>","VideoId":"…"}`，
用账号播放密钥签名，默认 1 小时、最长 24 小时。播放器无需 AccessKey 即可换取播放信息：

```
GET /api/playinfo?playauth=<PlayAuth>
```

内置播放器页：`http://<vod>/play?playauth=<PlayAuth>`（Safari 原生 HLS，其他浏览器用 hls.js）。

### URL 鉴权

域名启用 `url_auth` 后，播放地址带 `auth_key=<ts>-<rand>-<uid>-<md5>`，边缘节点按域名配置的类型校验：

| 类型 | 签名原文 |
|---|---|
| a | `md5(path + "-" + ts + "-" + rand + "-" + uid + "-" + key)` |
| b | `md5(path + ts + rand + uid + key)` |
| c | 同 a，`ts` 为十六进制 |

`path` 为 URL 路径（不含查询串），`key` 为账号播放密钥（或 `url_auth` 里自定义的 `key`），`uid` 为账号 ID。
`ts + Timeout` 之后过期。

**HLS 作用域**：边缘节点返回 `.m3u8` 时会改写其中每个相对 URI（分片、变体播放列表、`#EXT-X-KEY` 的 URI），
追加同一个 `auth_key` 和 `auth_path=<被验签的播放列表路径>`。请求带 `auth_path` 时，边缘节点要求
"请求路径等于 `auth_path` 或位于其所在目录之下"，并对 `auth_path` 验签。这样一个签名覆盖整个 HLS 包，
又无法用来访问其他路径。

---

## 回调

| 动作 | 参数 |
|---|---|
| `SetMessageCallback` | `CallbackURL`、`AuthKey`、`EventTypes` |
| `GetMessageCallback` | |

事件类型：`UploadComplete`、`TranscodeComplete`、`SnapshotComplete`、`ImageUploadComplete`、
`FileUploadComplete`、`URLUploadComplete`。`EventTypes` 为空表示订阅全部。

VOD 以 `POST` 推送 JSON：

```
X-OpenVaaS-Timestamp: 1767322445
X-OpenVaaS-Signature: hex(HMAC-SHA1(AuthKey, timestamp + "\n" + body))
X-OpenVaaS-Event: TranscodeComplete
X-VOD-Timestamp: 1767322445
X-VOD-Signature: hex(HMAC-SHA1(AuthKey, timestamp + "|" + body))     # 阿里云兼容写法
```

```json
{"EventType": "TranscodeComplete", "UserId": 1001, "EventTime": "2026-01-02T03:04:05Z", "RequestId": "…",
 "VideoId": "5655…", "TaskId": "…", "Status": "success", "ErrorCode": "", "ErrorMessage": "",
 "StreamInfos": [{"StreamType": "video", "Definition": "SD", "Format": "hls", "Width": 1280, "Height": 720,
                  "Bitrate": 1500000, "Duration": 6, "Size": 1234567, "Encrypt": 0, "FileURL": "http://…"}]}
```

投递失败按指数退避重试，超过上限后放弃。`AuthKey` 在查询接口中以 `******` 返回。

---

## CDN 域名

| 动作 | 参数 |
|---|---|
| `AddVodDomain` | `DomainName`、`SourceType`（`oss` / `self`）、`OriginAddress`、`Description` |
| `UpdateVodDomain` | `DomainName`、`SourceType`、`OriginAddress`、`Description`、`DomainStatus`（`enabled` / `disabled`） |
| `DeleteVodDomain` / `GetVodDomain` | `DomainName` |
| `ListVodDomain` | `DomainName`（模糊）、`DomainStatus`、`PageNo`、`PageSize` |
| `BatchSetVodDomainConfigs` | `DomainNames`（数组或逗号分隔）、`Functions` |
| `DescribeVodDomainConfigs` | `DomainName`、`FunctionNames` |
| `RefreshVodObjectCaches` | `ObjectPath`（完整 URL 或路径）、`ObjectType`（`File` / `Directory`） |
| `PreloadVodObjectCaches` | `ObjectPath` |
| `DescribeVodRefreshTasks` / `DescribeVodPreloadTasks` | `PageNo`、`PageSize` |
| `DescribeVodDomainUsageData` | `DomainName`、`StartTime`、`EndTime` |

域名添加后得到 `Cname`（`<域名>.<cname_suffix>`），把域名 CNAME 到该地址（或在本地写入 hosts）即可由边缘节点按 Host 路由。
`oss` 源站回源到账号的对象桶，`self` 回源到 `OriginAddress`。

`Functions` 的格式：

```json
[{"functionArgs": [{"argName": "url_auth", "argValue": "{\"type\":\"a\",\"ttl\":3600}"}]}]
```

| functionName | argValue | 说明 |
|---|---|---|
| `cache_expired` | `[{"type":"suffix","content":"ts","ttl":2592000},{"type":"path","content":"/video/","ttl":3600},{"type":"all","content":"","ttl":86400}]` | 按后缀 / 路径前缀 / 默认，首条命中生效；`ttl` 为 0 不缓存 |
| `url_auth` | `{"type":"a","key":"","ttl":3600}` | `key` 为空时使用账号播放密钥 |
| `referer_white_list` / `referer_black_list` | `{"allow_empty":"true","refer_list":["*.example.com"]}` | 支持 `*` 通配 |
| `ignore_query_string` | `on` / `off` | 缓存键是否忽略查询串 |
| `cors` | `on` / `off` | 浏览器跨域播放 |
| `set_resp_header` | `{"X-Foo":"bar"}` | 追加响应头 |
| `https` | `on` / `off` | 播放地址是否使用 https |
| `origin` | JSON 对象 | 自建源站扩展配置 |

`argValue` 为 `off` 或空串表示关闭该功能。新域名的默认配置：缓存规则（ts 30 天、m3u8 1 小时、mp4 7 天、图片 30 天、默认 1 天）、
`url_auth` a 类型 3600 秒、`cors` 开。

刷新与预热任务会下发给边缘节点执行，全部节点确认后任务状态变为 `success`。
用量按小时聚合：`DomainUsageDataList: [{TimeStamp, Flow, Count, HitBytes, HitRate}]`。

---

## 播放密钥与用量

| 动作 | 参数 | 说明 |
|---|---|---|
| `DescribeVodPlayerAccessKey` | | 返回账号播放密钥（URL 鉴权与 PlayAuth 使用） |
| `SetVodPlayerAccessKey` | `AccessKey`（16–128 字符） | 轮换播放密钥 |
| `DescribeVodUsageData` | `StartTime`、`EndTime` | 按天返回 `StorageBytes`、`TranscodeSeconds`、`CDNTrafficBytes`、`CDNRequests` |

配额（`quota.storage_bytes`、`quota.transcode_seconds`）超限时返回 `QuotaExceeded.Storage` / `QuotaExceeded.Transcode`。

---

## 图片与辅助文件

| 动作 | 参数 |
|---|---|
| `GetImageInfo` | `ImageId` → `ImageInfo{ImageId, Title, Description, CategoryId, Tags, URL, Size, Width, Height, Format, CreationTime, ModificationTime}` |
| `UpdateImageInfo` | `ImageId`、`Title`、`Description`、`CategoryId`、`Tags` |
| `DeleteImage` / `ListImages` | `ImageId` / `CategoryId`、`PageNo`、`PageSize` |
| `GetAttachedFileInfo` | `FileId` |
| `ListAttachedFiles` | `VideoId`、`PageNo`、`PageSize` |
| `UpdateAttachedFileInfo` | `FileId`、`Title`、`VideoId` |
| `DeleteAttachedFiles` | `FileIds` |

---

## 用户与访问密钥

与 [MPS](API-MPS.md#用户与访问密钥) 相同（`CreateUser`、`GetUser`、`ListUsers`、`UpdateUser`、`DeleteUser`、
`CreateAccessKey`、`ListAccessKeys`、`UpdateAccessKey`、`DeleteAccessKey`）。VOD 在 `CreateUser` 时自动为新账号开通：
对象桶、MPS 回调流水线、默认播放域名、默认转码模板组。

---

## 对象路径约定

| 内容 | 路径 |
|---|---|
| 源文件 | `video/<videoId>/source.<ext>` |
| 单文件转码产物 | `video/<videoId>/<Definition>.<ext>` |
| 多码率 HLS | 主播放列表 `video/<videoId>/hls.m3u8`；变体 `video/<videoId>/hls_<Definition>/index.m3u8` + `00000.ts`… |
| 单码率 HLS | `video/<videoId>/<Definition>.m3u8` + `<Definition>-00000.ts`… |
| HLS 加密密钥 | 与播放列表同目录的 `enc.key` |
| 截图 / 雪碧图 | `video/<videoId>/snapshot/<jobId>-00001.jpg` / `video/<videoId>/snapshot/sprite-<jobId>.jpg` |
| 图片 / 辅助文件 | `image/<imageId>.<ext>` / `attached/<fileId>.<ext>` |

每个账号一个桶（`ovod-<userId>`），桶内路径即 CDN 路径。

---

## 错误码

除与 MPS 相同的通用错误外，VOD 还有：

| Code | HTTP | 含义 |
|---|---|---|
| `InvalidVideo.NotFound` / `InvalidImageId.NotFound` / `InvalidFileId.NotFound` | 404 | 媒资不存在或不属于当前账号 |
| `InvalidVideo.Status` | 409 | 视频尚未上传完成，或工作流未激活 |
| `InvalidCategoryId.NotFound` / `InvalidCategory.NotEmpty` | 404 / 409 | 分类不存在 / 非空 |
| `InvalidTranscodeTemplateGroupId.NotFound` / `InvalidWatermarkId.NotFound` | 404 | 模板或水印不存在 |
| `InvalidTaskId.NotFound` / `InvalidSnapshotJobId.NotFound` / `InvalidUploadJobId.NotFound` | 404 | 任务不存在 |
| `InvalidDomainName.NotFound` / `EntityAlreadyExists.Domain` | 404 / 409 | 域名不存在 / 已被添加 |
| `InvalidUploadId.NotFound` / `InvalidUpload.Status` / `InvalidUpload.ObjectNotFound` / `InvalidUpload.PartNotFound` | 404 / 409 | 上传凭证或分片问题 |
| `QuotaExceeded.Storage` / `QuotaExceeded.Transcode` | 403 | 超出配额 |
| `EntityTooLarge` | 413 | 上传超过大小上限 |

调用 MPS 失败时，错误码沿用 MPS 的 `Code`，消息前缀为 `mps: `。
