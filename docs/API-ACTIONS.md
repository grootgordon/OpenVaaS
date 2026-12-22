# OpenVaaS OpenAPI 动作索引

本文件由 `go run ./cmd/openvaas-apidoc -write` 生成，列出各服务注册的全部动作。
参数与示例见 [API-MPS.md](API-MPS.md) 与 [API-VOD.md](API-VOD.md)。

## MPS 媒体处理（openmps）

API 版本：`2014-06-18`。请求方式：HTTP POST（表单参数）或 GET（查询串），响应 JSON。

| 动作 | 身份 | 说明 |
|---|---|---|
| `ActivateMediaWorkflow` | 用户 / 服务账号 / root | Activates a media workflow. |
| `AddMediaWorkflow` | 用户 / 服务账号 / root | Creates a media workflow (DAG of activities). |
| `AddPipeline` | 用户 / 服务账号 / root | Creates a pipeline (job queue, concurrency quota and notification policy). |
| `AddSnapshotTemplate` | 用户 / 服务账号 / root | Creates a snapshot template. |
| `AddTranscodeTemplate` | 用户 / 服务账号 / root | Creates a transcode template. |
| `AddWatermarkTemplate` | 用户 / 服务账号 / root | Creates a watermark template. |
| `CancelJob` | 用户 / 服务账号 / root | Cancels a job. |
| `CreateAccessKey` | 用户 / 服务账号 / root | Creates an access key for a user. Scope is full (default) or readonly; a readonly key may only call query actions. |
| `CreateBucket` | 服务账号 / root | Registers a platform bucket for a user. Only the platform administrator and service accounts may call this. |
| `CreateUser` | root | Creates a user (tenant) together with its first access key. |
| `DeactivateMediaWorkflow` | 用户 / 服务账号 / root | Deactivates a media workflow. |
| `DeleteAccessKey` | 用户 / 服务账号 / root | Deletes an access key. |
| `DeleteBucket` | 用户 / 服务账号 / root | Unregisters a bucket. Objects in the bucket are not deleted. |
| `DeleteMediaWorkflow` | 用户 / 服务账号 / root | Deletes a media workflow. |
| `DeletePipeline` | 用户 / 服务账号 / root | Deletes a pipeline. |
| `DeleteSnapshotTemplate` | 用户 / 服务账号 / root | Deletes a snapshot template. |
| `DeleteTranscodeTemplate` | 用户 / 服务账号 / root | Deletes a transcode template. |
| `DeleteUser` | root | Deletes a user and all of its access keys. |
| `DeleteWatermarkTemplate` | 用户 / 服务账号 / root | Deletes a watermark template. |
| `DescribeOperationLogs` | 用户 / 服务账号 / root | Queries the operation logs: time, user, access key, action, source IP, request id, status, error code, duration and a summary of the parameters (credentials are masked). |
| `DisableBucket` | 用户 / 服务账号 / root | Disables a bucket: jobs can no longer reference it. |
| `EnableBucket` | 用户 / 服务账号 / root | Enables a bucket again. |
| `GetUser` | root | Queries a user by id or name. |
| `ListAccessKeys` | 用户 / 服务账号 / root | Lists the access keys of a user. |
| `ListBuckets` | 用户 / 服务账号 / root | Lists the buckets of the user. |
| `ListJobs` | 用户 / 服务账号 / root | Lists jobs of the user (newest first). |
| `ListMediaWorkflow` | 用户 / 服务账号 / root | Lists media workflows. |
| `ListMediaWorkflowExecution` | 用户 / 服务账号 / root | Lists workflow executions. |
| `ListNotifications` | 用户 / 服务账号 / root | Lists the job completion notification records of the user (newest first). |
| `ListPipeline` | 用户 / 服务账号 / root | Lists pipelines. |
| `ListSnapshotTemplate` | 用户 / 服务账号 / root | Lists snapshot templates. |
| `ListTranscodeTemplate` | 用户 / 服务账号 / root | Lists transcode templates. |
| `ListUsers` | root | Lists users. |
| `ListWatermarkTemplate` | 用户 / 服务账号 / root | Lists watermark templates. |
| `ListWorkers` | 用户 / 服务账号 / root | Lists the workers that are online and their load. |
| `QueryJob` | 用户 / 服务账号 / root | Queries one job. |
| `QueryJobList` | 用户 / 服务账号 / root | Queries jobs by id. |
| `QueryMediaWorkflowJob` | 用户 / 服务账号 / root | Queries workflow executions by run id. |
| `QueryPipelineList` | 用户 / 服务账号 / root | Queries pipelines by id. |
| `QuerySnapshotTemplateList` | 用户 / 服务账号 / root | Queries snapshot templates by id. |
| `QueryTranscodeTemplateList` | 用户 / 服务账号 / root | Queries transcode templates by id. |
| `QueryWatermarkTemplateList` | 用户 / 服务账号 / root | Queries watermark templates by id. |
| `RegisterBucket` | 用户 / 服务账号 / root | Registers a bucket in the user's own S3 compatible storage. The endpoint must be in the platform allowlist; the credentials are stored encrypted and probed (write, read, list, delete) before the bucket is accepted. |
| `ResendNotification` | 用户 / 服务账号 / root | Queues a notification for another delivery. |
| `SearchMediaWorkflow` | 用户 / 服务账号 / root | Searches media workflows by name. |
| `SearchPipeline` | 用户 / 服务账号 / root | Searches pipelines by name. |
| `SubmitAnalysisJob` | 用户 / 服务账号 / root | Submits a content analysis job (scenes, black frames, silence, loudness). |
| `SubmitJobs` | 用户 / 服务账号 / root | Submits a transcode job with one or more outputs. |
| `SubmitMediaInfoJob` | 用户 / 服务账号 / root | Submits a media information job (ffprobe). |
| `SubmitMediaWorkflowJob` | 用户 / 服务账号 / root | Starts a workflow execution. |
| `SubmitSnapshotJob` | 用户 / 服务账号 / root | Submits a snapshot or sprite job. |
| `SubmitTranscodeJob` | 用户 / 服务账号 / root | Submits a transcode job with a single output. |
| `UpdateAccessKey` | 用户 / 服务账号 / root | Enables or disables an access key. |
| `UpdateBucketCredentials` | 用户 / 服务账号 / root | Replaces the credentials of a bucket in the user's own storage; the new credentials are probed before they are stored. |
| `UpdateMediaWorkflow` | 用户 / 服务账号 / root | Updates a media workflow. |
| `UpdatePipeline` | 用户 / 服务账号 / root | Updates a pipeline. |
| `UpdateSnapshotTemplate` | 用户 / 服务账号 / root | Updates a snapshot template. |
| `UpdateTranscodeTemplate` | 用户 / 服务账号 / root | Updates a transcode template. |
| `UpdateUser` | root | Enables, disables or renames a user. |
| `UpdateWatermarkTemplate` | 用户 / 服务账号 / root | Updates a watermark template. |
| `ValidateBucket` | 用户 / 服务账号 / root | Runs the compatibility probe of a bucket again and records the result. |

## VOD 视频点播（openvod）

API 版本：`2017-03-21`。请求方式：HTTP POST（表单参数）或 GET（查询串），响应 JSON。

| 动作 | 身份 | 说明 |
|---|---|---|
| `AddCategory` | 用户 / 服务账号 / root | Creates a category. |
| `AddVodDomain` | 用户 / 服务账号 / root | Adds a CDN acceleration domain. |
| `AddWatermark` | 用户 / 服务账号 / root | Creates a watermark template. |
| `BatchSetVodDomainConfigs` | 用户 / 服务账号 / root | Sets configuration functions on one or more domains. |
| `CreateTranscodeTemplateGroup` | 用户 / 服务账号 / root | Creates a transcode template group (mirrored to MPS). |
| `CreateUploadAttachedFile` | 用户 / 服务账号 / root | Registers an attached file and returns an upload credential. |
| `CreateUploadImage` | 用户 / 服务账号 / root | Registers an image and returns an upload credential. |
| `CreateUploadVideo` | 用户 / 服务账号 / root | Registers a video and returns an upload credential. |
| `DeleteAttachedFiles` | 用户 / 服务账号 / root | Deletes attached files. |
| `DeleteCategory` | 用户 / 服务账号 / root | Deletes an empty category. |
| `DeleteImage` | 用户 / 服务账号 / root | Deletes an image. |
| `DeleteTranscodeTemplateGroup` | 用户 / 服务账号 / root | Deletes a transcode template group. |
| `DeleteVideo` | 用户 / 服务账号 / root | Deletes a video and its objects. |
| `DeleteVideos` | 用户 / 服务账号 / root | Deletes several videos. |
| `DeleteVodDomain` | 用户 / 服务账号 / root | Removes a CDN domain. |
| `DeleteWatermark` | 用户 / 服务账号 / root | Deletes a watermark template. |
| `DescribeVodDomainConfigs` | 用户 / 服务账号 / root | Queries the configuration of a domain. |
| `DescribeVodDomainUsageData` | 用户 / 服务账号 / root | Queries hourly traffic of a domain. |
| `DescribeVodPlayerAccessKey` | 用户 / 服务账号 / root | Returns the play key used for URL authentication. |
| `DescribeVodPreloadTasks` | 用户 / 服务账号 / root | Lists cache preload tasks. |
| `DescribeVodRefreshTasks` | 用户 / 服务账号 / root | Lists cache refresh tasks. |
| `DescribeVodUsageData` | 用户 / 服务账号 / root | Queries the daily usage of the user (storage, transcode, CDN). |
| `GetAttachedFileInfo` | 用户 / 服务账号 / root | Queries an attached file. |
| `GetCategories` | 用户 / 服务账号 / root | Lists root categories with their sub-categories, or the sub-categories of one category. |
| `GetImageInfo` | 用户 / 服务账号 / root | Queries an image. |
| `GetMediaInfo` | 用户 / 服务账号 / root | Queries a media asset with its source and transcode information. |
| `GetMessageCallback` | 用户 / 服务账号 / root | Queries the callback configuration of the user. |
| `GetPlayInfo` | 用户 / 服务账号 / root | Returns the playable renditions of a video. |
| `GetTranscodeTask` | 用户 / 服务账号 / root | Queries a transcode task. |
| `GetTranscodeTemplateGroup` | 用户 / 服务账号 / root | Queries a transcode template group. |
| `GetURLUploadInfo` | 用户 / 服务账号 / root | Queries URL pull upload jobs. |
| `GetVideoInfo` | 用户 / 服务账号 / root | Queries a video. |
| `GetVideoInfos` | 用户 / 服务账号 / root | Queries several videos. |
| `GetVideoPlayAuth` | 用户 / 服务账号 / root | Returns a PlayAuth token for player SDKs. |
| `GetVodDomain` | 用户 / 服务账号 / root | Queries a CDN domain. |
| `GetWatermark` | 用户 / 服务账号 / root | Queries a watermark template. |
| `ListAttachedFiles` | 用户 / 服务账号 / root | Lists attached files. |
| `ListImages` | 用户 / 服务账号 / root | Lists images. |
| `ListSnapshotJob` | 用户 / 服务账号 / root | Lists the snapshot jobs of a video. |
| `ListTranscodeTask` | 用户 / 服务账号 / root | Lists the transcode tasks of a video. |
| `ListTranscodeTemplateGroups` | 用户 / 服务账号 / root | Lists transcode template groups. |
| `ListVideos` | 用户 / 服务账号 / root | Lists videos. |
| `ListVodDomain` | 用户 / 服务账号 / root | Lists CDN domains. |
| `ListWatermark` | 用户 / 服务账号 / root | Lists watermark templates. |
| `PreloadVodObjectCaches` | 用户 / 服务账号 / root | Preloads objects into edge caches. |
| `RefreshUploadVideo` | 用户 / 服务账号 / root | Issues a new upload credential for a pending video. |
| `RefreshVodObjectCaches` | 用户 / 服务账号 / root | Refreshes cached objects (File) or purges a directory (Directory). |
| `SearchMedia` | 用户 / 服务账号 / root | Searches media by keyword (Title, or the Match parameter) with optional status and category filters. |
| `SetMessageCallback` | 用户 / 服务账号 / root | Configures the callback endpoint of the user. |
| `SetVodPlayerAccessKey` | 用户 / 服务账号 / root | Rotates the play key used for URL authentication. |
| `SubmitSnapshotJob` | 用户 / 服务账号 / root | Submits a snapshot or sprite job. |
| `SubmitTranscodeJobs` | 用户 / 服务账号 / root | Submits a transcode job for a video. |
| `UpdateAttachedFileInfo` | 用户 / 服务账号 / root | Updates the metadata of an attached file. |
| `UpdateCategory` | 用户 / 服务账号 / root | Updates a category. |
| `UpdateImageInfo` | 用户 / 服务账号 / root | Updates the metadata of an image. |
| `UpdateTranscodeTemplateGroup` | 用户 / 服务账号 / root | Updates a transcode template group. |
| `UpdateVideoInfo` | 用户 / 服务账号 / root | Updates the metadata of a video. |
| `UpdateVodDomain` | 用户 / 服务账号 / root | Updates a CDN domain. |
| `UpdateWatermark` | 用户 / 服务账号 / root | Updates a watermark template. |
| `UploadMediaByURL` | 用户 / 服务账号 / root | Pulls videos from URLs into the media library. |

## 用户与访问密钥（MPS 与 VOD 均提供）

API 版本：`2015-05-01`。请求方式：HTTP POST（表单参数）或 GET（查询串），响应 JSON。

| 动作 | 身份 | 说明 |
|---|---|---|
| `CreateAccessKey` | 用户 / 服务账号 / root | Creates an access key for a user. Scope is full (default) or readonly; a readonly key may only call query actions. |
| `CreateUser` | root | Creates a user (tenant) together with its first access key. |
| `DeleteAccessKey` | 用户 / 服务账号 / root | Deletes an access key. |
| `DeleteUser` | root | Deletes a user and all of its access keys. |
| `GetUser` | root | Queries a user by id or name. |
| `ListAccessKeys` | 用户 / 服务账号 / root | Lists the access keys of a user. |
| `ListUsers` | root | Lists users. |
| `UpdateAccessKey` | 用户 / 服务账号 / root | Enables or disables an access key. |
| `UpdateUser` | root | Enables, disables or renames a user. |

