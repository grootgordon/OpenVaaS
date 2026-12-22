# OpenVaaS OpenAPI 动作索引

本文件由 `go run ./cmd/openvaas-apidoc -write` 生成，列出 MPS、VOD 的用户动作和账号管理动作。
参数与示例见 [API-MPS.md](API-MPS.md) 与 [API-VOD.md](API-VOD.md)。

## MPS 媒体处理（openmps）

API 版本：`2014-06-18`。请求方式：HTTP POST（表单参数）或 GET（查询串），响应 JSON。

| 动作 | 身份 | 说明 |
|---|---|---|
| `ActivateMediaWorkflow` | 用户 | Activates a media workflow. |
| `AddMediaWorkflow` | 用户 | Creates a media workflow (DAG of activities). |
| `AddPipeline` | 用户 | Creates a pipeline (job queue, concurrency quota and notification policy). |
| `AddSnapshotTemplate` | 用户 | Creates a snapshot template. |
| `AddTranscodeTemplate` | 用户 | Creates a transcode template. |
| `AddWatermarkTemplate` | 用户 | Creates a watermark template. |
| `CancelJob` | 用户 | Cancels a job. |
| `DeactivateMediaWorkflow` | 用户 | Deactivates a media workflow. |
| `DeleteBucket` | 用户 | Unregisters a bucket. Objects in the bucket are not deleted. |
| `DeleteMediaWorkflow` | 用户 | Deletes a media workflow. |
| `DeletePipeline` | 用户 | Deletes a pipeline. |
| `DeleteSnapshotTemplate` | 用户 | Deletes a snapshot template. |
| `DeleteTranscodeTemplate` | 用户 | Deletes a transcode template. |
| `DeleteWatermarkTemplate` | 用户 | Deletes a watermark template. |
| `DescribeOperationLogs` | 用户 | Queries the operation logs: time, user, access key, action, source IP, request id, status, error code, duration and a summary of the parameters (credentials are masked). |
| `DisableBucket` | 用户 | Disables a bucket: jobs can no longer reference it. |
| `EnableBucket` | 用户 | Enables a bucket again. |
| `GetJobStatistics` | 用户 | Counts jobs by state and daily submissions over the last seven days. |
| `ListBuckets` | 用户 | Lists the buckets of the user. |
| `ListJobs` | 用户 | Lists jobs of the user (newest first). |
| `ListMediaWorkflow` | 用户 | Lists media workflows. |
| `ListMediaWorkflowExecution` | 用户 | Lists workflow executions. |
| `ListNotifications` | 用户 | Lists the job completion notification records of the user (newest first). |
| `ListPipeline` | 用户 | Lists pipelines. |
| `ListSnapshotTemplate` | 用户 | Lists snapshot templates. |
| `ListTranscodeTemplate` | 用户 | Lists transcode templates. |
| `ListWatermarkTemplate` | 用户 | Lists watermark templates. |
| `ListWorkers` | 用户 | Lists the workers that are online and their load. |
| `QueryJob` | 用户 | Queries one job. |
| `QueryJobList` | 用户 | Queries jobs by id. |
| `QueryMediaWorkflowJob` | 用户 | Queries workflow executions by run id. |
| `QueryPipelineList` | 用户 | Queries pipelines by id. |
| `QuerySnapshotTemplateList` | 用户 | Queries snapshot templates by id. |
| `QueryTranscodeTemplateList` | 用户 | Queries transcode templates by id. |
| `QueryWatermarkTemplateList` | 用户 | Queries watermark templates by id. |
| `RegisterBucket` | 用户 | Registers a bucket in the user's own S3 compatible storage. The endpoint must be in the platform allowlist; the credentials are stored encrypted and probed (write, read, list, delete) before the bucket is accepted. |
| `ResendNotification` | 用户 | Queues a notification for another delivery. |
| `SearchMediaWorkflow` | 用户 | Searches media workflows by name. |
| `SearchPipeline` | 用户 | Searches pipelines by name. |
| `SubmitAnalysisJob` | 用户 | Submits a content analysis job (scenes, black frames, silence, loudness). |
| `SubmitJobs` | 用户 | Submits a transcode job with one or more outputs. |
| `SubmitMediaInfoJob` | 用户 | Submits a media information job (ffprobe). |
| `SubmitMediaWorkflowJob` | 用户 | Starts a workflow execution. |
| `SubmitSnapshotJob` | 用户 | Submits a snapshot or sprite job. |
| `SubmitTranscodeJob` | 用户 | Submits a transcode job with a single output. |
| `UpdateBucketCredentials` | 用户 | Replaces the credentials of a bucket in the user's own storage; the new credentials are probed before they are stored. |
| `UpdateMediaWorkflow` | 用户 | Updates a media workflow. |
| `UpdatePipeline` | 用户 | Updates a pipeline. |
| `UpdateSnapshotTemplate` | 用户 | Updates a snapshot template. |
| `UpdateTranscodeTemplate` | 用户 | Updates a transcode template. |
| `UpdateWatermarkTemplate` | 用户 | Updates a watermark template. |
| `ValidateBucket` | 用户 | Runs the compatibility probe of a bucket again and records the result. |

## VOD 视频点播（openvod）

API 版本：`2017-03-21`。请求方式：HTTP POST（表单参数）或 GET（查询串），响应 JSON。

| 动作 | 身份 | 说明 |
|---|---|---|
| `AddCategory` | 用户 | Creates a category. |
| `AddVodDomain` | 用户 | Adds a CDN acceleration domain. |
| `AddWatermark` | 用户 | Creates a watermark template. |
| `BatchSetVodDomainConfigs` | 用户 | Sets configuration functions on one or more domains. |
| `CreateTranscodeTemplateGroup` | 用户 | Creates a transcode template group (mirrored to MPS). |
| `CreateUploadAttachedFile` | 用户 | Registers an attached file and returns an upload credential. |
| `CreateUploadImage` | 用户 | Registers an image and returns an upload credential. |
| `CreateUploadVideo` | 用户 | Registers a video and returns an upload credential. |
| `DeleteAttachedFiles` | 用户 | Deletes attached files. |
| `DeleteCategory` | 用户 | Deletes an empty category. |
| `DeleteImage` | 用户 | Deletes an image. |
| `DeleteTranscodeTemplateGroup` | 用户 | Deletes a transcode template group. |
| `DeleteVideo` | 用户 | Deletes a video and its objects. |
| `DeleteVideos` | 用户 | Deletes several videos. |
| `DeleteVodDomain` | 用户 | Removes a CDN domain. |
| `DeleteWatermark` | 用户 | Deletes a watermark template. |
| `DescribeOperationLogs` | 用户 | Queries the operation logs: time, user, access key, action, source IP, request id, status, error code, duration and a summary of the parameters (credentials are masked). |
| `DescribeVodDomainConfigs` | 用户 | Queries the configuration of a domain. |
| `DescribeVodDomainUsageData` | 用户 | Queries hourly traffic of a domain. |
| `DescribeVodPlayerAccessKey` | 用户 | Returns the play key used for URL authentication. |
| `DescribeVodPreloadTasks` | 用户 | Lists cache preload tasks. |
| `DescribeVodRefreshTasks` | 用户 | Lists cache refresh tasks. |
| `DescribeVodUsageData` | 用户 | Queries the daily usage of the user (storage, transcode, CDN). |
| `GetAttachedFileInfo` | 用户 | Queries an attached file. |
| `GetCategories` | 用户 | Lists root categories with their sub-categories, or the sub-categories of one category. |
| `GetImageInfo` | 用户 | Queries an image. |
| `GetMediaInfo` | 用户 | Queries a media asset with its source and transcode information. |
| `GetMessageCallback` | 用户 | Queries the callback configuration of the user. |
| `GetPlayInfo` | 用户 | Returns the playable renditions of a video. |
| `GetTranscodeTask` | 用户 | Queries a transcode task. |
| `GetTranscodeTemplateGroup` | 用户 | Queries a transcode template group. |
| `GetURLUploadInfo` | 用户 | Queries URL pull upload jobs. |
| `GetVideoInfo` | 用户 | Queries a video. |
| `GetVideoInfos` | 用户 | Queries several videos. |
| `GetVideoPlayAuth` | 用户 | Returns a PlayAuth token for player SDKs. |
| `GetVodDomain` | 用户 | Queries a CDN domain. |
| `GetVodOverview` | 用户 | Returns current account inventory, activity, quotas and consumption. |
| `GetWatermark` | 用户 | Queries a watermark template. |
| `ListAttachedFiles` | 用户 | Lists attached files. |
| `ListImages` | 用户 | Lists images. |
| `ListSnapshotJob` | 用户 | Lists snapshot jobs, optionally filtered by video. |
| `ListTranscodeTask` | 用户 | Lists transcode tasks, optionally filtered by video. |
| `ListTranscodeTemplateGroups` | 用户 | Lists transcode template groups. |
| `ListURLUploadJobs` | 用户 | Lists URL pull jobs, omitting query parameters from source URLs. |
| `ListVideos` | 用户 | Lists videos. |
| `ListVodCallbacks` | 用户 | Lists event deliveries for this account without their payloads. |
| `ListVodDomain` | 用户 | Lists CDN domains. |
| `ListWatermark` | 用户 | Lists watermark templates. |
| `PreloadVodObjectCaches` | 用户 | Preloads objects into edge caches. |
| `RefreshUploadVideo` | 用户 | Issues a new upload credential for a pending video. |
| `RefreshVodObjectCaches` | 用户 | Refreshes cached objects (File) or purges a directory (Directory). |
| `RetryVodCallback` | 用户 | Requeues one failed callback at the current endpoint with its original event ID. |
| `SearchMedia` | 用户 | Searches media by keyword (Title, or the Match parameter) with optional status and category filters. |
| `SetMessageCallback` | 用户 | Configures the callback endpoint of the user. |
| `SetVodPlayerAccessKey` | 用户 | Rotates the play key used for URL authentication. |
| `SubmitSnapshotJob` | 用户 | Submits a snapshot or sprite job. |
| `SubmitTranscodeJobs` | 用户 | Submits a transcode job for a video. |
| `UpdateAttachedFileInfo` | 用户 | Updates the metadata of an attached file. |
| `UpdateCategory` | 用户 | Updates a category. |
| `UpdateImageInfo` | 用户 | Updates the metadata of an image. |
| `UpdateTranscodeTemplateGroup` | 用户 | Updates a transcode template group. |
| `UpdateVideoInfo` | 用户 | Updates the metadata of a video. |
| `UpdateVodDomain` | 用户 | Updates a CDN domain. |
| `UpdateWatermark` | 用户 | Updates a watermark template. |
| `UploadMediaByURL` | 用户 | Pulls videos from URLs into the media library. |

## 账号管理（MPS 与 VOD 均提供）

API 版本：`2015-05-01`。请求方式：HTTP POST（表单参数）或 GET（查询串），响应 JSON。

| 动作 | 身份 | 说明 |
|---|---|---|
| `CreateAccessKey` | 用户 | Creates an access key with full or readonly scope. |
| `CreateUser` | 平台管理员 | Creates a user with an initial access key. |
| `DeleteAccessKey` | 用户 | Deletes an access key. |
| `DeleteUser` | 平台管理员 | Deletes a user and all of its access keys. |
| `GetUser` | 平台管理员 | Queries a user by id or name. |
| `ListAccessKeys` | 用户 | Lists access keys without their secrets. |
| `ListUsers` | 平台管理员 | Lists users. |
| `UpdateAccessKey` | 用户 | Enables or disables an access key. |
| `UpdateUser` | 平台管理员 | Enables, disables or renames a user. |

