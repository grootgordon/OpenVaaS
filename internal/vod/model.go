package vod

import (
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
)

// Asset statuses.
const (
	StatusUploading   = "Uploading"
	StatusNormal      = "Normal"
	StatusTranscoding = "Transcoding"
	StatusBlocked     = "Blocked"
	StatusDeleted     = "Deleted"
)

// Task statuses (transcode / snapshot / URL upload).
const (
	TaskSubmitted  = "Submitted"
	TaskProcessing = "Processing"
	TaskSuccess    = "Success"
	TaskFail       = "Fail"
	TaskCanceled   = "Canceled"
)

// Upload session kinds.
const (
	KindVideo    = "video"
	KindImage    = "image"
	KindAttached = "attached"
)

// Callback event types.
const (
	EventUploadComplete      = "UploadComplete"
	EventTranscodeComplete   = "TranscodeComplete"
	EventSnapshotComplete    = "SnapshotComplete"
	EventImageUploadComplete = "ImageUploadComplete"
	EventFileUploadComplete  = "FileUploadComplete"
	EventURLUploadComplete   = "URLUploadComplete"
)

// TenantSettings holds the per-tenant VOD configuration.
type TenantSettings struct {
	TenantID              int64
	Bucket                string
	Store                 string
	MPSPipelineID         int64
	QuotaStorageBytes     int64
	QuotaTranscodeSeconds int64
	PlayKey               string // plaintext; decrypted on load
	CallbackURL           string
	CallbackKey           string // plaintext; decrypted on load
	CallbackEvents        []string
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

// Category is a media category (tree, up to 3 levels).
type Category struct {
	ID        int64      `json:"CategoryId"`
	TenantID  int64      `json:"-"`
	ParentID  int64      `json:"ParentId"`
	Name      string     `json:"CategoryName"`
	Level     int        `json:"Level"`
	Sort      int        `json:"SortValue"`
	CreatedAt time.Time  `json:"CreationTime"`
	UpdatedAt time.Time  `json:"ModificationTime"`
	Children  []Category `json:"SubCategories,omitempty"`
}

// Video is a media asset.
type Video struct {
	VideoID         string
	TenantID        int64
	Title           string
	Description     string
	CategoryID      int64
	Tags            []string
	Status          string
	CoverKey        string // object key of the cover image
	Duration        float64
	MediaInfo       *ffmpeg.MediaInfo
	Bucket          string
	SourceKey       string
	SourceSize      int64
	SourceETag      string
	TemplateGroupID int64
	WorkflowID      int64
	UserData        string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Stream is one transcoded rendition of a video.
type Stream struct {
	ID         string
	VideoID    string
	TenantID   int64
	TaskID     string
	JobID      string
	Definition string
	Format     string
	Codec      string
	Width      int
	Height     int
	FPS        float64
	Bitrate    int64
	Duration   float64
	Size       int64
	ObjectKey  string
	MasterKey  string
	Encrypt    bool
	Status     string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Image is an image asset.
type Image struct {
	ImageID     string
	TenantID    int64
	Title       string
	Description string
	CategoryID  int64
	Tags        []string
	Bucket      string
	ObjectKey   string
	Size        int64
	Width       int
	Height      int
	Format      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// AttachedFile is a supplementary asset (subtitle, material, ...).
type AttachedFile struct {
	FileID    string
	TenantID  int64
	VideoID   string
	Title     string
	FileName  string
	FileExt   string
	Bucket    string
	ObjectKey string
	Size      int64
	Status    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// UploadSession authorizes one upload.
type UploadSession struct {
	ID           string
	Kind         string
	TenantID     int64
	TokenHash    string
	Bucket       string
	ObjectKey    string
	ExpectedSize int64
	Status       string
	ExpiresAt    time.Time
	CreatedAt    time.Time
}

// URLUploadJob is a "pull from URL" upload.
type URLUploadJob struct {
	ClaimID         string
	JobID           string
	TenantID        int64
	SourceURL       string
	FileName        string
	VideoID         string
	Title           string
	CategoryID      int64
	Tags            []string
	Description     string
	CoverURL        string
	TemplateGroupID int64
	UserData        string
	Status          string
	Code            string
	Message         string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// EncryptConfig selects HLS AES-128 encryption for a template.
type EncryptConfig struct {
	// EncryptType: HLS (AES-128 standard encryption)
	EncryptType string `json:"EncryptType"`
}

// MuxConfig is the VOD muxing configuration.
type MuxConfig struct {
	Segment struct {
		Duration string `json:"Duration"`
	} `json:"Segment"`
}

// GroupTemplate is one rendition inside a transcode template group.
type GroupTemplate struct {
	// Fit within the target resolution (none), pad, crop or stretch. Omission keeps MPS padding.
	AdjDarMethod  string         `json:"AdjDarMethod,omitempty"`
	Definition    string         `json:"Definition"`
	Container     string         `json:"Container"`
	Video         ffmpeg.Video   `json:"Video,omitempty"`
	Audio         ffmpeg.Audio   `json:"Audio,omitempty"`
	MuxConfig     *MuxConfig     `json:"MuxConfig,omitempty"`
	WatermarkIDs  []string       `json:"WatermarkIds,omitempty"`
	EncryptConfig *EncryptConfig `json:"EncryptConfig,omitempty"`
	// MpsTemplateID is the id of the mirrored MPS transcode template.
	MpsTemplateID int64 `json:"MpsTemplateId,omitempty"`
}

// TemplateGroup is a set of renditions applied together.
type TemplateGroup struct {
	ID        int64
	TenantID  int64
	Name      string
	IsDefault bool
	Templates []GroupTemplate
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Watermark is a VOD watermark template (mirrors ffmpeg.Watermark).
type Watermark struct {
	ID        int64
	TenantID  int64
	Name      string
	Config    ffmpeg.Watermark
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ExpectedStream describes a rendition a transcode task will produce.
type ExpectedStream struct {
	Definition string `json:"Definition"`
	Format     string `json:"Format"`
	ObjectKey  string `json:"ObjectKey"`
	MasterKey  string `json:"MasterKey,omitempty"`
	Encrypt    bool   `json:"Encrypt,omitempty"`
}

// TranscodeTask tracks one transcode submission.
type TranscodeTask struct {
	TaskID          string
	VideoID         string
	TenantID        int64
	TemplateGroupID int64
	MPSJobID        string
	Status          string
	Streams         []ExpectedStream
	ErrorCode       string
	ErrorMessage    string
	UserData        string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	FinishedAt      *time.Time
}

// SnapshotJob tracks one snapshot submission.
type SnapshotJob struct {
	JobID        string
	VideoID      string
	TenantID     int64
	SnapshotType string
	Config       string
	MPSJobID     string
	Status       string
	Result       string
	ErrorMessage string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Domain is a CDN acceleration domain.
type Domain struct {
	DomainName    string
	TenantID      int64
	CNAME         string
	Status        string
	SourceType    string
	OriginAddress string
	Description   string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// DomainConfig is one configuration function of a domain.
type DomainConfig struct {
	DomainName   string
	FunctionName string
	Config       string
	UpdatedAt    time.Time
}

// RefreshTask is a cache refresh / preload request.
type RefreshTask struct {
	TaskID     string
	TenantID   int64
	TaskType   string
	DomainName string
	ObjectPath string
	Status     string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// EdgeTask is a unit of work handed to edge nodes.
type EdgeTask struct {
	TenantID      int64  `json:"TenantId,omitempty"`
	ID            int64  `json:"Id"`
	RefreshTaskID string `json:"-"`
	Type          string `json:"Type"`
	DomainName    string `json:"DomainName"`
	ObjectPath    string `json:"ObjectPath"`
}

// DomainUsage is hourly traffic reported by edge nodes. NodeID names the
// reporting node; reports without one (older nodes) share the legacy bucket.
type DomainUsage struct {
	TenantID     int64  `json:"TenantId,omitempty"`
	NodeID       string `json:"NodeId,omitempty"`
	DomainName   string `json:"DomainName"`
	HourTs       int64  `json:"HourTs"`
	TrafficBytes int64  `json:"TrafficBytes"`
	HitBytes     int64  `json:"HitBytes"`
	Requests     int64  `json:"Requests"`
}

// Callback is a queued tenant callback.
type Callback struct {
	ID          int64
	TenantID    int64
	EventType   string
	Payload     string
	Status      string
	Attempts    int
	NextRetryAt int64
	LastError   string
	CreatedAt   time.Time
}

// UsageDaily is the per-tenant daily metering record.
type UsageDaily struct {
	TenantID         int64
	Date             string
	StorageBytes     int64
	TranscodeSeconds float64
	CDNTrafficBytes  int64
	CDNRequests      int64
}
