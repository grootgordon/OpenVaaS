# MPS 接口参考（生成）

> 本文件由 `go run ./cmd/openvaas-apidoc -write` 从 Go 契约类型生成，请勿手改。
> 完整接入流程与示例见 [API-MPS.md](API-MPS.md)。

- 服务：MPS，版本 `2014-06-18`
- 协议：HTTP POST（表单参数）或 GET（查询串），V1 签名；对象与数组参数可写成扁平字段（`Input.Bucket`、`Outputs.1.OutputObject`）或 JSON 字符串
- 时间：`yyyy-MM-ddTHH:mm:ssZ`（UTC）；资源 ID 是字符串，`PipelineId` 与模板 ID 入参同时接受数字
- 公共参数包括 `Action`、`Version`、`AccessKeyId`、`Signature`、`SignatureNonce` 和 `Timestamp`。使用用户访问密钥签名，请求在该用户账号下执行。

## 动作

### Buckets

#### DeleteBucket

Unregisters a bucket. Objects in the bucket are not deleted.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Bucket` | string | 是 | Bucket is the bucket to unregister. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Bucket` | string |  |

#### DisableBucket

Disables a bucket: jobs can no longer reference it.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Bucket` | string | 是 | Bucket is the bucket to disable. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Bucket` | Bucket |  |

#### EnableBucket

Enables a bucket again.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Bucket` | string | 是 | Bucket is the bucket to enable. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Bucket` | Bucket |  |

#### ListBuckets

Lists the buckets of the user.

身份：用户

无参数。

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `BucketList` | Bucket[] |  |

#### RegisterBucket

Registers a bucket in the user's own S3 compatible storage. The endpoint must be in the platform allowlist; the credentials are stored encrypted and probed (write, read, list, delete) before the bucket is accepted.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Bucket` | string | 是 | Bucket is the bucket name. It is unique within the user's account. |
| `Endpoint` | string | 是 | Endpoint is the S3 compatible endpoint (host or host:port). It must be in the platform's allowlist. |
| `Region` | string | 否 | Region is the storage region; the endpoint's default when omitted. |
| `AccessKey` | string | 是 | AccessKey is the access key id of the user's storage. |
| `SecretKey` | string | 是 | SecretKey is the secret of the user's storage. It is stored encrypted and never returned. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Bucket` | Bucket |  |

#### UpdateBucketCredentials

Replaces the credentials of a bucket in the user's own storage; the new credentials are probed before they are stored.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Bucket` | string | 是 | Bucket is the bucket to update. |
| `AccessKey` | string | 是 | AccessKey is the new access key id. |
| `SecretKey` | string | 是 | SecretKey is the new secret. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Bucket` | Bucket |  |

#### ValidateBucket

Runs the compatibility probe of a bucket again and records the result.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Bucket` | string | 是 | Bucket is the bucket to probe. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Bucket` | Bucket |  |

### Jobs

#### CancelJob

Cancels a job.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `JobId` | string | 是 | JobId is the job to cancel. A waiting job is canceled at once; a running job is stopped by its worker. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `JobId` | string |  |
| `State` | string |  |

#### GetJobStatistics

Counts jobs by state and daily submissions over the last seven days.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TimeZone` | string | 否 | TimeZone is an IANA time zone, such as Asia/Shanghai. Defaults to UTC. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `States` | map<string, integer> | States counts all jobs by their current state. |
| `Daily` | DailyJobCount[] | Daily lists submissions on each of the last seven days, oldest first. |

#### ListJobs

Lists jobs of the user (newest first).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `State` | string | 否 | State filters by job state: Submitted, Transcoding, Success, Fail or Canceled. |
| `JobType` | string | 否 | JobType filters by type: Transcode, Snapshot, MediaInfo or Analysis. |
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |
| `PipelineId` | integer \| string | 否 | PipelineID filters by pipeline. |
| `StartTime` | string | 否 | StartTime is the inclusive creation time lower bound (RFC3339). |
| `EndTime` | string | 否 | EndTime is the inclusive creation time upper bound (RFC3339). |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `JobList` | Job \| null[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### QueryJob

Queries one job.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `JobId` | string | 是 | JobId is the job to return. |
| `IncludeFfmpegLog` | boolean | 否 | IncludeFfmpegLog adds FfmpegLog, the tail of ffmpeg's output of the latest attempt. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Job` | Job |  |

#### QueryJobList

Queries jobs by id.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `JobIds` | string[] | 是 | JobIds are the job ids. Pass them as `JobIds.1`, `JobIds.2`, ... or as one comma separated value. 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |
| `IncludeFfmpegLog` | boolean | 否 | IncludeFfmpegLog adds FfmpegLog to every job returned. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `JobList` | Job[] |  |

#### SubmitAnalysisJob

Submits a content analysis job (scenes, black frames, silence, loudness).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Input.Bucket` | string | 是 |  |
| `Input.Location` | string | 否 |  |
| `Input.Object` | string | 是 |  |
| `AnalysisConfig.Scenes` | boolean | 是 |  |
| `AnalysisConfig.Black` | boolean | 是 |  |
| `AnalysisConfig.Silence` | boolean | 是 |  |
| `AnalysisConfig.Loudness` | boolean | 是 |  |
| `PipelineId` | integer \| string | 否 | PipelineID selects the pipeline. When omitted, it uses the user's default. |
| `UserData` | string | 否 | UserData is returned unchanged in the job and in notifications. |
| `ClientRequestId` | string | 否 | ClientRequestID makes the submission idempotent. |
| `Priority` | integer | 否 | Priority orders jobs in the pipeline, 0 to 9. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Job` | Job |  |

#### SubmitJobs

Submits a transcode job with one or more outputs.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Input.Bucket` | string | 是 |  |
| `Input.Location` | string | 否 |  |
| `Input.Object` | string | 是 |  |
| `Outputs` | Output[] | 是 | Outputs are the renditions to produce. Outputs that share one `OutputObject` ending in `.m3u8` form a multi-bitrate HLS group. |
| `OutputBucket` | string | 否 | OutputBucket is the bucket the results are written to; the input bucket by default. |
| `OutputLocation` | string | 否 | OutputLocation is a key prefix inside the output bucket. |
| `PipelineId` | integer \| string | 否 | PipelineID selects the pipeline (queue and notification policy); the user's default pipeline when omitted. |
| `UserData` | string | 否 | UserData is returned unchanged in the job and in notifications. |
| `ClientRequestId` | string | 否 | ClientRequestID makes the submission idempotent: a repeated value returns the job created first. |
| `Priority` | integer | 否 | Priority orders jobs in the pipeline, 0 (lowest) to 9 (highest). |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `JobList` | Job[] |  |

#### SubmitMediaInfoJob

Submits a media information job (ffprobe).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Input.Bucket` | string | 是 |  |
| `Input.Location` | string | 否 |  |
| `Input.Object` | string | 是 |  |
| `PipelineId` | integer \| string | 否 | PipelineID selects the pipeline. When omitted, it uses the user's default. |
| `UserData` | string | 否 | UserData is returned unchanged in the job and in notifications. |
| `ClientRequestId` | string | 否 | ClientRequestID makes the submission idempotent. |
| `Priority` | integer | 否 | Priority orders jobs in the pipeline, 0 to 9. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Job` | Job |  |

#### SubmitSnapshotJob

Submits a snapshot or sprite job.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Input.Bucket` | string | 是 |  |
| `Input.Location` | string | 否 |  |
| `Input.Object` | string | 是 |  |
| `SnapshotConfig.TemplateId` | integer \| string | 否 |  |
| `SnapshotConfig.Template` | string | 否 |  |
| `SnapshotConfig.OutputObject` | string | 是 |  |
| `SnapshotConfig.Type` | string | 否 |  |
| `SnapshotConfig.Count` | integer | 否 |  |
| `SnapshotConfig.Interval` | number | 否 |  |
| `SnapshotConfig.Time` | number | 否 |  |
| `SnapshotConfig.StartTime` | number | 否 |  |
| `SnapshotConfig.EndTime` | number | 否 |  |
| `SnapshotConfig.Width` | integer | 否 |  |
| `SnapshotConfig.Height` | integer | 否 |  |
| `SnapshotConfig.Format` | string | 否 |  |
| `SnapshotConfig.Rows` | integer | 否 |  |
| `SnapshotConfig.Cols` | integer | 否 |  |
| `OutputBucket` | string | 否 | OutputBucket is the bucket the images are written to; the input bucket by default. |
| `OutputLocation` | string | 否 | OutputLocation is a key prefix inside the output bucket. |
| `PipelineId` | integer \| string | 否 | PipelineID selects the pipeline. When omitted, it uses the user's default. |
| `UserData` | string | 否 | UserData is returned unchanged in the job and in notifications. |
| `ClientRequestId` | string | 否 | ClientRequestID makes the submission idempotent. |
| `Priority` | integer | 否 | Priority orders jobs in the pipeline, 0 to 9. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Job` | Job |  |

#### SubmitTranscodeJob

Submits a transcode job with a single output.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Input.Bucket` | string | 是 |  |
| `Input.Location` | string | 否 |  |
| `Input.Object` | string | 是 |  |
| `Output.OutputObject` | string | 是 |  |
| `Output.TemplateId` | integer \| string | 否 |  |
| `Output.Template` | string | 否 | inline template JSON |
| `Output.Variant` | string | 否 | variant directory name in multi-rendition HLS groups |
| `Output.Watermarks` | Watermark[] | 否 |  |
| `Output.Encryption.Type` | string | 否 | Type: AES128 (only supported type) |
| `Output.Encryption.Key` | string | 否 | Key: base64 encoded 16 byte content key. |
| `Output.Encryption.KeyFile` | string | 否 | KeyFile: file name written next to the playlist and referenced by the #EXT-X-KEY URI (relative URI). |
| `Output.Encryption.IV` | string | 否 | IV: optional hex initialization vector. |
| `Output.UserData` | string | 否 |  |
| `Output.State` | string | 否 |  |
| `Output.Percent` | integer | 否 | Percent is the progress of this output, 0 to 100. |
| `Output.Size` | integer | 否 |  |
| `Output.Duration` | number | 否 |  |
| `Output.Bitrate` | integer | 否 |  |
| `Output.Width` | integer | 否 |  |
| `Output.Height` | integer | 否 |  |
| `Output.Fps` | number | 否 |  |
| `Output.Format` | string | 否 |  |
| `Output.VideoCodec` | string | 否 |  |
| `Output.AudioCodec` | string | 否 |  |
| `Output.AudioBitrate` | integer | 否 |  |
| `Output.Files` | integer | 否 |  |
| `Output.MasterObject` | string | 否 |  |
| `Output.VariantObject` | string | 否 | VariantObject is the object actually produced for this output. It differs from OutputObject for renditions of a multi-variant HLS group. |
| `Output.Code` | string | 否 |  |
| `Output.Message` | string | 否 |  |
| `OutputBucket` | string | 否 | OutputBucket is the bucket the result is written to; the input bucket by default. |
| `OutputLocation` | string | 否 | OutputLocation is a key prefix inside the output bucket. |
| `PipelineId` | integer \| string | 否 | PipelineID selects the pipeline. When omitted, it uses the user's default. |
| `UserData` | string | 否 | UserData is returned unchanged in the job and in notifications. |
| `ClientRequestId` | string | 否 | ClientRequestID makes the submission idempotent. |
| `Priority` | integer | 否 | Priority orders jobs in the pipeline, 0 to 9. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `JobList` | Job[] |  |

### Other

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

#### ListNotifications

Lists the job completion notification records of the user (newest first).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `JobId` | string | 否 | JobId filters by job. |
| `Status` | string | 否 | Status filters by delivery status: Pending, Success or Failed. |
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `NotificationList` | NotificationInfo[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### ListWorkers

Lists the workers that are online and their load.

身份：用户

无参数。

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `WorkerList` | WorkerInfo[] |  |
| `Total` | integer |  |

#### ResendNotification

Queues a notification for another delivery.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `NotificationId` | integer \| string | 是 | NotificationId is the record to send again. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Notification` | NotificationInfo |  |

### Pipelines

#### AddPipeline

Creates a pipeline (job queue, concurrency quota and notification policy).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 是 | Name is the pipeline name. It is unique within the user's account. |
| `State` | string | 否 | State is Active (default) or Paused. |
| `NotifyConfig.Type` | string | 否 | Type: Webhook \| None |
| `NotifyConfig.URL` | string | 否 |  |
| `NotifyConfig.Secret` | string | 否 |  |
| `NotifyConfig.Events` | string[] | 否 |  |
| `CapabilityClass` | string | 否 | CapabilityClass selects the worker class that runs the jobs; the default class when omitted. |
| `MaxConcurrency` | integer | 否 | MaxConcurrency limits how many jobs are in flight (running or waiting in a queue); 0 (the default) means no limit. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Pipeline` | PipelineInfo |  |

#### DeletePipeline

Deletes a pipeline.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PipelineId` | integer \| string | 是 | PipelineId is the pipeline to delete. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `PipelineId` | string |  |

#### ListPipeline

Lists pipelines.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `PipelineList` | PipelineInfo[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### QueryPipelineList

Queries pipelines by id.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PipelineIds` | string[] | 是 | PipelineIds are the pipeline ids. Pass them as `PipelineIds.1`, `PipelineIds.2`, ... or as one comma separated value. 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `PipelineList` | PipelineInfo[] |  |

#### SearchPipeline

Searches pipelines by name.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 否 | Name is a substring of the pipeline name. |
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `PipelineList` | PipelineInfo[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### UpdatePipeline

Updates a pipeline.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PipelineId` | integer \| string | 是 | PipelineId is the pipeline to update. |
| `Name` | string | 否 | Name is the new pipeline name. |
| `State` | string | 否 | State is Active or Paused. |
| `NotifyConfig.Type` | string | 否 | Type: Webhook \| None |
| `NotifyConfig.URL` | string | 否 |  |
| `NotifyConfig.Secret` | string | 否 |  |
| `NotifyConfig.Events` | string[] | 否 |  |
| `CapabilityClass` | string | 否 | CapabilityClass is the new worker class. |
| `MaxConcurrency` | integer | 否 | MaxConcurrency is the new quota; 0 means no limit. Omitted keeps the current value. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Pipeline` | PipelineInfo |  |

### Templates

#### AddSnapshotTemplate

Creates a snapshot template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 是 | Name is the template name. |
| `SnapshotConfig.Type` | string | 否 | Type: Normal \| Sprite |
| `SnapshotConfig.Count` | integer | 否 | Count: number of snapshots (Normal). 0 means use Interval. |
| `SnapshotConfig.Interval` | number | 否 | Interval: seconds between snapshots (Normal and Sprite). |
| `SnapshotConfig.Times` | number[] | 否 | Times: explicit snapshot times in seconds (Normal). |
| `SnapshotConfig.StartTime` | number | 否 | StartTime / EndTime limit the snapshot range. |
| `SnapshotConfig.EndTime` | number | 否 |  |
| `SnapshotConfig.Width` | integer | 否 | Width / Height: 0 keeps the source size. |
| `SnapshotConfig.Height` | integer | 否 |  |
| `SnapshotConfig.Format` | string | 否 | Format: jpg (default) \| png |
| `SnapshotConfig.Rows` | integer | 否 | Sprite layout. |
| `SnapshotConfig.Cols` | integer | 否 |  |
| `SnapshotConfig.ScaleType` | string | 否 | ScaleType: keep (default) \| stretch |
| `Type` | string | 否 | Type is the snapshot type: normal, sprite or cover. |
| `Count` | integer | 否 | Count is the number of frames for a normal snapshot. |
| `Interval` | number | 否 | Interval is the seconds between frames of a normal snapshot. |
| `Time` | number | 否 | Time is a single frame time in seconds. |
| `StartTime` | number | 否 | StartTime and EndTime bound a sprite or interval snapshot. |
| `EndTime` | number | 否 |  |
| `Width` | integer | 否 | Width and Height are the output size in pixels. |
| `Height` | integer | 否 |  |
| `Format` | string | 否 | Format is the image format, for example jpg or png. |
| `Rows` | integer | 否 | Rows and Cols are the sprite sheet layout. |
| `Cols` | integer | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `SnapshotTemplate` | MpsSnapshotTemplate |  |

#### AddTranscodeTemplate

Creates a transcode template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 是 | Name is the template name. |
| `Container.Format` | string | 否 | Format: mp4 \| hls \| flv \| mkv \| webm \| mov \| ts \| mp3 \| m4a \| aac \| wav |
| `Video.Codec` | string | 否 | Codec: H.264 \| H.265 \| VP9 \| VP8 \| AV1 \| MPEG4 \| Copy \| None |
| `Video.Profile` | string | 否 | Profile: baseline \| main \| high \| high10 \| ... (encoder specific) |
| `Video.Level` | string | 否 |  |
| `Video.Bitrate` | string | 否 | Bitrate in kbps, e.g. "800". |
| `Video.Crf` | string | 否 | Crf: constant rate factor (used when Bitrate is empty). |
| `Video.Width` | integer | 否 | Width / Height in pixels. 0 keeps the source dimension. |
| `Video.Height` | integer | 否 |  |
| `Video.LongMode` | string | 否 | LongMode / ShortMode: auto \| long \| short. They select which side a single given dimension applies to. |
| `Video.ShortMode` | string | 否 |  |
| `Video.Fps` | string | 否 | Fps: frame rate, e.g. "25" or "29.97". |
| `Video.Gop` | string | 否 | Gop: keyframe interval in frames. |
| `Video.Preset` | string | 否 | Preset: encoder speed preset (x264/x265). |
| `Video.PixFmt` | string | 否 |  |
| `Video.Bufsize` | string | 否 |  |
| `Video.Maxrate` | string | 否 |  |
| `Video.Minrate` | string | 否 |  |
| `Video.Bframes` | string | 否 |  |
| `Video.Rotate` | string | 否 | Rotate: auto \| 90 \| 180 \| 270 |
| `Video.Deinterlace` | string | 否 | Deinterlace: auto (default; deinterlace when the source is interlaced) \| on \| off. |
| `Video.HDR` | string | 否 | HDR: empty for an SDR output (an HDR source is tone mapped to BT.709) \| HDR10 \| HLG (keep the source's HDR and its tags; needs a 10-bit capable encoder). |
| `Video.Remove` | boolean | 否 | Remove: drop the video stream (audio only output). |
| `Audio.Codec` | string | 否 | Codec: AAC \| MP3 \| AC3 \| Opus \| Copy \| None |
| `Audio.Profile` | string | 否 | Profile: aac_low \| aac_he \| ... |
| `Audio.Bitrate` | string | 否 | kbps |
| `Audio.SampleRate` | string | 否 |  |
| `Audio.Channels` | string | 否 |  |
| `Audio.Tracks` | string | 否 | Tracks: all (default; every audio track of the source is kept) \| first (only the first track). |
| `Audio.Remove` | boolean | 否 | Remove: drop the audio stream. |
| `TransConfig.AdjDarMethod` | string | 否 | AdjDarMethod: pad (default) \| crop \| stretch \| none |
| `TransConfig.Duration` | string | 否 | Duration: output duration limit in seconds. |
| `TransConfig.Start` | string | 否 | Start / End: clip range in seconds (or HH:MM:SS). |
| `TransConfig.End` | string | 否 |  |
| `TransConfig.Encryption.Type` | string | 否 | Type: AES128 (only supported type) |
| `TransConfig.Encryption.Key` | string | 否 | Key: base64 encoded 16 byte content key. |
| `TransConfig.Encryption.KeyFile` | string | 否 | KeyFile: file name written next to the playlist and referenced by the #EXT-X-KEY URI (relative URI). |
| `TransConfig.Encryption.IV` | string | 否 | IV: optional hex initialization vector. |
| `MuxConfig.SegmentDuration` | string | 否 | SegmentDuration in seconds (HLS), default 10. |
| `MuxConfig.SegmentType` | string | 否 | SegmentType: ts (default) \| fmp4 |
| `MuxConfig.PlaylistType` | string | 否 | PlaylistType: vod (default) \| event |
| `MuxConfig.HlsFlags` | string[] | 否 | HlsFlags: overrides the default "independent_segments". |
| `Watermarks` | Watermark[] | 否 | Watermarks are applied to every output that uses the template. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplate` | TranscodeTemplate |  |

#### AddWatermarkTemplate

Creates a watermark template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 是 | Name is the template name. |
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
| `WatermarkTemplate` | WatermarkTemplate |  |

#### DeleteSnapshotTemplate

Deletes a snapshot template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `SnapshotTemplateId` | integer \| string | 是 | SnapshotTemplateId is the template to delete. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `SnapshotTemplateId` | string |  |

#### DeleteTranscodeTemplate

Deletes a transcode template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TranscodeTemplateId` | integer \| string | 是 | TranscodeTemplateId is the template to delete. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplateId` | string |  |

#### DeleteWatermarkTemplate

Deletes a watermark template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WatermarkTemplateId` | integer \| string | 是 | WatermarkTemplateId is the template to delete. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `WatermarkTemplateId` | string |  |

#### ListSnapshotTemplate

Lists snapshot templates.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `SnapshotTemplateList` | MpsSnapshotTemplate[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### ListTranscodeTemplate

Lists transcode templates.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplateList` | TranscodeTemplate[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### ListWatermarkTemplate

Lists watermark templates.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `WatermarkTemplateList` | WatermarkTemplate[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### QuerySnapshotTemplateList

Queries snapshot templates by id.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `SnapshotTemplateIds` | string[] | 是 | SnapshotTemplateIds are the template ids. Pass them as `SnapshotTemplateIds.1`, `SnapshotTemplateIds.2`, ... or as one comma separated value. 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `SnapshotTemplateList` | MpsSnapshotTemplate[] |  |

#### QueryTranscodeTemplateList

Queries transcode templates by id.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TranscodeTemplateIds` | string[] | 是 | TranscodeTemplateIds are the template ids. Pass them as `TranscodeTemplateIds.1`, `TranscodeTemplateIds.2`, ... or as one comma separated value. 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplateList` | TranscodeTemplate[] |  |

#### QueryWatermarkTemplateList

Queries watermark templates by id.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WatermarkTemplateIds` | string[] | 是 | WatermarkTemplateIds are the template ids. Pass them as `WatermarkTemplateIds.1`, `WatermarkTemplateIds.2`, ... or as one comma separated value. 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `WatermarkTemplateList` | WatermarkTemplate[] |  |

#### UpdateSnapshotTemplate

Updates a snapshot template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `SnapshotTemplateId` | integer \| string | 否 | SnapshotTemplateId is the template to update. |
| `Name` | string | 否 | Name is the new template name. |
| `SnapshotConfig.Type` | string | 否 | Type: Normal \| Sprite |
| `SnapshotConfig.Count` | integer | 否 | Count: number of snapshots (Normal). 0 means use Interval. |
| `SnapshotConfig.Interval` | number | 否 | Interval: seconds between snapshots (Normal and Sprite). |
| `SnapshotConfig.Times` | number[] | 否 | Times: explicit snapshot times in seconds (Normal). |
| `SnapshotConfig.StartTime` | number | 否 | StartTime / EndTime limit the snapshot range. |
| `SnapshotConfig.EndTime` | number | 否 |  |
| `SnapshotConfig.Width` | integer | 否 | Width / Height: 0 keeps the source size. |
| `SnapshotConfig.Height` | integer | 否 |  |
| `SnapshotConfig.Format` | string | 否 | Format: jpg (default) \| png |
| `SnapshotConfig.Rows` | integer | 否 | Sprite layout. |
| `SnapshotConfig.Cols` | integer | 否 |  |
| `SnapshotConfig.ScaleType` | string | 否 | ScaleType: keep (default) \| stretch |
| `Type` | string | 否 | Type is the snapshot type: normal, sprite or cover. |
| `Count` | integer | 否 | Count is the number of frames for a normal snapshot. |
| `Interval` | number | 否 | Interval is the seconds between frames of a normal snapshot. |
| `Time` | number | 否 | Time is a single frame time in seconds. |
| `StartTime` | number | 否 | StartTime and EndTime bound a sprite or interval snapshot. |
| `EndTime` | number | 否 |  |
| `Width` | integer | 否 | Width and Height are the output size in pixels. |
| `Height` | integer | 否 |  |
| `Format` | string | 否 | Format is the image format, for example jpg or png. |
| `Rows` | integer | 否 | Rows and Cols are the sprite sheet layout. |
| `Cols` | integer | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `SnapshotTemplate` | MpsSnapshotTemplate |  |

#### UpdateTranscodeTemplate

Updates a transcode template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TranscodeTemplateId` | integer \| string | 否 | TranscodeTemplateId is the template to update. |
| `Name` | string | 否 | Name is the new template name. |
| `Container.Format` | string | 否 | Format: mp4 \| hls \| flv \| mkv \| webm \| mov \| ts \| mp3 \| m4a \| aac \| wav |
| `Video.Codec` | string | 否 | Codec: H.264 \| H.265 \| VP9 \| VP8 \| AV1 \| MPEG4 \| Copy \| None |
| `Video.Profile` | string | 否 | Profile: baseline \| main \| high \| high10 \| ... (encoder specific) |
| `Video.Level` | string | 否 |  |
| `Video.Bitrate` | string | 否 | Bitrate in kbps, e.g. "800". |
| `Video.Crf` | string | 否 | Crf: constant rate factor (used when Bitrate is empty). |
| `Video.Width` | integer | 否 | Width / Height in pixels. 0 keeps the source dimension. |
| `Video.Height` | integer | 否 |  |
| `Video.LongMode` | string | 否 | LongMode / ShortMode: auto \| long \| short. They select which side a single given dimension applies to. |
| `Video.ShortMode` | string | 否 |  |
| `Video.Fps` | string | 否 | Fps: frame rate, e.g. "25" or "29.97". |
| `Video.Gop` | string | 否 | Gop: keyframe interval in frames. |
| `Video.Preset` | string | 否 | Preset: encoder speed preset (x264/x265). |
| `Video.PixFmt` | string | 否 |  |
| `Video.Bufsize` | string | 否 |  |
| `Video.Maxrate` | string | 否 |  |
| `Video.Minrate` | string | 否 |  |
| `Video.Bframes` | string | 否 |  |
| `Video.Rotate` | string | 否 | Rotate: auto \| 90 \| 180 \| 270 |
| `Video.Deinterlace` | string | 否 | Deinterlace: auto (default; deinterlace when the source is interlaced) \| on \| off. |
| `Video.HDR` | string | 否 | HDR: empty for an SDR output (an HDR source is tone mapped to BT.709) \| HDR10 \| HLG (keep the source's HDR and its tags; needs a 10-bit capable encoder). |
| `Video.Remove` | boolean | 否 | Remove: drop the video stream (audio only output). |
| `Audio.Codec` | string | 否 | Codec: AAC \| MP3 \| AC3 \| Opus \| Copy \| None |
| `Audio.Profile` | string | 否 | Profile: aac_low \| aac_he \| ... |
| `Audio.Bitrate` | string | 否 | kbps |
| `Audio.SampleRate` | string | 否 |  |
| `Audio.Channels` | string | 否 |  |
| `Audio.Tracks` | string | 否 | Tracks: all (default; every audio track of the source is kept) \| first (only the first track). |
| `Audio.Remove` | boolean | 否 | Remove: drop the audio stream. |
| `TransConfig.AdjDarMethod` | string | 否 | AdjDarMethod: pad (default) \| crop \| stretch \| none |
| `TransConfig.Duration` | string | 否 | Duration: output duration limit in seconds. |
| `TransConfig.Start` | string | 否 | Start / End: clip range in seconds (or HH:MM:SS). |
| `TransConfig.End` | string | 否 |  |
| `TransConfig.Encryption.Type` | string | 否 | Type: AES128 (only supported type) |
| `TransConfig.Encryption.Key` | string | 否 | Key: base64 encoded 16 byte content key. |
| `TransConfig.Encryption.KeyFile` | string | 否 | KeyFile: file name written next to the playlist and referenced by the #EXT-X-KEY URI (relative URI). |
| `TransConfig.Encryption.IV` | string | 否 | IV: optional hex initialization vector. |
| `MuxConfig.SegmentDuration` | string | 否 | SegmentDuration in seconds (HLS), default 10. |
| `MuxConfig.SegmentType` | string | 否 | SegmentType: ts (default) \| fmp4 |
| `MuxConfig.PlaylistType` | string | 否 | PlaylistType: vod (default) \| event |
| `MuxConfig.HlsFlags` | string[] | 否 | HlsFlags: overrides the default "independent_segments". |
| `Watermarks` | Watermark[] | 否 | Watermarks are applied to every output that uses the template. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `TranscodeTemplate` | TranscodeTemplate |  |

#### UpdateWatermarkTemplate

Updates a watermark template.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WatermarkTemplateId` | integer \| string | 否 | WatermarkTemplateId is the template to update. |
| `Name` | string | 否 | Name is the new template name. |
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
| `WatermarkTemplate` | WatermarkTemplate |  |

### Workflows

#### ActivateMediaWorkflow

Activates a media workflow.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `MediaWorkflowId` | integer \| string | 是 | MediaWorkflowId is the workflow to activate. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaWorkflow` | MediaWorkflow |  |

#### AddMediaWorkflow

Creates a media workflow (DAG of activities).

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 是 | Name is the workflow name. It is unique within the user's account. |
| `Topology.Activities` | map<string, Activity> | 否 |  |
| `Topology.Dependencies` | map<string, string[]> | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaWorkflow` | MediaWorkflow |  |

#### DeactivateMediaWorkflow

Deactivates a media workflow.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `MediaWorkflowId` | integer \| string | 是 | MediaWorkflowId is the workflow to deactivate. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaWorkflow` | MediaWorkflow |  |

#### DeleteMediaWorkflow

Deletes a media workflow.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `MediaWorkflowId` | integer \| string | 是 | MediaWorkflowId is the workflow to delete. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaWorkflowId` | string |  |

#### ListMediaWorkflow

Lists media workflows.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaWorkflowList` | MediaWorkflow[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### ListMediaWorkflowExecution

Lists workflow executions.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `MediaWorkflowId` | integer \| string | 否 | MediaWorkflowId filters by workflow. |
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaWorkflowExecutionList` | WorkflowExecution \| null[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### QueryMediaWorkflowJob

Queries workflow executions by run id.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `RunIds` | string[] | 是 | RunIds are the execution ids. Pass them as `RunIds.1`, `RunIds.2`, ... or as one comma separated value. 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。 |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaWorkflowExecutionList` | WorkflowExecution[] |  |

#### SearchMediaWorkflow

Searches media workflows by name.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 否 | Name is a substring of the workflow name. |
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size, 1 to 100. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaWorkflowList` | MediaWorkflow[] |  |
| `Total` | integer |  |
| `PageNo` | integer |  |
| `PageSize` | integer |  |

#### SubmitMediaWorkflowJob

Starts a workflow execution.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `MediaWorkflowId` | integer \| string | 是 | MediaWorkflowId is the workflow to run. |
| `Input.Bucket` | string | 是 |  |
| `Input.Location` | string | 否 |  |
| `Input.Object` | string | 是 |  |
| `UserData` | string | 否 | UserData is passed to every activity of the execution. |
| `ClientRequestId` | string | 否 | ClientRequestID makes the submission idempotent. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `RunId` | string |  |
| `MediaWorkflowExecution` | WorkflowExecution |  |

#### UpdateMediaWorkflow

Updates a media workflow.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `MediaWorkflowId` | integer \| string | 是 | MediaWorkflowId is the workflow to update. |
| `Name` | string | 否 | Name is the new workflow name. |
| `Topology.Activities` | map<string, Activity> | 否 |  |
| `Topology.Dependencies` | map<string, string[]> | 否 |  |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `MediaWorkflow` | MediaWorkflow |  |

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

### AnalysisConfig

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Scenes` | boolean | 是 |  |
| `Black` | boolean | 是 |  |
| `Silence` | boolean | 是 |  |
| `Loudness` | boolean | 是 |  |

### AnalysisResult

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Duration` | number | 是 |  |
| `Scenes` | Scene[] | 否 |  |
| `BlackSegments` | Segment[] | 否 |  |
| `SilenceSegments` | Segment[] | 否 |  |
| `Loudness` | Loudness \| null | 否 |  |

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

### AudioStream

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Index` | string | 是 |  |
| `CodecName` | string | 是 |  |
| `CodecLongName` | string | 是 |  |
| `Profile` | string | 是 |  |
| `Duration` | string | 是 |  |
| `Bitrate` | string | 是 |  |
| `SampleRate` | string | 是 |  |
| `Channels` | string | 是 |  |
| `ChannelLayout` | string | 是 |  |
| `Language` | string | 是 |  |

### Container

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Format` | string | 否 | Format: mp4 \| hls \| flv \| mkv \| webm \| mov \| ts \| mp3 \| m4a \| aac \| wav |

### Encryption

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Type` | string | 否 | Type: AES128 (only supported type) |
| `Key` | string | 否 | Key: base64 encoded 16 byte content key. |
| `KeyFile` | string | 否 | KeyFile: file name written next to the playlist and referenced by the #EXT-X-KEY URI (relative URI). |
| `IV` | string | 否 | IV: optional hex initialization vector. |

### FormatInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `FormatName` | string | 是 |  |
| `FormatLongName` | string | 是 |  |
| `Duration` | string | 是 |  |
| `Size` | string | 是 |  |
| `Bitrate` | string | 是 |  |
| `NumStreams` | string | 是 |  |

### Loudness

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `IntegratedLUFS` | number | 是 |  |
| `LRA` | number | 是 |  |
| `TruePeakDBFS` | number | 是 |  |

### MediaInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Format` | FormatInfo | 是 |  |
| `Streams` | StreamsInfo | 是 |  |

### MuxConfig

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `SegmentDuration` | string | 否 | SegmentDuration in seconds (HLS), default 10. |
| `SegmentType` | string | 否 | SegmentType: ts (default) \| fmp4 |
| `PlaylistType` | string | 否 | PlaylistType: vod (default) \| event |
| `HlsFlags` | string[] | 否 | HlsFlags: overrides the default "independent_segments". |

### Scene

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Start` | number | 是 |  |
| `End` | number | 是 |  |
| `Score` | number | 是 |  |

### Segment

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Start` | number | 是 |  |
| `End` | number | 是 |  |
| `Duration` | number | 是 |  |

### FfmpegSnapshotTemplate

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Type` | string | 否 | Type: Normal \| Sprite |
| `Count` | integer | 否 | Count: number of snapshots (Normal). 0 means use Interval. |
| `Interval` | number | 否 | Interval: seconds between snapshots (Normal and Sprite). |
| `Times` | number[] | 否 | Times: explicit snapshot times in seconds (Normal). |
| `StartTime` | number | 否 | StartTime / EndTime limit the snapshot range. |
| `EndTime` | number | 否 |  |
| `Width` | integer | 否 | Width / Height: 0 keeps the source size. |
| `Height` | integer | 否 |  |
| `Format` | string | 否 | Format: jpg (default) \| png |
| `Rows` | integer | 否 | Sprite layout. |
| `Cols` | integer | 否 |  |
| `ScaleType` | string | 否 | ScaleType: keep (default) \| stretch |

### StreamsInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `VideoStreamList` | VideoStream[] | 否 |  |
| `AudioStreamList` | AudioStream[] | 否 |  |
| `SubtitleStreamList` | SubtitleStream[] | 否 |  |

### SubtitleStream

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Index` | string | 是 |  |
| `CodecName` | string | 是 |  |
| `CodecLongName` | string | 是 |  |
| `Language` | string | 是 |  |

### TransConfig

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `AdjDarMethod` | string | 否 | AdjDarMethod: pad (default) \| crop \| stretch \| none |
| `Duration` | string | 否 | Duration: output duration limit in seconds. |
| `Start` | string | 否 | Start / End: clip range in seconds (or HH:MM:SS). |
| `End` | string | 否 |  |
| `Encryption` | Encryption | 否 | Encryption: HLS AES-128 encryption. |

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

### VideoStream

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Index` | string | 是 |  |
| `CodecName` | string | 是 |  |
| `CodecLongName` | string | 是 |  |
| `Profile` | string | 是 |  |
| `Level` | string | 是 |  |
| `Duration` | string | 是 |  |
| `Bitrate` | string | 是 |  |
| `Width` | string | 是 |  |
| `Height` | string | 是 |  |
| `Fps` | string | 是 |  |
| `NumFrames` | string | 是 |  |
| `PixFmt` | string | 是 |  |
| `ColorSpace` | string | 是 |  |
| `ColorRange` | string | 是 |  |
| `ColorTransfer` | string | 是 |  |
| `ColorPrimaries` | string | 是 |  |
| `Sar` | string | 是 |  |
| `Dar` | string | 是 |  |
| `HasBFrames` | string | 是 |  |
| `FieldOrder` | string | 是 |  |
| `Rotate` | string | 是 |  |
| `Language` | string | 是 |  |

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

### Activity

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Type` | string | 是 | Type: Transcode \| Snapshot \| MediaInfo \| Analysis |
| `Parameters` | map<string, any> | 否 |  |

### ActivityState

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `JobId` | string | 是 |  |
| `State` | string | 是 |  |
| `OutputBucket` | string | 否 |  |
| `OutputObjects` | string[] | 否 |  |
| `StartTime` | time \| null | 否 |  |
| `FinishTime` | time \| null | 否 |  |
| `Code` | string | 否 |  |
| `Message` | string | 否 |  |

### Bucket

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Bucket` | string | 是 |  |
| `UserId` | integer | 否 |  |
| `Kind` | string | 是 |  |
| `Endpoint` | string | 否 | Endpoint, Region and AccessKeyID describe the user's own storage. The secret is never returned. |
| `Region` | string | 否 |  |
| `AccessKeyId` | string | 否 |  |
| `Status` | string | 是 |  |
| `LastValidateTime` | time \| null | 否 | LastValidatedAt is when the compatibility probe last succeeded. |
| `CreateTime` | time | 是 |  |
| `UpdateTime` | time | 是 |  |

### DailyJobCount

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Date` | string | 是 | Date is the calendar day in YYYY-MM-DD format. |
| `Total` | integer | 是 |  |

### Input

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Bucket` | string | 是 |  |
| `Location` | string | 否 |  |
| `Object` | string | 是 |  |

### Job

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `JobId` | string | 是 |  |
| `UserId` | integer | 否 |  |
| `JobType` | string | 是 |  |
| `State` | string | 是 |  |
| `Input` | Input | 是 |  |
| `Output` | Output \| null | 否 |  |
| `Outputs` | Output[] | 否 |  |
| `OutputBucket` | string | 否 |  |
| `OutputLocation` | string | 否 |  |
| `SnapshotConfig` | SnapshotConfig \| null | 否 |  |
| `AnalysisConfig` | AnalysisConfig \| null | 否 |  |
| `Snapshots` | Snapshot[] | 否 |  |
| `Sprite` | SpriteResult \| null | 否 |  |
| `MediaInfo` | MediaInfo \| null | 否 |  |
| `Analysis` | AnalysisResult \| null | 否 |  |
| `Percent` | integer | 是 |  |
| `Code` | string | 否 |  |
| `Message` | string | 否 |  |
| `UserData` | string | 否 |  |
| `ClientRequestId` | string | 否 |  |
| `Priority` | integer | 否 |  |
| `Attempts` | integer | 否 |  |
| `WorkflowExecutionId` | string | 否 |  |
| `WorkflowNodeId` | string | 否 |  |
| `CreateTime` | time | 是 |  |
| `StartTime` | time \| null | 否 |  |
| `FinishTime` | time \| null | 否 |  |
| `FfmpegLog` | string | 否 | FfmpegLog is the tail of ffmpeg's output of the latest attempt; it is only filled when the caller asks for it (IncludeFfmpegLog). |

### MediaWorkflow

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `MediaWorkflowId` | string | 是 | MediaWorkflowId is the workflow id. |
| `Name` | string | 是 | Name is the workflow name. |
| `Topology` | Topology | 是 | Topology is the DAG: activities and their dependencies. |
| `State` | string | 是 | State is Active or Inactive. Only active workflows can be started. |
| `CreateTime` | time | 是 | CreateTime is when the workflow was created. |
| `UpdateTime` | time | 是 | UpdateTime is when the workflow was last changed. |

### NotificationInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `NotificationId` | string | 是 | NotificationId is the record id; ResendNotification takes it. |
| `JobId` | string | 是 | JobId is the job the callback is about. |
| `EventType` | string | 是 | EventType is the event name, for example TranscodeComplete. |
| `Url` | string | 是 | Url is the callback address. |
| `Status` | string | 是 | Status is Pending, Success or Failed. |
| `Attempts` | integer | 是 | Attempts is how often delivery has been tried. |
| `NextRetryTime` | time \| null | 否 | NextRetryTime is when the next attempt is due. |
| `LastError` | string | 否 | LastError is the error of the last attempt. |
| `CreateTime` | time | 是 | CreateTime is when the record was created. |
| `UpdateTime` | time | 是 | UpdateTime is when the record last changed. |

### NotifyConfig

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Type` | string | 否 | Type: Webhook \| None |
| `URL` | string | 否 |  |
| `Secret` | string | 否 |  |
| `Events` | string[] | 否 |  |

### Output

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `OutputObject` | string | 是 |  |
| `TemplateId` | integer \| string | 否 |  |
| `Template` | string | 否 | inline template JSON |
| `Variant` | string | 否 | variant directory name in multi-rendition HLS groups |
| `Watermarks` | Watermark[] | 否 |  |
| `Encryption` | Encryption | 否 |  |
| `UserData` | string | 否 |  |
| `State` | string | 否 |  |
| `Percent` | integer | 否 | Percent is the progress of this output, 0 to 100. |
| `Size` | integer | 否 |  |
| `Duration` | number | 否 |  |
| `Bitrate` | integer | 否 |  |
| `Width` | integer | 否 |  |
| `Height` | integer | 否 |  |
| `Fps` | number | 否 |  |
| `Format` | string | 否 |  |
| `VideoCodec` | string | 否 |  |
| `AudioCodec` | string | 否 |  |
| `AudioBitrate` | integer | 否 |  |
| `Files` | integer | 否 |  |
| `MasterObject` | string | 否 |  |
| `VariantObject` | string | 否 | VariantObject is the object actually produced for this output. It differs from OutputObject for renditions of a multi-variant HLS group. |
| `Code` | string | 否 |  |
| `Message` | string | 否 |  |

### PipelineInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PipelineId` | string | 是 | PipelineId is the pipeline id. |
| `Name` | string | 是 | Name is the pipeline name. The user's default pipeline is "default". |
| `State` | string | 是 | State is Active or Paused. Jobs of a paused pipeline wait. |
| `NotifyConfig` | NotifyConfig | 是 | NotifyConfig is the completion notification policy; the secret is masked in responses. |
| `CapabilityClass` | string | 是 | CapabilityClass is the worker class that runs the pipeline's jobs. |
| `MaxConcurrency` | integer | 是 | MaxConcurrency is how many jobs of the pipeline may be in flight (running or waiting in a queue); 0 means no limit. |
| `CreateTime` | time | 是 | CreateTime is when the pipeline was created. |
| `UpdateTime` | time | 是 | UpdateTime is when the pipeline was last changed. |

### Snapshot

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Id` | integer | 是 |  |
| `Object` | string | 是 |  |
| `Time` | number | 是 |  |
| `Width` | integer | 是 |  |
| `Height` | integer | 是 |  |
| `Size` | integer | 是 |  |

### SnapshotConfig

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TemplateId` | integer \| string | 否 |  |
| `Template` | string | 否 |  |
| `OutputObject` | string | 是 |  |
| `Type` | string | 否 |  |
| `Count` | integer | 否 |  |
| `Interval` | number | 否 |  |
| `Time` | number | 否 |  |
| `StartTime` | number | 否 |  |
| `EndTime` | number | 否 |  |
| `Width` | integer | 否 |  |
| `Height` | integer | 否 |  |
| `Format` | string | 否 |  |
| `Rows` | integer | 否 |  |
| `Cols` | integer | 否 |  |

### MpsSnapshotTemplate

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `SnapshotTemplateId` | string | 是 | SnapshotTemplateId is the template id. |
| `Name` | string | 是 | Name is the template name. |
| `Type` | string | 否 | Type: Normal \| Sprite |
| `Count` | integer | 否 | Count: number of snapshots (Normal). 0 means use Interval. |
| `Interval` | number | 否 | Interval: seconds between snapshots (Normal and Sprite). |
| `Times` | number[] | 否 | Times: explicit snapshot times in seconds (Normal). |
| `StartTime` | number | 否 | StartTime / EndTime limit the snapshot range. |
| `EndTime` | number | 否 |  |
| `Width` | integer | 否 | Width / Height: 0 keeps the source size. |
| `Height` | integer | 否 |  |
| `Format` | string | 否 | Format: jpg (default) \| png |
| `Rows` | integer | 否 | Sprite layout. |
| `Cols` | integer | 否 |  |
| `ScaleType` | string | 否 | ScaleType: keep (default) \| stretch |
| `Status` | string | 是 | Status is the template status. |
| `CreateTime` | time | 是 | CreateTime is when the template was created. |
| `UpdateTime` | time | 是 | UpdateTime is when the template was last changed. |

### SpriteFrame

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Id` | integer | 是 |  |
| `Time` | number | 是 |  |
| `X` | integer | 是 |  |
| `Y` | integer | 是 |  |

### SpriteResult

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Object` | string | 是 |  |
| `Width` | integer | 是 |  |
| `Height` | integer | 是 |  |
| `Rows` | integer | 是 |  |
| `Cols` | integer | 是 |  |
| `Count` | integer | 是 |  |
| `Interval` | number | 是 |  |
| `CellWidth` | integer | 是 |  |
| `CellHeight` | integer | 是 |  |
| `Frames` | SpriteFrame[] | 否 |  |

### Topology

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Activities` | map<string, Activity> | 否 |  |
| `Dependencies` | map<string, string[]> | 否 |  |

### TranscodeTemplate

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TranscodeTemplateId` | string | 是 | TranscodeTemplateId is the template id. |
| `Name` | string | 是 | Name is the template name. |
| `Container` | Container | 是 |  |
| `Video` | Video | 否 |  |
| `Audio` | Audio | 否 |  |
| `TransConfig` | TransConfig | 否 |  |
| `MuxConfig` | MuxConfig | 否 |  |
| `Watermarks` | Watermark[] | 否 |  |
| `Status` | string | 是 | Status is the template status. |
| `CreateTime` | time | 是 | CreateTime is when the template was created. |
| `UpdateTime` | time | 是 | UpdateTime is when the template was last changed. |

### WatermarkTemplate

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WatermarkTemplateId` | string | 是 | WatermarkTemplateId is the template id. |
| `Name` | string | 是 | Name is the template name. |
| `TemplateId` | integer \| string | 否 | TemplateID optionally references a stored watermark template. |
| `Type` | string | 是 | Type: Text \| Image |
| `Content` | string | 是 | Content: the text, or the object key of the image inside the job's bucket. |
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
| `Status` | string | 是 | Status is the template status. |
| `CreateTime` | time | 是 | CreateTime is when the template was created. |
| `UpdateTime` | time | 是 | UpdateTime is when the template was last changed. |

### WorkerInfo

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `WorkerId` | string | 是 | WorkerId is the worker's id. |
| `CapabilityClass` | string | 是 | CapabilityClass is the class of queue it takes jobs from. |
| `GpuSpec` | string | 否 | GpuSpec is the GPU spec of a GPU worker, empty otherwise. |
| `Concurrency` | integer | 是 | Concurrency is the number of jobs it runs in parallel. |
| `Running` | integer | 是 | Running is how many jobs it is running right now. |
| `Status` | string | 是 | Status is Normal, Draining or Drained. |
| `Version` | string | 否 | Version is the worker's version string. |
| `StartedAt` | time | 是 | StartedAt is when the worker started. |
| `LastHeartbeatAt` | time | 是 | LastHeartbeatAt is its latest heartbeat. |

### WorkflowExecution

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `RunId` | string | 是 |  |
| `UserId` | integer | 否 |  |
| `MediaWorkflowId` | integer | 是 |  |
| `State` | string | 是 |  |
| `Input` | Input | 是 |  |
| `UserData` | string | 否 |  |
| `ClientRequestId` | string | 否 |  |
| `Activities` | map<string, ActivityState> | 否 |  |
| `CreateTime` | time | 是 |  |
| `FinishTime` | time \| null | 否 |  |
