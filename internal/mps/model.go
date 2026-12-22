package mps

import (
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// Job types.
const (
	JobTypeTranscode = "Transcode"
	JobTypeSnapshot  = "Snapshot"
	JobTypeMediaInfo = "MediaInfo"
	JobTypeAnalysis  = "Analysis"
)

// Job states.
const (
	StateSubmitted   = "Submitted"
	StateTranscoding = "Transcoding"
	StateSuccess     = "Success"
	StateFail        = "Fail"
	StateCanceled    = "Canceled"
	// StateSkipped marks a workflow activity whose dependency failed.
	StateSkipped = "Skipped"
)

// Template kinds.
const (
	KindTranscode = "transcode"
	KindSnapshot  = "snapshot"
	KindWatermark = "watermark"
)

// Pipeline states.
const (
	PipelineActive = "Active"
	PipelinePaused = "Paused"
)

// Workflow states.
const (
	WorkflowActive   = "Active"
	WorkflowInactive = "Inactive"
)

// Input is the source object of a job.
type Input struct {
	Bucket   string `json:"Bucket"`
	Location string `json:"Location,omitempty"`
	Object   string `json:"Object"`
}

// Output is one transcode target. It carries both the request parameters
// (OutputObject, TemplateId, ...) and, once finished, the result metrics.
type Output struct {
	OutputObject string             `json:"OutputObject"`
	TemplateID   openapi.FlexInt64  `json:"TemplateId,omitempty"`
	Template     string             `json:"Template,omitempty"` // inline template JSON
	Variant      string             `json:"Variant,omitempty"`  // variant directory name in multi-rendition HLS groups
	Watermarks   []ffmpeg.Watermark `json:"Watermarks,omitempty"`
	Encryption   *ffmpeg.Encryption `json:"Encryption,omitempty"`
	UserData     string             `json:"UserData,omitempty"`
	State        string             `json:"State,omitempty"`
	// Percent is the progress of this output, 0 to 100.
	Percent      int     `json:"Percent,omitempty"`
	Size         int64   `json:"Size,omitempty"`
	Duration     float64 `json:"Duration,omitempty"`
	Bitrate      int64   `json:"Bitrate,omitempty"`
	Width        int     `json:"Width,omitempty"`
	Height       int     `json:"Height,omitempty"`
	Fps          float64 `json:"Fps,omitempty"`
	Format       string  `json:"Format,omitempty"`
	VideoCodec   string  `json:"VideoCodec,omitempty"`
	AudioCodec   string  `json:"AudioCodec,omitempty"`
	AudioBitrate int64   `json:"AudioBitrate,omitempty"`
	Files        int     `json:"Files,omitempty"`
	MasterObject string  `json:"MasterObject,omitempty"`
	// VariantObject is the object actually produced for this output. It
	// differs from OutputObject for renditions of a multi-variant HLS group.
	VariantObject string `json:"VariantObject,omitempty"`
	Code          string `json:"Code,omitempty"`
	Message       string `json:"Message,omitempty"`
}

// Snapshot is one extracted frame.
type Snapshot struct {
	ID     int     `json:"Id"`
	Object string  `json:"Object"`
	Time   float64 `json:"Time"`
	Width  int     `json:"Width"`
	Height int     `json:"Height"`
	Size   int64   `json:"Size"`
}

// SpriteFrame locates one frame inside a sprite image.
type SpriteFrame struct {
	ID   int     `json:"Id"`
	Time float64 `json:"Time"`
	X    int     `json:"X"`
	Y    int     `json:"Y"`
}

// SpriteResult describes a generated sprite sheet.
type SpriteResult struct {
	Object     string        `json:"Object"`
	Width      int           `json:"Width"`
	Height     int           `json:"Height"`
	Rows       int           `json:"Rows"`
	Cols       int           `json:"Cols"`
	Count      int           `json:"Count"`
	Interval   float64       `json:"Interval"`
	CellWidth  int           `json:"CellWidth"`
	CellHeight int           `json:"CellHeight"`
	Frames     []SpriteFrame `json:"Frames"`
}

// SnapshotConfig are the parameters of a Snapshot job. TemplateId (or an
// inline Template) provides defaults; the scalar fields override them.
type SnapshotConfig struct {
	TemplateID   openapi.FlexInt64 `json:"TemplateId,omitempty"`
	Template     string            `json:"Template,omitempty"`
	OutputObject string            `json:"OutputObject"`
	Type         string            `json:"Type,omitempty"`
	Count        int               `json:"Count,omitempty"`
	Interval     float64           `json:"Interval,omitempty"`
	Time         float64           `json:"Time,omitempty"`
	StartTime    float64           `json:"StartTime,omitempty"`
	EndTime      float64           `json:"EndTime,omitempty"`
	Width        int               `json:"Width,omitempty"`
	Height       int               `json:"Height,omitempty"`
	Format       string            `json:"Format,omitempty"`
	Rows         int               `json:"Rows,omitempty"`
	Cols         int               `json:"Cols,omitempty"`
}

// JobResult is the persisted outcome of a job.
type JobResult struct {
	Outputs   []Output               `json:"Outputs,omitempty"`
	Snapshots []Snapshot             `json:"Snapshots,omitempty"`
	Sprite    *SpriteResult          `json:"Sprite,omitempty"`
	MediaInfo *ffmpeg.MediaInfo      `json:"MediaInfo,omitempty"`
	Analysis  *ffmpeg.AnalysisResult `json:"Analysis,omitempty"`
}

// Job is a media processing job. Its JSON form is the API representation
// returned by QueryJobList / QueryJob.
type Job struct {
	ID         string   `json:"JobId"`
	TenantID   int64    `json:"UserId,omitempty"`
	Type       string   `json:"JobType"`
	State      string   `json:"State"`
	PipelineID int64    `json:"-"`
	Input      Input    `json:"Input"`
	Output     *Output  `json:"Output,omitempty"`
	Outputs    []Output `json:"Outputs,omitempty"`

	OutputBucket        string                 `json:"OutputBucket,omitempty"`
	OutputLocation      string                 `json:"OutputLocation,omitempty"`
	SnapshotConfig      *SnapshotConfig        `json:"SnapshotConfig,omitempty"`
	AnalysisConfig      *ffmpeg.AnalysisConfig `json:"AnalysisConfig,omitempty"`
	Snapshots           []Snapshot             `json:"Snapshots,omitempty"`
	Sprite              *SpriteResult          `json:"Sprite,omitempty"`
	MediaInfo           *ffmpeg.MediaInfo      `json:"MediaInfo,omitempty"`
	Analysis            *ffmpeg.AnalysisResult `json:"Analysis,omitempty"`
	Progress            int                    `json:"Percent"`
	Code                string                 `json:"Code,omitempty"`
	Message             string                 `json:"Message,omitempty"`
	UserData            string                 `json:"UserData,omitempty"`
	ClientRequestID     string                 `json:"ClientRequestId,omitempty"`
	Priority            int                    `json:"Priority,omitempty"`
	Attempts            int                    `json:"Attempts,omitempty"`
	WorkflowExecutionID string                 `json:"WorkflowExecutionId,omitempty"`
	WorkflowNodeID      string                 `json:"WorkflowNodeId,omitempty"`
	CreatedAt           time.Time              `json:"CreateTime"`
	StartedAt           *time.Time             `json:"StartTime,omitempty"`
	FinishedAt          *time.Time             `json:"FinishTime,omitempty"`

	// FfmpegLog is the tail of ffmpeg's output of the latest attempt; it
	// is only filled when the caller asks for it (IncludeFfmpegLog).
	FfmpegLog string `json:"FfmpegLog,omitempty"`

	// Internal scheduling state (never exposed).
	//
	// RequestOutputs are the outputs as submitted. Outputs carries the
	// submitted outputs merged with what the job has produced so far (the
	// API view); a retry starts from RequestOutputs.
	RequestOutputs  []Output `json:"-"`
	WorkerID        string   `json:"-"`
	LeaseUntil      int64    `json:"-"`
	CancelRequested bool     `json:"-"`
}

// Template is a stored preset (transcode, snapshot or watermark).
type Template struct {
	ID        int64     `json:"-"`
	TenantID  int64     `json:"-"`
	Kind      string    `json:"-"`
	Name      string    `json:"Name"`
	Config    string    `json:"-"`
	Status    string    `json:"Status"`
	CreatedAt time.Time `json:"CreateTime"`
	UpdatedAt time.Time `json:"UpdateTime"`
}

// NotifyConfig configures job completion notifications of a pipeline.
type NotifyConfig struct {
	// Type: Webhook | None
	Type   string   `json:"Type"`
	URL    string   `json:"URL,omitempty"`
	Secret string   `json:"Secret,omitempty"`
	Events []string `json:"Events,omitempty"`
}

// Pipeline is a job queue with a notification policy.
type Pipeline struct {
	ID           int64        `json:"-"`
	TenantID     int64        `json:"-"`
	Name         string       `json:"Name"`
	State        string       `json:"State"`
	NotifyConfig NotifyConfig `json:"NotifyConfig"`
	// CapabilityClass selects the worker class that runs this pipeline's
	// jobs (DESIGN-PLATFORM.md 7.4). Empty means the default class.
	CapabilityClass string `json:"CapabilityClass,omitempty"`
	// MaxConcurrency is how many jobs of the pipeline may be in flight
	// (running or waiting in a queue); 0 means no limit.
	MaxConcurrency int       `json:"MaxConcurrency"`
	CreatedAt      time.Time `json:"CreateTime"`
	UpdatedAt      time.Time `json:"UpdateTime"`
}

// Bucket kinds.
const (
	// BucketKindPlatform: a bucket in a storage instance the platform
	// configures; the platform holds the credentials. Only the platform
	// administrator and service accounts create these.
	BucketKindPlatform = "platform"
	// BucketKindOwn: a bucket in the tenant's own S3 compatible storage,
	// registered by the tenant with its own credentials (DESIGN-PLATFORM.md
	// 5.2).
	BucketKindOwn = "own"
)

// Bucket statuses.
const (
	BucketActive   = "Active"
	BucketDisabled = "Disabled"
)

// Bucket registers an object store bucket that jobs may reference. The
// registry key is (tenant, name): a name only ever resolves inside the
// calling tenant.
type Bucket struct {
	Name     string `json:"Bucket"`
	TenantID int64  `json:"UserId,omitempty"`
	Kind     string `json:"Kind"`
	// Store is the platform storage instance of a platform bucket.
	Store string `json:"-"`
	// Endpoint, Region and AccessKeyID describe the tenant's own storage.
	// The secret is never returned.
	Endpoint    string `json:"Endpoint,omitempty"`
	Region      string `json:"Region,omitempty"`
	AccessKeyID string `json:"AccessKeyId,omitempty"`
	Status      string `json:"Status"`
	// SecretCipher is the encrypted secret of an own bucket (never exposed).
	SecretCipher string `json:"-"`
	// LastValidatedAt is when the compatibility probe last succeeded.
	LastValidatedAt *time.Time `json:"LastValidateTime,omitempty"`
	CreatedAt       time.Time  `json:"CreateTime"`
	UpdatedAt       time.Time  `json:"UpdateTime"`
}

// Topology is the DAG of a media workflow (Alibaba Cloud MPS shape).
type Topology struct {
	Activities   map[string]Activity `json:"Activities"`
	Dependencies map[string][]string `json:"Dependencies"`
}

// Activity is one node of a workflow.
type Activity struct {
	// Type: Transcode | Snapshot | MediaInfo | Analysis
	Type       string         `json:"Type"`
	Parameters map[string]any `json:"Parameters,omitempty"`
}

// Workflow is a reusable processing graph.
type Workflow struct {
	ID        int64     `json:"-"`
	TenantID  int64     `json:"-"`
	Name      string    `json:"Name"`
	Topology  Topology  `json:"Topology"`
	State     string    `json:"State"`
	CreatedAt time.Time `json:"CreateTime"`
	UpdatedAt time.Time `json:"UpdateTime"`
}

// ActivityState tracks one activity inside a workflow execution.
type ActivityState struct {
	JobID         string     `json:"JobId"`
	State         string     `json:"State"`
	OutputBucket  string     `json:"OutputBucket,omitempty"`
	OutputObjects []string   `json:"OutputObjects,omitempty"`
	StartTime     *time.Time `json:"StartTime,omitempty"`
	FinishTime    *time.Time `json:"FinishTime,omitempty"`
	Code          string     `json:"Code,omitempty"`
	Message       string     `json:"Message,omitempty"`
}

// WorkflowExecution is one run of a workflow.
type WorkflowExecution struct {
	ID              string                   `json:"RunId"`
	TenantID        int64                    `json:"UserId,omitempty"`
	WorkflowID      int64                    `json:"MediaWorkflowId"`
	State           string                   `json:"State"`
	Input           Input                    `json:"Input"`
	UserData        string                   `json:"UserData,omitempty"`
	ClientRequestID string                   `json:"ClientRequestId,omitempty"`
	Activities      map[string]ActivityState `json:"Activities"`
	CreatedAt       time.Time                `json:"CreateTime"`
	FinishedAt      *time.Time               `json:"FinishTime,omitempty"`

	WorkerID   string `json:"-"`
	LeaseUntil int64  `json:"-"`
}

// Notification is a queued job completion callback.
type Notification struct {
	ID          int64
	JobID       string
	EventType   string
	URL         string
	Payload     string
	Status      string
	Attempts    int
	NextRetryAt int64
	LastError   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Event type names used in notifications.
const (
	EventTranscodeComplete = "TranscodeComplete"
	EventSnapshotComplete  = "SnapshotComplete"
	EventMediaInfoComplete = "MediaInfoComplete"
	EventAnalysisComplete  = "AnalysisComplete"
)

// EventTypeForJob returns the completion event name of a job type.
func EventTypeForJob(jobType string) string {
	switch jobType {
	case JobTypeTranscode:
		return EventTranscodeComplete
	case JobTypeSnapshot:
		return EventSnapshotComplete
	case JobTypeMediaInfo:
		return EventMediaInfoComplete
	case JobTypeAnalysis:
		return EventAnalysisComplete
	}
	return jobType + "Complete"
}

// Terminal reports whether a job state is final.
func Terminal(state string) bool {
	return state == StateSuccess || state == StateFail || state == StateCanceled
}
