package mps

// Contract: the named request and response types of every MPS action. They
// are the single source of truth for the interface: the API handlers bind
// and return them, and the generator derives the OpenAPI document, the
// Markdown reference, the TypeScript types, the SDKs and the contract
// snapshot from them (DESIGN-PLATFORM.md 6.2).
//
// Conventions (section 6.1):
//   - list responses are `XxxList` arrays plus Total / PageNo / PageSize;
//     an empty list is `[]`;
//   - resource ids are strings; `PipelineId` and template ids accept a
//     number or a string on input;
//   - times are `yyyy-MM-ddTHH:mm:ssZ` (UTC).
//
// Every action additionally accepts the common parameters of the protocol
// (`Action`, `Version`, `AccessKeyId`, `Signature`, ...). The signing key
// selects the user. Internal delegation is handled by the gateway.

import (
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// ---------------------------------------------------------------- jobs

// SubmitJobsRequest submits one transcode job with several outputs.
type SubmitJobsRequest struct {
	// Input is the source object in a bucket registered by the user.
	Input Input `json:"Input" validate:"required"`
	// Outputs are the renditions to produce. Outputs that share one
	// `OutputObject` ending in `.m3u8` form a multi-bitrate HLS group.
	Outputs []Output `json:"Outputs" validate:"required"`
	// OutputBucket is the bucket the results are written to; the input
	// bucket by default.
	OutputBucket string `json:"OutputBucket"`
	// OutputLocation is a key prefix inside the output bucket.
	OutputLocation string `json:"OutputLocation"`
	// PipelineID selects the pipeline (queue and notification policy);
	// the user's default pipeline when omitted.
	PipelineID openapi.FlexInt64 `json:"PipelineId"`
	// UserData is returned unchanged in the job and in notifications.
	UserData string `json:"UserData"`
	// ClientRequestID makes the submission idempotent: a repeated value
	// returns the job created first.
	ClientRequestID string `json:"ClientRequestId"`
	// Priority orders jobs in the pipeline, 0 (lowest) to 9 (highest).
	Priority int `json:"Priority"`
}

// SubmitJobsResponse lists the created jobs (one per output group).
type SubmitJobsResponse struct {
	JobList []*Job `json:"JobList"`
}

// SubmitTranscodeJobRequest submits one transcode job with a single output.
type SubmitTranscodeJobRequest struct {
	// Input is the source object.
	Input Input `json:"Input" validate:"required"`
	// Output is the rendition to produce.
	Output Output `json:"Output" validate:"required"`
	// OutputBucket is the bucket the result is written to; the input
	// bucket by default.
	OutputBucket string `json:"OutputBucket"`
	// OutputLocation is a key prefix inside the output bucket.
	OutputLocation string `json:"OutputLocation"`
	// PipelineID selects the pipeline. When omitted, it uses the user's default.
	PipelineID openapi.FlexInt64 `json:"PipelineId"`
	// UserData is returned unchanged in the job and in notifications.
	UserData string `json:"UserData"`
	// ClientRequestID makes the submission idempotent.
	ClientRequestID string `json:"ClientRequestId"`
	// Priority orders jobs in the pipeline, 0 to 9.
	Priority int `json:"Priority"`
}

// SubmitTranscodeJobResponse lists the created job.
type SubmitTranscodeJobResponse struct {
	JobList []*Job `json:"JobList"`
}

// SubmitSnapshotJobRequest submits a snapshot or sprite job.
type SubmitSnapshotJobRequest struct {
	// Input is the source object.
	Input Input `json:"Input" validate:"required"`
	// SnapshotConfig describes the frames to extract.
	SnapshotConfig SnapshotConfig `json:"SnapshotConfig" validate:"required"`
	// OutputBucket is the bucket the images are written to; the input
	// bucket by default.
	OutputBucket string `json:"OutputBucket"`
	// OutputLocation is a key prefix inside the output bucket.
	OutputLocation string `json:"OutputLocation"`
	// PipelineID selects the pipeline. When omitted, it uses the user's default.
	PipelineID openapi.FlexInt64 `json:"PipelineId"`
	// UserData is returned unchanged in the job and in notifications.
	UserData string `json:"UserData"`
	// ClientRequestID makes the submission idempotent.
	ClientRequestID string `json:"ClientRequestId"`
	// Priority orders jobs in the pipeline, 0 to 9.
	Priority int `json:"Priority"`
}

// SubmitSnapshotJobResponse is the created job.
type SubmitSnapshotJobResponse struct {
	Job *Job `json:"Job"`
}

// SubmitMediaInfoJobRequest submits a media information job (ffprobe).
type SubmitMediaInfoJobRequest struct {
	// Input is the source object.
	Input Input `json:"Input" validate:"required"`
	// PipelineID selects the pipeline. When omitted, it uses the user's default.
	PipelineID openapi.FlexInt64 `json:"PipelineId"`
	// UserData is returned unchanged in the job and in notifications.
	UserData string `json:"UserData"`
	// ClientRequestID makes the submission idempotent.
	ClientRequestID string `json:"ClientRequestId"`
	// Priority orders jobs in the pipeline, 0 to 9.
	Priority int `json:"Priority"`
}

// SubmitMediaInfoJobResponse is the created job.
type SubmitMediaInfoJobResponse struct {
	Job *Job `json:"Job"`
}

// SubmitAnalysisJobRequest submits a content analysis job.
type SubmitAnalysisJobRequest struct {
	// Input is the source object.
	Input Input `json:"Input" validate:"required"`
	// AnalysisConfig selects the analyses (scenes, black frames, silence,
	// loudness).
	AnalysisConfig *ffmpeg.AnalysisConfig `json:"AnalysisConfig"`
	// PipelineID selects the pipeline. When omitted, it uses the user's default.
	PipelineID openapi.FlexInt64 `json:"PipelineId"`
	// UserData is returned unchanged in the job and in notifications.
	UserData string `json:"UserData"`
	// ClientRequestID makes the submission idempotent.
	ClientRequestID string `json:"ClientRequestId"`
	// Priority orders jobs in the pipeline, 0 to 9.
	Priority int `json:"Priority"`
}

// SubmitAnalysisJobResponse is the created job.
type SubmitAnalysisJobResponse struct {
	Job *Job `json:"Job"`
}

// QueryJobListRequest queries jobs by id.
type QueryJobListRequest struct {
	// JobIds are the job ids. Pass them as `JobIds.1`, `JobIds.2`, ... or
	// as one comma separated value.
	JobIds []string `json:"JobIds" validate:"required" wire:"indexed"`
	// IncludeFfmpegLog adds FfmpegLog to every job returned.
	IncludeFfmpegLog bool `json:"IncludeFfmpegLog"`
}

// QueryJobListResponse lists the jobs that exist and belong to the tenant.
type QueryJobListResponse struct {
	JobList []*Job `json:"JobList"`
}

// QueryJobRequest queries one job.
type QueryJobRequest struct {
	// JobId is the job to return.
	JobId string `json:"JobId" validate:"required"`
	// IncludeFfmpegLog adds FfmpegLog, the tail of ffmpeg's output of the
	// latest attempt.
	IncludeFfmpegLog bool `json:"IncludeFfmpegLog"`
}

// QueryJobResponse is the job.
type QueryJobResponse struct {
	Job *Job `json:"Job"`
}

// ListJobsRequest lists the tenant's jobs, newest first.
type ListJobsRequest struct {
	// State filters by job state: Submitted, Transcoding, Success, Fail
	// or Canceled.
	State string `json:"State"`
	// JobType filters by type: Transcode, Snapshot, MediaInfo or Analysis.
	JobType string `json:"JobType"`
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
	// PipelineID filters by pipeline.
	PipelineID openapi.FlexInt64 `json:"PipelineId"`
	// StartTime is the inclusive creation time lower bound (RFC3339).
	StartTime string `json:"StartTime"`
	// EndTime is the inclusive creation time upper bound (RFC3339).
	EndTime string `json:"EndTime"`
}

// ListJobsResponse is a page of jobs.
type ListJobsResponse struct {
	JobList  []*Job `json:"JobList"`
	Total    int64  `json:"Total"`
	PageNo   int    `json:"PageNo"`
	PageSize int    `json:"PageSize"`
}

// CancelJobRequest cancels a job.
type CancelJobRequest struct {
	// JobId is the job to cancel. A waiting job is canceled at once; a
	// running job is stopped by its worker.
	JobId string `json:"JobId" validate:"required"`
}

// CancelJobResponse is the job's id and state after the request.
type CancelJobResponse struct {
	JobId string `json:"JobId"`
	State string `json:"State"`
}

// ---------------------------------------------------------------- templates

// TranscodeTemplate is a stored transcode template. The configuration
// fields (Container, Video, Audio, TransConfig, MuxConfig, Watermarks)
// sit next to the id and the metadata.
type TranscodeTemplate struct {
	// TranscodeTemplateId is the template id.
	TranscodeTemplateId string `json:"TranscodeTemplateId"`
	// Name is the template name.
	Name string `json:"Name"`
	// TranscodeTemplate holds the configuration fields.
	ffmpeg.TranscodeTemplate
	// Status is the template status.
	Status string `json:"Status"`
	// CreateTime is when the template was created.
	CreateTime time.Time `json:"CreateTime"`
	// UpdateTime is when the template was last changed.
	UpdateTime time.Time `json:"UpdateTime"`
}

// AddTranscodeTemplateRequest creates a transcode template.
type AddTranscodeTemplateRequest struct {
	// Name is the template name.
	Name string `json:"Name" validate:"required"`
	// Container is the output container format, for example mp4 or hls.
	Container ffmpeg.Container `json:"Container"`
	// Video holds the video codec settings.
	Video ffmpeg.Video `json:"Video"`
	// Audio holds the audio codec settings.
	Audio ffmpeg.Audio `json:"Audio"`
	// TransConfig holds rate control and encoding options.
	TransConfig *ffmpeg.TransConfig `json:"TransConfig"`
	// MuxConfig holds container options.
	MuxConfig *ffmpeg.MuxConfig `json:"MuxConfig"`
	// Watermarks are applied to every output that uses the template.
	Watermarks []ffmpeg.Watermark `json:"Watermarks"`
}

// AddTranscodeTemplateResponse is the created template.
type AddTranscodeTemplateResponse struct {
	TranscodeTemplate TranscodeTemplate `json:"TranscodeTemplate"`
}

// UpdateTranscodeTemplateRequest updates a transcode template. Without
// `Container.Format` only the name changes.
type UpdateTranscodeTemplateRequest struct {
	// TranscodeTemplateId is the template to update.
	TranscodeTemplateId openapi.FlexInt64 `json:"TranscodeTemplateId"`
	// Name is the new template name.
	Name string `json:"Name"`
	// Container is the output container format.
	Container ffmpeg.Container `json:"Container"`
	// Video holds the video codec settings.
	Video ffmpeg.Video `json:"Video"`
	// Audio holds the audio codec settings.
	Audio ffmpeg.Audio `json:"Audio"`
	// TransConfig holds rate control and encoding options.
	TransConfig *ffmpeg.TransConfig `json:"TransConfig"`
	// MuxConfig holds container options.
	MuxConfig *ffmpeg.MuxConfig `json:"MuxConfig"`
	// Watermarks are applied to every output that uses the template.
	Watermarks []ffmpeg.Watermark `json:"Watermarks"`
}

// UpdateTranscodeTemplateResponse is the updated template.
type UpdateTranscodeTemplateResponse struct {
	TranscodeTemplate TranscodeTemplate `json:"TranscodeTemplate"`
}

// DeleteTranscodeTemplateRequest deletes a transcode template.
type DeleteTranscodeTemplateRequest struct {
	// TranscodeTemplateId is the template to delete.
	TranscodeTemplateId openapi.FlexInt64 `json:"TranscodeTemplateId" validate:"required"`
}

// DeleteTranscodeTemplateResponse is the id of the deleted template.
type DeleteTranscodeTemplateResponse struct {
	TranscodeTemplateId string `json:"TranscodeTemplateId"`
}

// ListTranscodeTemplateRequest lists transcode templates.
type ListTranscodeTemplateRequest struct {
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
}

// ListTranscodeTemplateResponse is a page of transcode templates.
type ListTranscodeTemplateResponse struct {
	TranscodeTemplateList []TranscodeTemplate `json:"TranscodeTemplateList"`
	Total                 int64               `json:"Total"`
	PageNo                int                 `json:"PageNo"`
	PageSize              int                 `json:"PageSize"`
}

// QueryTranscodeTemplateListRequest queries transcode templates by id.
type QueryTranscodeTemplateListRequest struct {
	// TranscodeTemplateIds are the template ids. Pass them as
	// `TranscodeTemplateIds.1`, `TranscodeTemplateIds.2`, ... or as one
	// comma separated value.
	TranscodeTemplateIds []string `json:"TranscodeTemplateIds" validate:"required" wire:"indexed"`
}

// QueryTranscodeTemplateListResponse lists the templates that exist and
// belong to the tenant.
type QueryTranscodeTemplateListResponse struct {
	TranscodeTemplateList []TranscodeTemplate `json:"TranscodeTemplateList"`
}

// SnapshotTemplate is a stored snapshot template. The configuration
// fields (Type, Count, Interval, Times, StartTime, EndTime, Width, Height,
// Format, Rows, Cols, ScaleType) sit next to the id and the metadata.
type SnapshotTemplate struct {
	// SnapshotTemplateId is the template id.
	SnapshotTemplateId string `json:"SnapshotTemplateId"`
	// Name is the template name.
	Name string `json:"Name"`
	// SnapshotTemplate holds the configuration fields.
	ffmpeg.SnapshotTemplate
	// Status is the template status.
	Status string `json:"Status"`
	// CreateTime is when the template was created.
	CreateTime time.Time `json:"CreateTime"`
	// UpdateTime is when the template was last changed.
	UpdateTime time.Time `json:"UpdateTime"`
}

// AddSnapshotTemplateRequest creates a snapshot template.
type AddSnapshotTemplateRequest struct {
	// Name is the template name.
	Name string `json:"Name" validate:"required"`
	// SnapshotConfig is the template as a whole; the scalar parameters
	// below override single fields of it.
	SnapshotConfig ffmpeg.SnapshotTemplate `json:"SnapshotConfig"`
	// Type is the snapshot type: normal, sprite or cover.
	Type string `json:"Type"`
	// Count is the number of frames for a normal snapshot.
	Count int `json:"Count"`
	// Interval is the seconds between frames of a normal snapshot.
	Interval float64 `json:"Interval"`
	// Time is a single frame time in seconds.
	Time float64 `json:"Time"`
	// StartTime and EndTime bound a sprite or interval snapshot.
	StartTime float64 `json:"StartTime"`
	EndTime   float64 `json:"EndTime"`
	// Width and Height are the output size in pixels.
	Width  int `json:"Width"`
	Height int `json:"Height"`
	// Format is the image format, for example jpg or png.
	Format string `json:"Format"`
	// Rows and Cols are the sprite sheet layout.
	Rows int `json:"Rows"`
	Cols int `json:"Cols"`
}

// AddSnapshotTemplateResponse is the created template.
type AddSnapshotTemplateResponse struct {
	SnapshotTemplate SnapshotTemplate `json:"SnapshotTemplate"`
}

// UpdateSnapshotTemplateRequest updates a snapshot template. Without any
// snapshot parameter only the name changes.
type UpdateSnapshotTemplateRequest struct {
	// SnapshotTemplateId is the template to update.
	SnapshotTemplateId openapi.FlexInt64 `json:"SnapshotTemplateId"`
	// Name is the new template name.
	Name string `json:"Name"`
	// SnapshotConfig is the template as a whole.
	SnapshotConfig ffmpeg.SnapshotTemplate `json:"SnapshotConfig"`
	// Type is the snapshot type: normal, sprite or cover.
	Type string `json:"Type"`
	// Count is the number of frames for a normal snapshot.
	Count int `json:"Count"`
	// Interval is the seconds between frames of a normal snapshot.
	Interval float64 `json:"Interval"`
	// Time is a single frame time in seconds.
	Time float64 `json:"Time"`
	// StartTime and EndTime bound a sprite or interval snapshot.
	StartTime float64 `json:"StartTime"`
	EndTime   float64 `json:"EndTime"`
	// Width and Height are the output size in pixels.
	Width  int `json:"Width"`
	Height int `json:"Height"`
	// Format is the image format, for example jpg or png.
	Format string `json:"Format"`
	// Rows and Cols are the sprite sheet layout.
	Rows int `json:"Rows"`
	Cols int `json:"Cols"`
}

// UpdateSnapshotTemplateResponse is the updated template.
type UpdateSnapshotTemplateResponse struct {
	SnapshotTemplate SnapshotTemplate `json:"SnapshotTemplate"`
}

// DeleteSnapshotTemplateRequest deletes a snapshot template.
type DeleteSnapshotTemplateRequest struct {
	// SnapshotTemplateId is the template to delete.
	SnapshotTemplateId openapi.FlexInt64 `json:"SnapshotTemplateId" validate:"required"`
}

// DeleteSnapshotTemplateResponse is the id of the deleted template.
type DeleteSnapshotTemplateResponse struct {
	SnapshotTemplateId string `json:"SnapshotTemplateId"`
}

// ListSnapshotTemplateRequest lists snapshot templates.
type ListSnapshotTemplateRequest struct {
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
}

// ListSnapshotTemplateResponse is a page of snapshot templates.
type ListSnapshotTemplateResponse struct {
	SnapshotTemplateList []SnapshotTemplate `json:"SnapshotTemplateList"`
	Total                int64              `json:"Total"`
	PageNo               int                `json:"PageNo"`
	PageSize             int                `json:"PageSize"`
}

// QuerySnapshotTemplateListRequest queries snapshot templates by id.
type QuerySnapshotTemplateListRequest struct {
	// SnapshotTemplateIds are the template ids. Pass them as
	// `SnapshotTemplateIds.1`, `SnapshotTemplateIds.2`, ... or as one
	// comma separated value.
	SnapshotTemplateIds []string `json:"SnapshotTemplateIds" validate:"required" wire:"indexed"`
}

// QuerySnapshotTemplateListResponse lists the templates that exist and
// belong to the tenant.
type QuerySnapshotTemplateListResponse struct {
	SnapshotTemplateList []SnapshotTemplate `json:"SnapshotTemplateList"`
}

// WatermarkTemplate is a stored watermark template. The configuration
// fields (Type, Content, Position, OffsetX, OffsetY, Opacity, Width,
// Height, FontSize, FontColor, FontFile, StartTime, Duration) sit next to
// the id and the metadata.
type WatermarkTemplate struct {
	// WatermarkTemplateId is the template id.
	WatermarkTemplateId string `json:"WatermarkTemplateId"`
	// Name is the template name.
	Name string `json:"Name"`
	// Watermark holds the configuration fields.
	ffmpeg.Watermark
	// Status is the template status.
	Status string `json:"Status"`
	// CreateTime is when the template was created.
	CreateTime time.Time `json:"CreateTime"`
	// UpdateTime is when the template was last changed.
	UpdateTime time.Time `json:"UpdateTime"`
}

// AddWatermarkTemplateRequest creates a watermark template.
type AddWatermarkTemplateRequest struct {
	// Name is the template name.
	Name string `json:"Name" validate:"required"`
	// WatermarkConfig is the template as a whole.
	WatermarkConfig ffmpeg.Watermark `json:"WatermarkConfig"`
}

// AddWatermarkTemplateResponse is the created template.
type AddWatermarkTemplateResponse struct {
	WatermarkTemplate WatermarkTemplate `json:"WatermarkTemplate"`
}

// UpdateWatermarkTemplateRequest updates a watermark template. Without
// `WatermarkConfig` only the name changes.
type UpdateWatermarkTemplateRequest struct {
	// WatermarkTemplateId is the template to update.
	WatermarkTemplateId openapi.FlexInt64 `json:"WatermarkTemplateId"`
	// Name is the new template name.
	Name string `json:"Name"`
	// WatermarkConfig is the template as a whole.
	WatermarkConfig ffmpeg.Watermark `json:"WatermarkConfig"`
}

// UpdateWatermarkTemplateResponse is the updated template.
type UpdateWatermarkTemplateResponse struct {
	WatermarkTemplate WatermarkTemplate `json:"WatermarkTemplate"`
}

// DeleteWatermarkTemplateRequest deletes a watermark template.
type DeleteWatermarkTemplateRequest struct {
	// WatermarkTemplateId is the template to delete.
	WatermarkTemplateId openapi.FlexInt64 `json:"WatermarkTemplateId" validate:"required"`
}

// DeleteWatermarkTemplateResponse is the id of the deleted template.
type DeleteWatermarkTemplateResponse struct {
	WatermarkTemplateId string `json:"WatermarkTemplateId"`
}

// ListWatermarkTemplateRequest lists watermark templates.
type ListWatermarkTemplateRequest struct {
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
}

// ListWatermarkTemplateResponse is a page of watermark templates.
type ListWatermarkTemplateResponse struct {
	WatermarkTemplateList []WatermarkTemplate `json:"WatermarkTemplateList"`
	Total                 int64               `json:"Total"`
	PageNo                int                 `json:"PageNo"`
	PageSize              int                 `json:"PageSize"`
}

// QueryWatermarkTemplateListRequest queries watermark templates by id.
type QueryWatermarkTemplateListRequest struct {
	// WatermarkTemplateIds are the template ids. Pass them as
	// `WatermarkTemplateIds.1`, `WatermarkTemplateIds.2`, ... or as one
	// comma separated value.
	WatermarkTemplateIds []string `json:"WatermarkTemplateIds" validate:"required" wire:"indexed"`
}

// QueryWatermarkTemplateListResponse lists the templates that exist and
// belong to the tenant.
type QueryWatermarkTemplateListResponse struct {
	WatermarkTemplateList []WatermarkTemplate `json:"WatermarkTemplateList"`
}

// ---------------------------------------------------------------- pipelines

// PipelineInfo is a pipeline: a job queue with a notification policy.
type PipelineInfo struct {
	// PipelineId is the pipeline id.
	PipelineId string `json:"PipelineId"`
	// Name is the pipeline name. The user's default pipeline is "default".
	Name string `json:"Name"`
	// State is Active or Paused. Jobs of a paused pipeline wait.
	State string `json:"State"`
	// NotifyConfig is the completion notification policy; the secret is
	// masked in responses.
	NotifyConfig NotifyConfig `json:"NotifyConfig"`
	// CapabilityClass is the worker class that runs the pipeline's jobs.
	CapabilityClass string `json:"CapabilityClass"`
	// MaxConcurrency is how many jobs of the pipeline may be in flight
	// (running or waiting in a queue); 0 means no limit.
	MaxConcurrency int `json:"MaxConcurrency"`
	// CreateTime is when the pipeline was created.
	CreateTime time.Time `json:"CreateTime"`
	// UpdateTime is when the pipeline was last changed.
	UpdateTime time.Time `json:"UpdateTime"`
}

// AddPipelineRequest creates a pipeline.
type AddPipelineRequest struct {
	// Name is the pipeline name. It is unique within the user's account.
	Name string `json:"Name" validate:"required"`
	// State is Active (default) or Paused.
	State string `json:"State"`
	// NotifyConfig is the completion notification policy.
	NotifyConfig NotifyConfig `json:"NotifyConfig"`
	// CapabilityClass selects the worker class that runs the jobs; the
	// default class when omitted.
	CapabilityClass string `json:"CapabilityClass"`
	// MaxConcurrency limits how many jobs are in flight (running or
	// waiting in a queue); 0 (the default) means no limit.
	MaxConcurrency int `json:"MaxConcurrency"`
}

// AddPipelineResponse is the created pipeline.
type AddPipelineResponse struct {
	Pipeline PipelineInfo `json:"Pipeline"`
}

// UpdatePipelineRequest updates a pipeline. Parameters that are omitted
// keep their value.
type UpdatePipelineRequest struct {
	// PipelineId is the pipeline to update.
	PipelineId openapi.FlexInt64 `json:"PipelineId" validate:"required"`
	// Name is the new pipeline name.
	Name string `json:"Name"`
	// State is Active or Paused.
	State string `json:"State"`
	// NotifyConfig is the new notification policy; a policy without `Type`
	// keeps the current one.
	NotifyConfig NotifyConfig `json:"NotifyConfig"`
	// CapabilityClass is the new worker class.
	CapabilityClass string `json:"CapabilityClass"`
	// MaxConcurrency is the new quota; 0 means no limit. Omitted keeps
	// the current value.
	MaxConcurrency int `json:"MaxConcurrency"`
}

// UpdatePipelineResponse is the updated pipeline.
type UpdatePipelineResponse struct {
	Pipeline PipelineInfo `json:"Pipeline"`
}

// DeletePipelineRequest deletes a pipeline.
type DeletePipelineRequest struct {
	// PipelineId is the pipeline to delete.
	PipelineId openapi.FlexInt64 `json:"PipelineId" validate:"required"`
}

// DeletePipelineResponse is the id of the deleted pipeline.
type DeletePipelineResponse struct {
	PipelineId string `json:"PipelineId"`
}

// ListPipelineRequest lists pipelines.
type ListPipelineRequest struct {
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
}

// ListPipelineResponse is a page of pipelines.
type ListPipelineResponse struct {
	PipelineList []PipelineInfo `json:"PipelineList"`
	Total        int64          `json:"Total"`
	PageNo       int            `json:"PageNo"`
	PageSize     int            `json:"PageSize"`
}

// SearchPipelineRequest searches pipelines by name.
type SearchPipelineRequest struct {
	// Name is a substring of the pipeline name.
	Name string `json:"Name"`
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
}

// SearchPipelineResponse is a page of pipelines.
type SearchPipelineResponse struct {
	PipelineList []PipelineInfo `json:"PipelineList"`
	Total        int64          `json:"Total"`
	PageNo       int            `json:"PageNo"`
	PageSize     int            `json:"PageSize"`
}

// QueryPipelineListRequest queries pipelines by id.
type QueryPipelineListRequest struct {
	// PipelineIds are the pipeline ids. Pass them as `PipelineIds.1`,
	// `PipelineIds.2`, ... or as one comma separated value.
	PipelineIds []string `json:"PipelineIds" validate:"required" wire:"indexed"`
}

// QueryPipelineListResponse lists the pipelines that exist and belong to
// the tenant.
type QueryPipelineListResponse struct {
	PipelineList []PipelineInfo `json:"PipelineList"`
}

// ---------------------------------------------------------------- buckets

// CreateBucketRequest registers a platform bucket.
type CreateBucketRequest struct {
	// Bucket is the bucket name; it is unique within the tenant.
	Bucket string `json:"Bucket" validate:"required"`
	// Store is the platform storage instance; the default instance when
	// omitted.
	Store string `json:"Store"`
}

// CreateBucketResponse is the registered bucket.
type CreateBucketResponse struct {
	Bucket *Bucket `json:"Bucket"`
}

// RegisterBucketRequest registers a bucket in the user's own S3
// compatible storage. The bucket must already exist there.
type RegisterBucketRequest struct {
	// Bucket is the bucket name. It is unique within the user's account.
	Bucket string `json:"Bucket" validate:"required"`
	// Endpoint is the S3 compatible endpoint (host or host:port). It must
	// be in the platform's allowlist.
	Endpoint string `json:"Endpoint" validate:"required"`
	// Region is the storage region; the endpoint's default when omitted.
	Region string `json:"Region"`
	// AccessKey is the access key id of the user's storage.
	AccessKey string `json:"AccessKey" validate:"required"`
	// SecretKey is the secret of the user's storage. It is stored
	// encrypted and never returned.
	SecretKey string `json:"SecretKey" validate:"required"`
}

// RegisterBucketResponse is the registered bucket.
type RegisterBucketResponse struct {
	Bucket *Bucket `json:"Bucket"`
}

// UpdateBucketCredentialsRequest replaces the credentials of a bucket in
// the user's own storage.
type UpdateBucketCredentialsRequest struct {
	// Bucket is the bucket to update.
	Bucket string `json:"Bucket" validate:"required"`
	// AccessKey is the new access key id.
	AccessKey string `json:"AccessKey" validate:"required"`
	// SecretKey is the new secret.
	SecretKey string `json:"SecretKey" validate:"required"`
}

// UpdateBucketCredentialsResponse is the updated bucket.
type UpdateBucketCredentialsResponse struct {
	Bucket *Bucket `json:"Bucket"`
}

// ValidateBucketRequest runs the compatibility probe of a bucket again.
type ValidateBucketRequest struct {
	// Bucket is the bucket to probe.
	Bucket string `json:"Bucket" validate:"required"`
}

// ValidateBucketResponse is the bucket with the new validation time.
type ValidateBucketResponse struct {
	Bucket *Bucket `json:"Bucket"`
}

// DisableBucketRequest disables a bucket: jobs can no longer reference it.
type DisableBucketRequest struct {
	// Bucket is the bucket to disable.
	Bucket string `json:"Bucket" validate:"required"`
}

// DisableBucketResponse is the disabled bucket.
type DisableBucketResponse struct {
	Bucket *Bucket `json:"Bucket"`
}

// EnableBucketRequest enables a bucket again.
type EnableBucketRequest struct {
	// Bucket is the bucket to enable.
	Bucket string `json:"Bucket" validate:"required"`
}

// EnableBucketResponse is the enabled bucket.
type EnableBucketResponse struct {
	Bucket *Bucket `json:"Bucket"`
}

// ListBucketsRequest lists the tenant's buckets. It has no parameters.
type ListBucketsRequest struct{}

// ListBucketsResponse lists the buckets.
type ListBucketsResponse struct {
	BucketList []Bucket `json:"BucketList"`
}

// DeleteBucketRequest unregisters a bucket. Objects in the bucket are not
// deleted.
type DeleteBucketRequest struct {
	// Bucket is the bucket to unregister.
	Bucket string `json:"Bucket" validate:"required"`
}

// DeleteBucketResponse is the name of the unregistered bucket.
type DeleteBucketResponse struct {
	Bucket string `json:"Bucket"`
}

// ---------------------------------------------------------------- workflows

// MediaWorkflow is a stored workflow: a DAG of activities.
type MediaWorkflow struct {
	// MediaWorkflowId is the workflow id.
	MediaWorkflowId string `json:"MediaWorkflowId"`
	// Name is the workflow name.
	Name string `json:"Name"`
	// Topology is the DAG: activities and their dependencies.
	Topology Topology `json:"Topology"`
	// State is Active or Inactive. Only active workflows can be started.
	State string `json:"State"`
	// CreateTime is when the workflow was created.
	CreateTime time.Time `json:"CreateTime"`
	// UpdateTime is when the workflow was last changed.
	UpdateTime time.Time `json:"UpdateTime"`
}

// AddMediaWorkflowRequest creates a workflow.
type AddMediaWorkflowRequest struct {
	// Name is the workflow name. It is unique within the user's account.
	Name string `json:"Name" validate:"required"`
	// Topology is the DAG: activities and their dependencies.
	Topology Topology `json:"Topology" validate:"required"`
}

// AddMediaWorkflowResponse is the created workflow.
type AddMediaWorkflowResponse struct {
	MediaWorkflow MediaWorkflow `json:"MediaWorkflow"`
}

// UpdateMediaWorkflowRequest updates a workflow.
type UpdateMediaWorkflowRequest struct {
	// MediaWorkflowId is the workflow to update.
	MediaWorkflowId openapi.FlexInt64 `json:"MediaWorkflowId" validate:"required"`
	// Name is the new workflow name.
	Name string `json:"Name"`
	// Topology is the new DAG; it is replaced as a whole.
	Topology *Topology `json:"Topology"`
}

// UpdateMediaWorkflowResponse is the updated workflow.
type UpdateMediaWorkflowResponse struct {
	MediaWorkflow MediaWorkflow `json:"MediaWorkflow"`
}

// DeleteMediaWorkflowRequest deletes a workflow.
type DeleteMediaWorkflowRequest struct {
	// MediaWorkflowId is the workflow to delete.
	MediaWorkflowId openapi.FlexInt64 `json:"MediaWorkflowId" validate:"required"`
}

// DeleteMediaWorkflowResponse is the id of the deleted workflow.
type DeleteMediaWorkflowResponse struct {
	MediaWorkflowId string `json:"MediaWorkflowId"`
}

// ListMediaWorkflowRequest lists workflows.
type ListMediaWorkflowRequest struct {
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
}

// ListMediaWorkflowResponse is a page of workflows.
type ListMediaWorkflowResponse struct {
	MediaWorkflowList []MediaWorkflow `json:"MediaWorkflowList"`
	Total             int64           `json:"Total"`
	PageNo            int             `json:"PageNo"`
	PageSize          int             `json:"PageSize"`
}

// SearchMediaWorkflowRequest searches workflows by name. It is the same
// handler as ListMediaWorkflow.
type SearchMediaWorkflowRequest struct {
	// Name is a substring of the workflow name.
	Name string `json:"Name"`
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
}

// SearchMediaWorkflowResponse is a page of workflows.
type SearchMediaWorkflowResponse struct {
	MediaWorkflowList []MediaWorkflow `json:"MediaWorkflowList"`
	Total             int64           `json:"Total"`
	PageNo            int             `json:"PageNo"`
	PageSize          int             `json:"PageSize"`
}

// ActivateMediaWorkflowRequest activates a workflow.
type ActivateMediaWorkflowRequest struct {
	// MediaWorkflowId is the workflow to activate.
	MediaWorkflowId openapi.FlexInt64 `json:"MediaWorkflowId" validate:"required"`
}

// ActivateMediaWorkflowResponse is the activated workflow.
type ActivateMediaWorkflowResponse struct {
	MediaWorkflow MediaWorkflow `json:"MediaWorkflow"`
}

// DeactivateMediaWorkflowRequest deactivates a workflow.
type DeactivateMediaWorkflowRequest struct {
	// MediaWorkflowId is the workflow to deactivate.
	MediaWorkflowId openapi.FlexInt64 `json:"MediaWorkflowId" validate:"required"`
}

// DeactivateMediaWorkflowResponse is the deactivated workflow.
type DeactivateMediaWorkflowResponse struct {
	MediaWorkflow MediaWorkflow `json:"MediaWorkflow"`
}

// SubmitMediaWorkflowJobRequest starts a workflow execution.
type SubmitMediaWorkflowJobRequest struct {
	// MediaWorkflowId is the workflow to run.
	MediaWorkflowId openapi.FlexInt64 `json:"MediaWorkflowId" validate:"required"`
	// Input is the source object.
	Input Input `json:"Input" validate:"required"`
	// UserData is passed to every activity of the execution.
	UserData string `json:"UserData"`
	// ClientRequestID makes the submission idempotent.
	ClientRequestID string `json:"ClientRequestId"`
}

// SubmitMediaWorkflowJobResponse is the started execution.
type SubmitMediaWorkflowJobResponse struct {
	RunId                  string             `json:"RunId"`
	MediaWorkflowExecution *WorkflowExecution `json:"MediaWorkflowExecution"`
}

// QueryMediaWorkflowJobRequest queries workflow executions by run id.
type QueryMediaWorkflowJobRequest struct {
	// RunIds are the execution ids. Pass them as `RunIds.1`, `RunIds.2`,
	// ... or as one comma separated value.
	RunIds []string `json:"RunIds" validate:"required" wire:"indexed"`
}

// QueryMediaWorkflowJobResponse lists the executions that exist and belong
// to the tenant.
type QueryMediaWorkflowJobResponse struct {
	MediaWorkflowExecutionList []*WorkflowExecution `json:"MediaWorkflowExecutionList"`
}

// ListMediaWorkflowExecutionRequest lists workflow executions.
type ListMediaWorkflowExecutionRequest struct {
	// MediaWorkflowId filters by workflow.
	MediaWorkflowId openapi.FlexInt64 `json:"MediaWorkflowId"`
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
}

// ListMediaWorkflowExecutionResponse is a page of executions.
type ListMediaWorkflowExecutionResponse struct {
	MediaWorkflowExecutionList []*WorkflowExecution `json:"MediaWorkflowExecutionList"`
	Total                      int64                `json:"Total"`
	PageNo                     int                  `json:"PageNo"`
	PageSize                   int                  `json:"PageSize"`
}

// ---------------------------------------------------------------- notifications

// NotificationInfo is one delivery record of a job completion callback.
type NotificationInfo struct {
	// NotificationId is the record id; ResendNotification takes it.
	NotificationId string `json:"NotificationId"`
	// JobId is the job the callback is about.
	JobId string `json:"JobId"`
	// EventType is the event name, for example TranscodeComplete.
	EventType string `json:"EventType"`
	// Url is the callback address.
	Url string `json:"Url"`
	// Status is Pending, Success or Failed.
	Status string `json:"Status"`
	// Attempts is how often delivery has been tried.
	Attempts int `json:"Attempts"`
	// NextRetryTime is when the next attempt is due.
	NextRetryTime *time.Time `json:"NextRetryTime,omitempty"`
	// LastError is the error of the last attempt.
	LastError string `json:"LastError,omitempty"`
	// CreateTime is when the record was created.
	CreateTime time.Time `json:"CreateTime"`
	// UpdateTime is when the record last changed.
	UpdateTime time.Time `json:"UpdateTime"`
}

// ListNotificationsRequest lists the notification records of the tenant.
type ListNotificationsRequest struct {
	// JobId filters by job.
	JobId string `json:"JobId"`
	// Status filters by delivery status: Pending, Success or Failed.
	Status string `json:"Status"`
	// PageNo is the page number, starting at 1.
	PageNo int `json:"PageNo"`
	// PageSize is the page size, 1 to 100.
	PageSize int `json:"PageSize"`
}

// ListNotificationsResponse is a page of notification records.
type ListNotificationsResponse struct {
	NotificationList []NotificationInfo `json:"NotificationList"`
	Total            int64              `json:"Total"`
	PageNo           int                `json:"PageNo"`
	PageSize         int                `json:"PageSize"`
}

// ResendNotificationRequest queues a notification for another delivery.
type ResendNotificationRequest struct {
	// NotificationId is the record to send again.
	NotificationId openapi.FlexInt64 `json:"NotificationId" validate:"required"`
}

// ResendNotificationResponse is the record after it was queued again.
type ResendNotificationResponse struct {
	Notification NotificationInfo `json:"Notification"`
}

// ---------------------------------------------------------------- workers

// WorkerInfo is a worker as it registers itself.
type WorkerInfo struct {
	// WorkerId is the worker's id.
	WorkerId string `json:"WorkerId"`
	// CapabilityClass is the class of queue it takes jobs from.
	CapabilityClass string `json:"CapabilityClass"`
	// GpuSpec is the GPU spec of a GPU worker, empty otherwise.
	GpuSpec string `json:"GpuSpec,omitempty"`
	// Concurrency is the number of jobs it runs in parallel.
	Concurrency int `json:"Concurrency"`
	// Running is how many jobs it is running right now.
	Running int `json:"Running"`
	// Status is Normal, Draining or Drained.
	Status string `json:"Status"`
	// Version is the worker's version string.
	Version string `json:"Version,omitempty"`
	// StartedAt is when the worker started.
	StartedAt time.Time `json:"StartedAt"`
	// LastHeartbeatAt is its latest heartbeat.
	LastHeartbeatAt time.Time `json:"LastHeartbeatAt"`
}

// ListWorkersRequest lists the workers that are online. It has no
// parameters.
type ListWorkersRequest struct{}

// ListWorkersResponse lists the online workers and their load.
type ListWorkersResponse struct {
	WorkerList []WorkerInfo `json:"WorkerList"`
	Total      int          `json:"Total"`
}

// GetJobStatisticsRequest selects the calendar used for the seven daily totals.
type GetJobStatisticsRequest struct {
	// TimeZone is an IANA time zone, such as Asia/Shanghai. Defaults to UTC.
	TimeZone string `json:"TimeZone"`
}

type DailyJobCount struct {
	// Date is the calendar day in YYYY-MM-DD format.
	Date  string `json:"Date"`
	Total int64  `json:"Total"`
}

type GetJobStatisticsResponse struct {
	// States counts all jobs by their current state.
	States map[string]int64 `json:"States"`
	// Daily lists submissions on each of the last seven days, oldest first.
	Daily []DailyJobCount `json:"Daily"`
}

type ListStorageEndpointsRequest struct{}
type ListStorageEndpointsResponse struct {
	// Endpoints is the effective bucket registration allowlist from the API server configuration.
	Endpoints []EndpointPolicy `json:"Endpoints"`
}
