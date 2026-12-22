# VOD 接口参考（生成）

> 本文件由 `go run ./cmd/openvaas-apidoc -write` 从 Go 契约类型生成，请勿手改。
> 完整接入流程与示例见 [API-VOD.md](API-VOD.md)。

- 服务：VOD，版本 `2017-03-21`
- 本页列出已生成 SDK 的点播接口。支持 HTTP POST 表单或 GET 查询串，使用 V1 签名。
- 公共参数包括 `Action`、`Version`、`AccessKeyId`、`Signature`、`SignatureNonce` 和 `Timestamp`。使用用户访问密钥签名，请求在该用户账号下执行。

## 动作

### Jobs

#### ListSnapshotJob

Lists snapshot jobs, optionally filtered by video.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 否 | Omit to list jobs for all videos of the signed account. |
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `SnapshotJobList` | SnapshotJobDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### SubmitSnapshotJob

Submits a snapshot or sprite job.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |
| `SnapshotType` | string | 否 |  |
| `Count` | integer | 否 |  |
| `Interval` | number | 否 |  |
| `CoverSnapshot` | boolean | 否 |  |
| `NormalSnapshotConfig` | map<string, any> | 否 |  |
| `SpriteSnapshotConfig` | map<string, any> | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `JobId` | string |  |
| `VideoId` | string |  |

#### SubmitTranscodeJobs

Submits a transcode job for a video.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |
| `TemplateGroupId` | integer \| string | 是 |  |
| `EncryptConfig.EncryptType` | string | 否 | EncryptType: HLS (AES-128 standard encryption) |
| `WatermarkData` | WatermarkRef[] | 否 |  |
| `UserData` | string | 否 |  |
| `Priority` | integer | 否 | MPS pipeline priority from 0 (lowest) to 9 (highest). |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTaskList` | TaskRef[] |  |

### Other

#### AddCategory

Creates a category.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `ParentId` | integer \| string | 否 |  |
| `CategoryName` | string | 是 |  |
| `SortValue` | integer | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Category` | Category |  |

#### AddVodDomain

Adds a CDN acceleration domain.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `DomainName` | string | 是 |  |
| `SourceType` | string | 否 |  |
| `OriginAddress` | string | 否 |  |
| `Description` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Domain` | DomainDTO |  |

#### AddWatermark

Creates a watermark template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 是 |  |
| `WatermarkConfig.TemplateId` | integer \| string | 否 | TemplateID optionally references a stored watermark template. |
| `WatermarkConfig.Type` | string | 否 | Type: Text \| Image |
| `WatermarkConfig.Content` | string | 否 | Content: the text, or the object key of the image inside the job's bucket. |
| `WatermarkConfig.Position` | string | 否 | TopLeft \| TopRight \| BottomLeft \| BottomRight \| Center |
| `WatermarkConfig.OffsetX` | integer | 否 |  |
| `WatermarkConfig.OffsetY` | integer | 否 |  |
| `WatermarkConfig.Opacity` | number | 否 | 0..1, default 1 |
| `WatermarkConfig.Width` | integer | 否 | image width |
| `WatermarkConfig.Height` | integer | 否 | image height |
| `WatermarkConfig.FontSize` | integer | 否 |  |
| `WatermarkConfig.FontColor` | string | 否 |  |
| `WatermarkConfig.FontFile` | string | 否 |  |
| `WatermarkConfig.StartTime` | number | 否 | StartTime / Duration in seconds; 0 means the whole video. |
| `WatermarkConfig.Duration` | number | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `WatermarkId` | string |  |
| `Watermark` | WatermarkDTO |  |

#### BatchSetVodDomainConfigs

Sets configuration functions on one or more domains.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `DomainNames` | string[] | 是 |  |
| `Functions` | FunctionSpec[] | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `DomainNames` | string[] |  |

#### DeleteAttachedFiles

Deletes attached files.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `FileIds` | string[] | 是 | 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `FileIds` | string[] |  |

#### DeleteCategory

Deletes an empty category.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `CategoryId` | integer | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `CategoryId` | integer |  |

#### DeleteImage

Deletes an image.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `ImageId` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `ImageId` | string |  |

#### DeleteVodDomain

Removes a CDN domain.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `DomainName` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `DomainName` | string |  |

#### DeleteWatermark

Deletes a watermark template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WatermarkId` | integer \| string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `WatermarkId` | string |  |

#### DescribeOperationLogs

Queries the operation logs: time, user, access key, action, source IP, request id, status, error code, duration and a summary of the parameters (credentials are masked).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `ActionName` | string | 否 | Optional exact action name. |
| `Status` | string | 否 | Success, Fail or All. |
| `StartTime` | string | 否 | RFC3339, inclusive. |
| `EndTime` | string | 否 | RFC3339, inclusive. |
| `PageNo` | integer | 否 |  |
| `PageSize` | integer | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `OperationLogs` | Entry[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### DescribeVodDomainConfigs

Queries the configuration of a domain.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `DomainName` | string | 是 |  |
| `FunctionNames` | string[] | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `DomainConfigList` | DomainConfigDTO[] |  |

#### DescribeVodDomainUsageData

Queries hourly traffic of a domain.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `DomainName` | string | 是 |  |
| `StartTime` | string | 否 | Inclusive start of the interval in RFC3339. |
| `EndTime` | string | 否 | End of the interval in RFC3339. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `DomainUsageDataList` | DomainUsageDTO[] |  |

#### DescribeVodPreloadTasks

Lists cache preload tasks.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `PreloadTaskList` | RefreshTaskDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### DescribeVodRefreshTasks

Lists cache refresh tasks.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `RefreshTaskList` | RefreshTaskDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### DescribeVodUsageData

Queries the daily usage of the user (storage, transcode, CDN).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `StartTime` | string | 否 | Inclusive start of the interval in RFC3339. |
| `EndTime` | string | 否 | End of the interval in RFC3339. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `UsageDataList` | UsageDTO[] |  |

#### GetAttachedFileInfo

Queries an attached file.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `FileId` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `AttachedFileInfo` | AttachedFileDTO |  |

#### GetCategories

Lists root categories with their sub-categories, or the sub-categories of one category.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `CategoryId` | integer | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `CategoryList` | Category[] |  |
| `Total` | integer |  |

#### GetImageInfo

Queries an image.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `ImageId` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `ImageInfo` | ImageDTO |  |

#### GetMediaInfo

Queries a media asset with its source and transcode information.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `MediaId` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaInfo` | MediaDTO |  |

#### GetMessageCallback

Queries the callback configuration of the user.

身份：用户

无参数。

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MessageCallback` | MessageCallback |  |

#### GetTranscodeTask

Queries a transcode task.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TaskId` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTask` | TranscodeTaskDTO |  |

#### GetVodDomain

Queries a CDN domain.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `DomainName` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Domain` | DomainDTO |  |

#### GetVodOverview

Returns current account inventory, activity, quotas and consumption.

身份：用户

无参数。

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `VideoCount` | integer | Non-deleted videos, including pending uploads. |
| `PendingUploads` | integer |  |
| `ActiveJobs` | integer | Transcode and snapshot jobs that have not reached a terminal state. |
| `StorageBytes` | integer | Current total for source files, renditions, images and attachments. |
| `StorageQuotaBytes` | integer | Zero means unlimited. |
| `TranscodeSeconds` | number | Total output duration for the current month in UTC. |
| `TranscodeQuotaSeconds` | integer | Zero means unlimited. |
| `EnabledDomains` | integer |  |
| `FailedCallbacks` | integer |  |

#### GetWatermark

Queries a watermark template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WatermarkId` | integer \| string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Watermark` | WatermarkDTO |  |

#### ListAttachedFiles

Lists attached files.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 否 |  |
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `AttachedFileList` | AttachedFileDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### ListImages

Lists images.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `CategoryId` | integer | 否 |  |
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `ImageList` | ImageDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### ListTranscodeTask

Lists transcode tasks, optionally filtered by video.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 否 | Omit to list jobs for all videos of the signed account. |
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTaskList` | TranscodeTaskDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### ListVodCallbacks

Lists event deliveries for this account without their payloads.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Status` | string | 否 | Pending, Success or Failed. Omit to list every status. |
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `CallbackList` | CallbackInfo[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### ListVodDomain

Lists CDN domains.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `DomainName` | string | 否 |  |
| `DomainStatus` | string | 否 |  |
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `DomainList` | DomainDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### ListWatermark

Lists watermark templates.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `WatermarkList` | WatermarkDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### PreloadVodObjectCaches

Preloads objects into edge caches.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `ObjectPath` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `PreloadTaskId` | string |  |
| `ObjectPath` | string |  |

#### RefreshVodObjectCaches

Refreshes cached objects (File) or purges a directory (Directory).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `ObjectPath` | string | 是 |  |
| `ObjectType` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `RefreshTaskId` | string |  |
| `ObjectPath` | string |  |

#### RetryVodCallback

Requeues one failed callback at the current endpoint with its original event ID.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `CallbackId` | integer \| string | 是 | ID of a failed delivery from ListVodCallbacks. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `CallbackId` | string |  |

#### SearchMedia

Searches media by keyword (Title, or the Match parameter) with optional status and category filters.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Title` | string | 否 |  |
| `Match` | string | 否 |  |
| `Status` | string | 否 |  |
| `CategoryId` | integer | 否 |  |
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaList` | MediaDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### SetMessageCallback

Configures the callback endpoint of the user.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `CallbackURL` | string | 否 | HTTPS notification endpoint. An empty URL disables delivery. |
| `AuthKey` | string | 否 |  |
| `EventTypes` | string[] | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |

#### UpdateAttachedFileInfo

Updates the metadata of an attached file.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `FileId` | string | 是 |  |
| `Title` | string | 否 |  |
| `VideoId` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `AttachedFileInfo` | AttachedFileDTO |  |

#### UpdateCategory

Updates a category.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `CategoryId` | integer \| string | 是 |  |
| `CategoryName` | string | 否 |  |
| `SortValue` | integer | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Category` | Category |  |

#### UpdateImageInfo

Updates the metadata of an image.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `ImageId` | string | 是 |  |
| `Title` | string | 否 |  |
| `Description` | string | 否 |  |
| `CategoryId` | integer \| string | 否 |  |
| `Tags` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `ImageInfo` | ImageDTO |  |

#### UpdateVodDomain

Updates a CDN domain.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `DomainName` | string | 是 |  |
| `SourceType` | string | 否 |  |
| `OriginAddress` | string | 否 |  |
| `Description` | string | 否 |  |
| `DomainStatus` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Domain` | DomainDTO |  |

#### UpdateWatermark

Updates a watermark template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WatermarkId` | integer \| string | 是 |  |
| `Name` | string | 否 |  |
| `WatermarkConfig.TemplateId` | integer \| string | 否 | TemplateID optionally references a stored watermark template. |
| `WatermarkConfig.Type` | string | 否 | Type: Text \| Image |
| `WatermarkConfig.Content` | string | 否 | Content: the text, or the object key of the image inside the job's bucket. |
| `WatermarkConfig.Position` | string | 否 | TopLeft \| TopRight \| BottomLeft \| BottomRight \| Center |
| `WatermarkConfig.OffsetX` | integer | 否 |  |
| `WatermarkConfig.OffsetY` | integer | 否 |  |
| `WatermarkConfig.Opacity` | number | 否 | 0..1, default 1 |
| `WatermarkConfig.Width` | integer | 否 | image width |
| `WatermarkConfig.Height` | integer | 否 | image height |
| `WatermarkConfig.FontSize` | integer | 否 |  |
| `WatermarkConfig.FontColor` | string | 否 |  |
| `WatermarkConfig.FontFile` | string | 否 |  |
| `WatermarkConfig.StartTime` | number | 否 | StartTime / Duration in seconds; 0 means the whole video. |
| `WatermarkConfig.Duration` | number | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Watermark` | WatermarkDTO |  |

### Templates

#### CreateTranscodeTemplateGroup

Creates a transcode template group (mirrored to MPS).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 是 |  |
| `TranscodeTemplateList` | GroupTemplate[] | 是 |  |
| `IsDefault` | boolean | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplateGroupId` | string |  |
| `TranscodeTemplateGroup` | TemplateGroupDTO |  |

#### DeleteTranscodeTemplateGroup

Deletes a transcode template group.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TranscodeTemplateGroupId` | integer \| string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplateGroupId` | string |  |

#### GetTranscodeTemplateGroup

Queries a transcode template group.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TranscodeTemplateGroupId` | integer \| string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplateGroup` | TemplateGroupDTO |  |

#### ListTranscodeTemplateGroups

Lists transcode template groups.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplateGroupList` | TemplateGroupDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### UpdateTranscodeTemplateGroup

Updates a transcode template group.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TranscodeTemplateGroupId` | integer \| string | 是 |  |
| `Name` | string | 否 |  |
| `TranscodeTemplateList` | GroupTemplate[] | 否 |  |
| `IsDefault` | boolean | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplateGroup` | TemplateGroupDTO |  |

### Uploads

#### CreateUploadAttachedFile

Registers an attached file and returns an upload credential.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Title` | string | 否 |  |
| `FileName` | string | 否 |  |
| `FileExt` | string | 否 |  |
| `VideoId` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `FileId` | string |  |
| `UploadAddress` | string |  |
| `UploadAuth` | string |  |

#### CreateUploadImage

Registers an image and returns an upload credential.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Title` | string | 否 |  |
| `ImageExt` | string | 否 |  |
| `FileName` | string | 否 |  |
| `Description` | string | 否 |  |
| `Tags` | string | 否 |  |
| `CategoryId` | integer \| string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `ImageId` | string |  |
| `UploadAddress` | string |  |
| `UploadAuth` | string |  |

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
| `FileSize` | integer | Expected file length when provided on the original upload request. |
| `UploadedParts` | UploadedPart[] | On refresh, reuse parts only if both size and digest match the local slice. |

#### GetURLUploadInfo

Queries URL pull upload jobs.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UploadJobIds` | string[] | 是 | 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `URLUploadInfoList` | URLUploadInfo[] |  |

#### ListURLUploadJobs

Lists URL pull jobs, omitting query parameters from source URLs.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UploadJobId` | string | 否 | Optional exact job ID. |
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `URLUploadInfoList` | URLUploadInfo[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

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
| `FileSize` | integer | Expected file length when provided on the original upload request. |
| `UploadedParts` | UploadedPart[] | On refresh, reuse parts only if both size and digest match the local slice. |

#### UploadMediaByURL

Pulls videos from URLs into the media library.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UploadURLs` | UploadURL[] | 是 |  |
| `TemplateGroupId` | integer \| string | 否 |  |
| `UserData` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `UploadJobIds` | string[] |  |

### Videos

#### DeleteVideo

Deletes a video and its objects.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `VideoId` | string |  |

#### DeleteVideos

Deletes several videos.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoIds` | string[] | 是 | 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `VideoIds` | string[] |  |

#### DescribeVodPlayerAccessKey

Returns the play key used for URL authentication.

身份：用户

无参数。

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `AccessKey` | string |  |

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

#### GetVideoInfos

Queries several videos.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoIds` | string[] | 是 | Up to 20 video IDs. 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `VideoList` | VideoDTO[] |  |

#### GetVideoPlayAuth

Returns a PlayAuth token for player SDKs.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |
| `AuthTimeout` | integer | 否 |  |
| `PlayDomain` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `PlayAuth` | string |  |
| `VideoId` | string |  |

#### ListVideos

Lists videos.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Status` | string | 否 | Uploading, Normal, Transcoding or Blocked. |
| `CategoryId` | integer | 否 |  |
| `StartTime` | string | 否 | Inclusive start of the interval in RFC3339. |
| `EndTime` | string | 否 | End of the interval in RFC3339. |
| `SortBy` | string | 否 |  |
| `PageNo` | integer | 否 | One-based page number, default 1. |
| `PageSize` | integer | 否 | Items per page, 1 to 100, default 20. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `VideoList` | VideoDTO[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### SetVodPlayerAccessKey

Rotates the play key used for URL authentication.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `AccessKey` | string | 是 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |

#### UpdateVideoInfo

Updates the metadata of a video.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoId` | string | 是 |  |
| `Title` | string | 否 |  |
| `Description` | string | 否 |  |
| `CategoryId` | integer \| string | 否 |  |
| `Tags` | string | 否 |  |
| `CoverURL` | string | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Video` | VideoDTO |  |

## 类型

### Entry

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserId` | integer | 是 |  |
| `AccessKeyId` | string | 是 |  |
| `Role` | string | 是 |  |
| `Action` | string | 是 |  |
| `RequestId` | string | 是 |  |
| `ClientIp` | string | 是 |  |
| `Status` | integer | 是 |  |
| `Code` | string | 否 |  |
| `DurationMs` | integer | 是 |  |
| `Params` | string | 否 |  |
| `CreateTime` | time | 是 |  |

### Audio

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Codec` | string | 否 | Codec: AAC \| MP3 \| AC3 \| Opus \| Copy \| None |
| `Profile` | string | 否 | Profile: aac_low \| aac_he \| ... |
| `Bitrate` | string | 否 | kbps |
| `SampleRate` | string | 否 |  |
| `Channels` | string | 否 |  |
| `Tracks` | string | 否 | Tracks: all (default; every audio track of the source is kept) \| first (only the first track). |
| `Remove` | boolean | 否 | Remove: drop the audio stream. |

### Video

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Codec` | string | 否 | Codec: H.264 \| H.265 \| VP9 \| VP8 \| AV1 \| MPEG4 \| Copy \| None |
| `Profile` | string | 否 | Profile: baseline \| main \| high \| high10 \| ... (encoder specific) |
| `Level` | string | 否 |  |
| `Bitrate` | string | 否 | Bitrate in kbps, e.g. "800". |
| `Crf` | string | 否 | Crf: constant rate factor (used when Bitrate is empty). |
| `Width` | integer | 否 | Width / Height in pixels. 0 keeps the source dimension. |
| `Height` | integer | 否 |  |
| `LongMode` | string | 否 | LongMode / ShortMode: auto \| long \| short. They select which side a single given dimension applies to. |
| `ShortMode` | string | 否 |  |
| `Fps` | string | 否 | Fps: frame rate, e.g. "25" or "29.97". |
| `Gop` | string | 否 | Gop: keyframe interval in frames. |
| `Preset` | string | 否 | Preset: encoder speed preset (x264/x265). |
| `PixFmt` | string | 否 |  |
| `Bufsize` | string | 否 |  |
| `Maxrate` | string | 否 |  |
| `Minrate` | string | 否 |  |
| `Bframes` | string | 否 |  |
| `Rotate` | string | 否 | Rotate: auto \| 90 \| 180 \| 270 |
| `Deinterlace` | string | 否 | Deinterlace: auto (default; deinterlace when the source is interlaced) \| on \| off. |
| `HDR` | string | 否 | HDR: empty for an SDR output (an HDR source is tone mapped to BT.709) \| HDR10 \| HLG (keep the source's HDR and its tags; needs a 10-bit capable encoder). |
| `Remove` | boolean | 否 | Remove: drop the video stream (audio only output). |

### Watermark

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TemplateId` | integer \| string | 否 | TemplateID optionally references a stored watermark template. |
| `Type` | string | 否 | Type: Text \| Image |
| `Content` | string | 否 | Content: the text, or the object key of the image inside the job's bucket. |
| `Position` | string | 否 | TopLeft \| TopRight \| BottomLeft \| BottomRight \| Center |
| `OffsetX` | integer | 否 |  |
| `OffsetY` | integer | 否 |  |
| `Opacity` | number | 否 | 0..1, default 1 |
| `Width` | integer | 否 | image width |
| `Height` | integer | 否 | image height |
| `FontSize` | integer | 否 |  |
| `FontColor` | string | 否 |  |
| `FontFile` | string | 否 |  |
| `StartTime` | number | 否 | StartTime / Duration in seconds; 0 means the whole video. |
| `Duration` | number | 否 |  |

### AttachedFileDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `FileId` | string | 是 |  |
| `VideoId` | string | 是 |  |
| `Title` | string | 是 |  |
| `FileName` | string | 是 |  |
| `FileExt` | string | 是 |  |
| `URL` | string | 是 |  |
| `Size` | integer | 是 |  |
| `Status` | string | 是 |  |
| `CreationTime` | time | 是 |  |
| `ModificationTime` | time | 是 |  |

### CallbackInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `CallbackId` | string | 是 |  |
| `EventType` | string | 是 |  |
| `EventId` | string | 是 | RequestId in the event body. Remains stable through retries. |
| `VideoId` | string | 否 |  |
| `Status` | string | 是 |  |
| `Attempts` | integer | 是 |  |
| `ErrorMessage` | string | 否 |  |
| `CreationTime` | time | 是 |  |
| `ModificationTime` | time | 是 |  |

### Category

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `CategoryId` | integer | 是 |  |
| `ParentId` | integer | 是 |  |
| `CategoryName` | string | 是 |  |
| `Level` | integer | 是 |  |
| `SortValue` | integer | 是 |  |
| `CreationTime` | time | 是 |  |
| `ModificationTime` | time | 是 |  |
| `SubCategories` | Category[] | 否 |  |

### DomainConfigDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `FunctionName` | string | 是 |  |
| `ConfigId` | string | 是 |  |
| `Status` | string | 是 |  |
| `FunctionArgs` | FunctionArg[] | 否 |  |

### DomainDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `DomainName` | string | 是 |  |
| `Cname` | string | 是 |  |
| `DomainStatus` | string | 是 |  |
| `SourceType` | string | 是 |  |
| `OriginAddress` | string | 是 |  |
| `Description` | string | 是 |  |
| `GmtCreated` | time | 是 |  |
| `GmtModified` | time | 是 |  |
| `UserId` | integer | 是 |  |

### DomainUsageDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TimeStamp` | string | 是 |  |
| `Flow` | integer | 是 |  |
| `Count` | integer | 是 |  |
| `HitBytes` | integer | 是 |  |
| `HitRate` | number | 是 |  |

### EncryptConfig

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `EncryptType` | string | 否 | EncryptType: HLS (AES-128 standard encryption) |

### FunctionArg

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `argName` | string | 否 |  |
| `argValue` | string | 否 |  |

### FunctionSpec

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `functionArgs` | FunctionArg[] | 否 |  |

### GroupTemplate

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `AdjDarMethod` | string | 否 | Fit within the target resolution (none), pad, crop or stretch. Omission keeps MPS padding. |
| `Definition` | string | 否 |  |
| `Container` | string | 否 |  |
| `Video` | Video | 否 |  |
| `Audio` | Audio | 否 |  |
| `MuxConfig` | MuxConfig | 否 |  |
| `WatermarkIds` | string[] | 否 |  |
| `EncryptConfig` | EncryptConfig | 否 |  |
| `MpsTemplateId` | integer | 否 | MpsTemplateID is the id of the mirrored MPS transcode template. |

### ImageDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `ImageId` | string | 是 |  |
| `Title` | string | 是 |  |
| `Description` | string | 是 |  |
| `CategoryId` | integer | 是 |  |
| `Tags` | string | 是 |  |
| `URL` | string | 是 |  |
| `Size` | integer | 是 |  |
| `Width` | integer | 是 |  |
| `Height` | integer | 是 |  |
| `Format` | string | 是 |  |
| `CreationTime` | time | 是 |  |
| `ModificationTime` | time | 是 |  |

### MediaDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `MediaId` | string | 是 |  |
| `MediaType` | string | 是 |  |
| `Title` | string | 是 |  |
| `Description` | string | 是 |  |
| `CategoryId` | integer | 是 |  |
| `CategoryName` | string | 否 |  |
| `Tags` | string | 是 |  |
| `Status` | string | 是 |  |
| `CoverURL` | string | 是 |  |
| `Duration` | string | 是 |  |
| `CreationTime` | time | 是 |  |
| `ModificationTime` | time | 是 |  |
| `SourceInfo` | SourceInfo \| null | 否 |  |
| `TranscodeInfo` | TranscodeInfo \| null | 否 |  |

### MessageCallback

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `CallbackURL` | string | 是 |  |
| `AuthKey` | string | 是 |  |
| `EventTypes` | string[] | 否 |  |
| `MNSQueueName` | string | 是 |  |

### MuxConfig

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Segment` | {Duration: string} | 否 |  |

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

### RefreshTaskDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TaskId` | string | 是 |  |
| `ObjectPath` | string | 是 |  |
| `ObjectType` | string | 是 |  |
| `DomainName` | string | 是 |  |
| `Status` | string | 是 |  |
| `CreationTime` | time | 是 |  |
| `ProcessRate` | string | 是 |  |

### SnapshotDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Id` | integer | 是 |  |
| `Object` | string | 是 |  |
| `Time` | number | 是 |  |
| `Width` | integer | 是 |  |
| `Height` | integer | 是 |  |
| `Size` | integer | 是 |  |
| `URL` | string | 是 |  |

### SnapshotJobDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `JobId` | string | 是 |  |
| `VideoId` | string | 是 |  |
| `SnapshotType` | string | 是 |  |
| `Status` | string | 是 |  |
| `CreationTime` | time | 是 |  |
| `ErrorMessage` | string | 是 |  |
| `Result` | SnapshotResult \| null | 否 |  |

### SnapshotResult

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Snapshots` | SnapshotDTO[] | 否 |  |
| `Sprite` | SpriteDTO \| null | 否 |  |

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

### SpriteDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Object` | string | 是 |  |
| `URL` | string | 是 |  |
| `Rows` | integer | 是 |  |
| `Cols` | integer | 是 |  |
| `Count` | integer | 是 |  |
| `Interval` | number | 是 |  |
| `CellWidth` | integer | 是 |  |
| `CellHeight` | integer | 是 |  |
| `Frames` | SpriteFrameDTO[] | 否 |  |

### SpriteFrameDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Id` | integer | 是 |  |
| `Time` | number | 是 |  |
| `X` | integer | 是 |  |
| `Y` | integer | 是 |  |

### TaskRef

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TaskId` | string | 是 |  |
| `VideoId` | string | 是 |  |

### TemplateGroupDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TranscodeTemplateGroupId` | string | 是 |  |
| `Name` | string | 是 |  |
| `IsDefault` | boolean | 是 |  |
| `CreationTime` | time | 是 |  |
| `ModificationTime` | time | 是 |  |
| `TranscodeTemplateList` | GroupTemplate[] | 否 |  |

### TranscodeInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TranscodeStreamInfos` | TranscodeStreamInfo[] | 否 |  |

### TranscodeStreamInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `StreamType` | string | 是 |  |
| `Definition` | string | 是 |  |
| `Format` | string | 是 |  |
| `Codec` | string | 是 |  |
| `Width` | integer | 是 |  |
| `Height` | integer | 是 |  |
| `Bitrate` | integer | 是 |  |
| `Fps` | string | 是 |  |
| `Duration` | string | 是 |  |
| `Size` | integer | 是 |  |
| `Encrypt` | integer | 是 |  |
| `PlayURL` | string | 是 |  |
| `FileURL` | string | 是 |  |
| `CreationTime` | time | 是 |  |

### TranscodeTaskDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TaskId` | string | 是 |  |
| `VideoId` | string | 是 |  |
| `TemplateGroupId` | string | 是 |  |
| `Status` | string | 是 |  |
| `CreationTime` | time | 是 |  |
| `ErrorCode` | string | 是 |  |
| `ErrorMessage` | string | 是 |  |
| `UserData` | string | 是 |  |
| `CompleteTime` | time \| null | 否 |  |

### URLUploadInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UploadJobId` | string | 是 |  |
| `SourceURL` | string | 是 |  |
| `Title` | string | 是 |  |
| `Status` | string | 是 |  |
| `VideoId` | string | 是 |  |
| `ErrorCode` | string | 是 |  |
| `ErrorMessage` | string | 是 |  |
| `CreationTime` | time | 是 |  |
| `FinishTime` | time | 是 |  |

### UploadURL

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `SourceURL` | string | 是 |  |
| `Title` | string | 否 |  |
| `FileName` | string | 否 |  |
| `CategoryId` | integer \| string | 否 |  |
| `Tags` | string | 否 |  |
| `Description` | string | 否 |  |
| `CoverURL` | string | 否 |  |
| `TemplateGroupId` | integer \| string | 否 |  |

### UploadedPart

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PartNumber` | integer | 是 | One-based part number. |
| `Size` | integer | 是 | Number of bytes stored for this part. |
| `SHA256` | string | 是 | Lowercase hexadecimal SHA-256 digest of the stored bytes. |

### UsageDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Date` | string | 是 |  |
| `StorageBytes` | integer | 是 |  |
| `TranscodeSeconds` | number | 是 |  |
| `CDNTrafficBytes` | integer | 是 |  |
| `CDNRequests` | integer | 是 |  |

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
| `SourceInfo` | SourceInfo | 否 |  |

### WatermarkDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WatermarkId` | string | 是 |  |
| `Name` | string | 是 |  |
| `WatermarkConfig` | Watermark | 是 |  |
| `CreationTime` | time | 是 |  |
| `ModificationTime` | time | 是 |  |

### WatermarkRef

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WatermarkId` | integer \| string | 是 |  |
