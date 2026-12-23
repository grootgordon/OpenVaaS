package vod

import (
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// CreateUploadVideoRequest describes the source file. The upload ticket
// determines the destination and grants access to the upload gateway.
type CreateUploadVideoRequest struct {
	// Defaults to the source file name without its extension.
	Title string `json:"Title"`
	// Source file name with a supported extension, for example movie.mp4.
	FileName string `json:"FileName" validate:"required"`
	// Expected upload size in bytes.
	FileSize    openapi.FlexInt64 `json:"FileSize"`
	Description string            `json:"Description"`
	// Comma-separated tags.
	Tags       string            `json:"Tags"`
	CoverURL   string            `json:"CoverURL"`
	CategoryID openapi.FlexInt64 `json:"CategoryId"`
	// Optional template group for automatic transcoding after upload.
	TemplateGroupID openapi.FlexInt64 `json:"TemplateGroupId"`
	WorkflowID      openapi.FlexInt64 `json:"WorkflowId"`
	UserData        string            `json:"UserData"`
}

// VideoRequest identifies a video in the signed-in user's library.
type VideoRequest struct {
	VideoID string `json:"VideoId" validate:"required"`
}

// UploadedPart identifies a completed part of a pending video upload.
type UploadedPart struct {
	// One-based part number.
	PartNumber int `json:"PartNumber"`
	// Number of bytes stored for this part.
	Size int64 `json:"Size"`
	// Lowercase hexadecimal SHA-256 digest of the stored bytes.
	SHA256 string `json:"SHA256"`
}

type VideoUploadResponse struct {
	VideoID string `json:"VideoId"`
	// Base64-encoded JSON containing the upload gateway address and object path.
	UploadAddress string `json:"UploadAddress"`
	// Base64-encoded JSON containing the temporary upload token and expiry.
	UploadAuth string `json:"UploadAuth"`
	// Expected file length when provided on the original upload request.
	FileSize int64 `json:"FileSize,omitempty"`
	// On refresh, reuse parts only if both size and digest match the local slice.
	UploadedParts []UploadedPart `json:"UploadedParts,omitempty"`
}

func videoUploadResponse(ticket *UploadTicket) *VideoUploadResponse {
	return &VideoUploadResponse{VideoID: ticket.ID, UploadAddress: ticket.UploadAddress, UploadAuth: ticket.UploadAuth, FileSize: ticket.FileSize, UploadedParts: ticket.UploadedParts}
}

type GetVideoInfoResponse struct {
	Video VideoDTO `json:"Video"`
}

type GetPlayInfoRequest struct {
	VideoID string `json:"VideoId" validate:"required"`
	// Filter by container formats such as hls and mp4.
	Formats []string `json:"Formats"`
	// Filter by rendition definition.
	Definition string `json:"Definition"`
	// Defaults to an enabled playback domain of this account.
	PlayDomain string `json:"PlayDomain"`
	// Playback URL lifetime in seconds.
	AuthTimeout int64 `json:"AuthTimeout"`
}

type PageRequest struct {
	// One-based page number, default 1.
	PageNo int `json:"PageNo"`
	// Items per page, 1 to 100, default 20.
	PageSize int `json:"PageSize"`
}

type PageResult struct {
	Total    int64 `json:"Total"`
	PageNo   int   `json:"PageNo"`
	PageSize int   `json:"PageSize"`
}

type TimeRange struct {
	// Inclusive start of the interval in RFC3339.
	StartTime string `json:"StartTime"`
	// End of the interval in RFC3339.
	EndTime string `json:"EndTime"`
}

type UploadURL struct {
	SourceURL       string            `json:"SourceURL" validate:"required"`
	Title           string            `json:"Title"`
	FileName        string            `json:"FileName"`
	CategoryID      openapi.FlexInt64 `json:"CategoryId"`
	Tags            string            `json:"Tags"`
	Description     string            `json:"Description"`
	CoverURL        string            `json:"CoverURL"`
	TemplateGroupID openapi.FlexInt64 `json:"TemplateGroupId"`
}

type WatermarkRef struct {
	WatermarkID openapi.FlexInt64 `json:"WatermarkId" validate:"required"`
}

type URLUploadInfo struct {
	UploadJobID  string    `json:"UploadJobId"`
	SourceURL    string    `json:"SourceURL"`
	Title        string    `json:"Title"`
	Status       string    `json:"Status"`
	VideoID      string    `json:"VideoId"`
	ErrorCode    string    `json:"ErrorCode"`
	ErrorMessage string    `json:"ErrorMessage"`
	CreationTime time.Time `json:"CreationTime"`
	FinishTime   time.Time `json:"FinishTime"`
}

type ImageDTO struct {
	ImageID          string    `json:"ImageId"`
	Title            string    `json:"Title"`
	Description      string    `json:"Description"`
	CategoryID       int64     `json:"CategoryId"`
	Tags             string    `json:"Tags"`
	URL              string    `json:"URL"`
	Size             int64     `json:"Size"`
	Width            int       `json:"Width"`
	Height           int       `json:"Height"`
	Format           string    `json:"Format"`
	CreationTime     time.Time `json:"CreationTime"`
	ModificationTime time.Time `json:"ModificationTime"`
}

type AttachedFileDTO struct {
	FileID           string    `json:"FileId"`
	VideoID          string    `json:"VideoId"`
	Title            string    `json:"Title"`
	FileName         string    `json:"FileName"`
	FileExt          string    `json:"FileExt"`
	URL              string    `json:"URL"`
	Size             int64     `json:"Size"`
	Status           string    `json:"Status"`
	CreationTime     time.Time `json:"CreationTime"`
	ModificationTime time.Time `json:"ModificationTime"`
}

type TemplateGroupDTO struct {
	TranscodeTemplateGroupID string          `json:"TranscodeTemplateGroupId"`
	Name                     string          `json:"Name"`
	IsDefault                bool            `json:"IsDefault"`
	CreationTime             time.Time       `json:"CreationTime"`
	ModificationTime         time.Time       `json:"ModificationTime"`
	TranscodeTemplateList    []GroupTemplate `json:"TranscodeTemplateList"`
}

type WatermarkDTO struct {
	WatermarkID      string           `json:"WatermarkId"`
	Name             string           `json:"Name"`
	WatermarkConfig  ffmpeg.Watermark `json:"WatermarkConfig"`
	CreationTime     time.Time        `json:"CreationTime"`
	ModificationTime time.Time        `json:"ModificationTime"`
}

type TaskRef struct {
	TaskID  string `json:"TaskId"`
	VideoID string `json:"VideoId"`
}

type TranscodeTaskDTO struct {
	TaskID          string     `json:"TaskId"`
	VideoID         string     `json:"VideoId"`
	TemplateGroupID string     `json:"TemplateGroupId"`
	Status          string     `json:"Status"`
	CreationTime    time.Time  `json:"CreationTime"`
	ErrorCode       string     `json:"ErrorCode"`
	ErrorMessage    string     `json:"ErrorMessage"`
	UserData        string     `json:"UserData"`
	CompleteTime    *time.Time `json:"CompleteTime,omitempty"`
}

type SnapshotJobDTO struct {
	JobID        string          `json:"JobId"`
	VideoID      string          `json:"VideoId"`
	SnapshotType string          `json:"SnapshotType"`
	Status       string          `json:"Status"`
	CreationTime time.Time       `json:"CreationTime"`
	ErrorMessage string          `json:"ErrorMessage"`
	Result       *SnapshotResult `json:"Result,omitempty"`
}

type SnapshotResult struct {
	Snapshots []SnapshotDTO `json:"Snapshots,omitempty"`
	Sprite    *SpriteDTO    `json:"Sprite,omitempty"`
}

type SnapshotDTO struct {
	ID     int     `json:"Id"`
	Object string  `json:"Object"`
	Time   float64 `json:"Time"`
	Width  int     `json:"Width"`
	Height int     `json:"Height"`
	Size   int64   `json:"Size"`
	URL    string  `json:"URL"`
}

type SpriteDTO struct {
	Object     string           `json:"Object"`
	URL        string           `json:"URL"`
	Rows       int              `json:"Rows"`
	Cols       int              `json:"Cols"`
	Count      int              `json:"Count"`
	Interval   float64          `json:"Interval"`
	CellWidth  int              `json:"CellWidth"`
	CellHeight int              `json:"CellHeight"`
	Frames     []SpriteFrameDTO `json:"Frames"`
}

type SpriteFrameDTO struct {
	ID   int     `json:"Id"`
	Time float64 `json:"Time"`
	X    int     `json:"X"`
	Y    int     `json:"Y"`
}

// Supply FileName or ImageExt.
type CreateUploadImageRequest struct {
	Title       string            `json:"Title"`
	ImageExt    string            `json:"ImageExt"`
	FileName    string            `json:"FileName"`
	Description string            `json:"Description"`
	Tags        string            `json:"Tags"`
	CategoryID  openapi.FlexInt64 `json:"CategoryId"`
}

type CreateUploadImageResponse struct {
	ImageID       string `json:"ImageId"`
	UploadAddress string `json:"UploadAddress"`
	UploadAuth    string `json:"UploadAuth"`
}

// Supply FileName or FileExt.
type CreateUploadAttachedFileRequest struct {
	Title    string `json:"Title"`
	FileName string `json:"FileName"`
	FileExt  string `json:"FileExt"`
	VideoID  string `json:"VideoId"`
}

type CreateUploadAttachedFileResponse struct {
	FileID        string `json:"FileId"`
	UploadAddress string `json:"UploadAddress"`
	UploadAuth    string `json:"UploadAuth"`
}

type UploadMediaByURLRequest struct {
	UploadURLs      []UploadURL       `json:"UploadURLs" validate:"required"`
	TemplateGroupID openapi.FlexInt64 `json:"TemplateGroupId"`
	UserData        string            `json:"UserData"`
}

type UploadMediaByURLResponse struct {
	UploadJobIDs []string `json:"UploadJobIds"`
}

type GetURLUploadInfoRequest struct {
	UploadJobIDs []string `json:"UploadJobIds" validate:"required" wire:"indexed"`
}

type GetURLUploadInfoResponse struct {
	URLUploadInfoList []URLUploadInfo `json:"URLUploadInfoList"`
}

type GetVideoInfosRequest struct {
	// Up to 20 video IDs.
	VideoIDs []string `json:"VideoIds" validate:"required" wire:"indexed"`
}

type GetVideoInfosResponse struct {
	VideoList []VideoDTO `json:"VideoList"`
}

type UpdateVideoInfoRequest struct {
	VideoID     string             `json:"VideoId" validate:"required"`
	Title       string             `json:"Title"`
	Description string             `json:"Description"`
	CategoryID  *openapi.FlexInt64 `json:"CategoryId" wire:"optional"`
	Tags        *string            `json:"Tags" wire:"optional"`
	CoverURL    *string            `json:"CoverURL" wire:"optional"`
}

type UpdateVideoInfoResponse struct {
	Video VideoDTO `json:"Video"`
}

type DeleteVideoRequest struct {
	VideoID string `json:"VideoId" validate:"required"`
}

type DeleteVideoResponse struct {
	VideoID string `json:"VideoId"`
}

type DeleteVideosRequest struct {
	VideoIDs []string `json:"VideoIds" validate:"required" wire:"indexed"`
}

type DeleteVideosResponse struct {
	VideoIDs []string `json:"VideoIds"`
}

type ListVideosRequest struct {
	// Uploading, Normal, Transcoding or Blocked.
	Status     string `json:"Status"`
	CategoryID int64  `json:"CategoryId"`
	TimeRange
	SortBy string `json:"SortBy"`
	PageRequest
}

type ListVideosResponse struct {
	VideoList []VideoDTO `json:"VideoList"`
	PageResult
}

type SearchMediaRequest struct {
	Title      string `json:"Title"`
	Match      string `json:"Match"`
	Status     string `json:"Status"`
	CategoryID int64  `json:"CategoryId"`
	PageRequest
}

type SearchMediaResponse struct {
	MediaList []MediaDTO `json:"MediaList"`
	PageResult
}

type GetMediaInfoRequest struct {
	MediaID string `json:"MediaId" validate:"required"`
}

type GetMediaInfoResponse struct {
	MediaInfo MediaDTO `json:"MediaInfo"`
}

type AddCategoryRequest struct {
	ParentID     openapi.FlexInt64 `json:"ParentId"`
	CategoryName string            `json:"CategoryName" validate:"required"`
	SortValue    int               `json:"SortValue"`
}

type AddCategoryResponse struct {
	Category *Category `json:"Category"`
}

type UpdateCategoryRequest struct {
	CategoryID   openapi.FlexInt64 `json:"CategoryId" validate:"required"`
	CategoryName string            `json:"CategoryName"`
	SortValue    *int              `json:"SortValue" wire:"optional"`
}

type UpdateCategoryResponse struct {
	Category *Category `json:"Category"`
}

type DeleteCategoryRequest struct {
	CategoryID int64 `json:"CategoryId" validate:"required"`
}

type DeleteCategoryResponse struct {
	CategoryID int64 `json:"CategoryId"`
}

type GetCategoriesRequest struct {
	CategoryID int64 `json:"CategoryId"`
}

type GetCategoriesResponse struct {
	CategoryList []Category `json:"CategoryList"`
	Total        int        `json:"Total"`
}

type CreateTranscodeTemplateGroupRequest struct {
	Name                  string          `json:"Name" validate:"required"`
	TranscodeTemplateList []GroupTemplate `json:"TranscodeTemplateList" validate:"required"`
	IsDefault             bool            `json:"IsDefault"`
}

type CreateTranscodeTemplateGroupResponse struct {
	TranscodeTemplateGroupID string           `json:"TranscodeTemplateGroupId"`
	TranscodeTemplateGroup   TemplateGroupDTO `json:"TranscodeTemplateGroup"`
}

type UpdateTranscodeTemplateGroupRequest struct {
	GroupID               openapi.FlexInt64 `json:"TranscodeTemplateGroupId" validate:"required"`
	Name                  string            `json:"Name"`
	TranscodeTemplateList []GroupTemplate   `json:"TranscodeTemplateList"`
	IsDefault             *bool             `json:"IsDefault" wire:"optional"`
}

type UpdateTranscodeTemplateGroupResponse struct {
	TranscodeTemplateGroup TemplateGroupDTO `json:"TranscodeTemplateGroup"`
}

type DeleteTranscodeTemplateGroupRequest struct {
	TranscodeTemplateGroupID openapi.FlexInt64 `json:"TranscodeTemplateGroupId" validate:"required"`
}

type DeleteTranscodeTemplateGroupResponse struct {
	TranscodeTemplateGroupID string `json:"TranscodeTemplateGroupId"`
}

type ListTranscodeTemplateGroupsResponse struct {
	TranscodeTemplateGroupList []TemplateGroupDTO `json:"TranscodeTemplateGroupList"`
	PageResult
}

type GetTranscodeTemplateGroupRequest struct {
	TranscodeTemplateGroupID openapi.FlexInt64 `json:"TranscodeTemplateGroupId" validate:"required"`
}

type GetTranscodeTemplateGroupResponse struct {
	TranscodeTemplateGroup TemplateGroupDTO `json:"TranscodeTemplateGroup"`
}

type AddWatermarkRequest struct {
	Name            string           `json:"Name" validate:"required"`
	WatermarkConfig ffmpeg.Watermark `json:"WatermarkConfig" validate:"required"`
}

type AddWatermarkResponse struct {
	WatermarkID string       `json:"WatermarkId"`
	Watermark   WatermarkDTO `json:"Watermark"`
}

type UpdateWatermarkRequest struct {
	WatermarkID     openapi.FlexInt64 `json:"WatermarkId" validate:"required"`
	Name            string            `json:"Name"`
	WatermarkConfig *ffmpeg.Watermark `json:"WatermarkConfig"`
}

type UpdateWatermarkResponse struct {
	Watermark WatermarkDTO `json:"Watermark"`
}

type DeleteWatermarkRequest struct {
	WatermarkID openapi.FlexInt64 `json:"WatermarkId" validate:"required"`
}

type DeleteWatermarkResponse struct {
	WatermarkID string `json:"WatermarkId"`
}

type ListWatermarkResponse struct {
	WatermarkList []WatermarkDTO `json:"WatermarkList"`
	PageResult
}

type GetWatermarkRequest struct {
	WatermarkID openapi.FlexInt64 `json:"WatermarkId" validate:"required"`
}

type GetWatermarkResponse struct {
	Watermark WatermarkDTO `json:"Watermark"`
}

type SubmitTranscodeJobsRequest struct {
	VideoID         string            `json:"VideoId" validate:"required"`
	TemplateGroupID openapi.FlexInt64 `json:"TemplateGroupId" validate:"required"`
	EncryptConfig   *EncryptConfig    `json:"EncryptConfig"`
	WatermarkData   []WatermarkRef    `json:"WatermarkData"`
	UserData        string            `json:"UserData"`
	// MPS pipeline priority from 0 (lowest) to 9 (highest).
	Priority int `json:"Priority"`
}

type SubmitTranscodeJobsResponse struct {
	TranscodeTaskList []TaskRef `json:"TranscodeTaskList"`
}

type GetTranscodeTaskRequest struct {
	TaskID string `json:"TaskId" validate:"required"`
}

type GetTranscodeTaskResponse struct {
	TranscodeTask TranscodeTaskDTO `json:"TranscodeTask"`
}

type ListTranscodeTaskRequest struct {
	// Omit to list jobs for all videos of the signed account.
	VideoID string `json:"VideoId"`
	PageRequest
}

type ListTranscodeTaskResponse struct {
	TranscodeTaskList []TranscodeTaskDTO `json:"TranscodeTaskList"`
	PageResult
}

type SubmitSnapshotJobRequest struct {
	VideoID              string         `json:"VideoId" validate:"required"`
	SnapshotType         string         `json:"SnapshotType"`
	Count                int            `json:"Count"`
	Interval             float64        `json:"Interval"`
	CoverSnapshot        bool           `json:"CoverSnapshot"`
	NormalSnapshotConfig map[string]any `json:"NormalSnapshotConfig"`
	SpriteSnapshotConfig map[string]any `json:"SpriteSnapshotConfig"`
}

type SubmitSnapshotJobResponse struct {
	JobID   string `json:"JobId"`
	VideoID string `json:"VideoId"`
}

type ListSnapshotJobRequest struct {
	// Omit to list jobs for all videos of the signed account.
	VideoID string `json:"VideoId"`
	PageRequest
}

type ListSnapshotJobResponse struct {
	SnapshotJobList []SnapshotJobDTO `json:"SnapshotJobList"`
	PageResult
}

type GetImageInfoRequest struct {
	ImageID string `json:"ImageId" validate:"required"`
}

type GetImageInfoResponse struct {
	ImageInfo ImageDTO `json:"ImageInfo"`
}

type UpdateImageInfoRequest struct {
	ImageID     string             `json:"ImageId" validate:"required"`
	Title       string             `json:"Title"`
	Description string             `json:"Description"`
	CategoryID  *openapi.FlexInt64 `json:"CategoryId" wire:"optional"`
	Tags        *string            `json:"Tags" wire:"optional"`
}

type UpdateImageInfoResponse struct {
	ImageInfo ImageDTO `json:"ImageInfo"`
}

type DeleteImageRequest struct {
	ImageID string `json:"ImageId" validate:"required"`
}

type DeleteImageResponse struct {
	ImageID string `json:"ImageId"`
}

type ListImagesRequest struct {
	CategoryID int64 `json:"CategoryId"`
	PageRequest
}

type ListImagesResponse struct {
	ImageList []ImageDTO `json:"ImageList"`
	PageResult
}

type GetAttachedFileInfoRequest struct {
	FileID string `json:"FileId" validate:"required"`
}

type GetAttachedFileInfoResponse struct {
	AttachedFileInfo AttachedFileDTO `json:"AttachedFileInfo"`
}

type ListAttachedFilesRequest struct {
	VideoID string `json:"VideoId"`
	PageRequest
}

type ListAttachedFilesResponse struct {
	AttachedFileList []AttachedFileDTO `json:"AttachedFileList"`
	PageResult
}

type UpdateAttachedFileInfoRequest struct {
	FileID  string `json:"FileId" validate:"required"`
	Title   string `json:"Title"`
	VideoID string `json:"VideoId"`
}

type UpdateAttachedFileInfoResponse struct {
	AttachedFileInfo AttachedFileDTO `json:"AttachedFileInfo"`
}

type DeleteAttachedFilesRequest struct {
	FileIDs []string `json:"FileIds" validate:"required" wire:"indexed"`
}

type DeleteAttachedFilesResponse struct {
	FileIDs []string `json:"FileIds"`
}

type GetVideoPlayAuthRequest struct {
	VideoID     string `json:"VideoId" validate:"required"`
	AuthTimeout int64  `json:"AuthTimeout"`
	PlayDomain  string `json:"PlayDomain"`
}

type GetVideoPlayAuthResponse struct {
	PlayAuth string `json:"PlayAuth"`
	VideoID  string `json:"VideoId"`
}

type SetMessageCallbackRequest struct {
	// HTTPS notification endpoint. An empty URL disables delivery.
	CallbackURL string   `json:"CallbackURL"`
	AuthKey     string   `json:"AuthKey"`
	EventTypes  []string `json:"EventTypes"`
}

type SetMessageCallbackResponse struct {
}

type GetMessageCallbackRequest struct {
}

type GetMessageCallbackResponse struct {
	MessageCallback *MessageCallback `json:"MessageCallback"`
}

type AddVodDomainRequest struct {
	DomainName    string `json:"DomainName" validate:"required"`
	SourceType    string `json:"SourceType"`
	OriginAddress string `json:"OriginAddress"`
	Description   string `json:"Description"`
}

type AddVodDomainResponse struct {
	Domain DomainDTO `json:"Domain"`
}

type UpdateVodDomainRequest struct {
	DomainName    string `json:"DomainName" validate:"required"`
	SourceType    string `json:"SourceType"`
	OriginAddress string `json:"OriginAddress"`
	Description   string `json:"Description"`
	DomainStatus  string `json:"DomainStatus"`
}

type UpdateVodDomainResponse struct {
	Domain DomainDTO `json:"Domain"`
}

type DeleteVodDomainRequest struct {
	DomainName string `json:"DomainName" validate:"required"`
}

type DeleteVodDomainResponse struct {
	DomainName string `json:"DomainName"`
}

type GetVodDomainRequest struct {
	DomainName string `json:"DomainName" validate:"required"`
}

type GetVodDomainResponse struct {
	Domain DomainDTO `json:"Domain"`
}

type ListVodDomainRequest struct {
	DomainName   string `json:"DomainName"`
	DomainStatus string `json:"DomainStatus"`
	PageRequest
}

type ListVodDomainResponse struct {
	DomainList []DomainDTO `json:"DomainList"`
	PageResult
}

type BatchSetVodDomainConfigsRequest struct {
	DomainNames []string       `json:"DomainNames" validate:"required"`
	Functions   []FunctionSpec `json:"Functions" validate:"required"`
}

type BatchSetVodDomainConfigsResponse struct {
	DomainNames []string `json:"DomainNames"`
}

type DescribeVodDomainConfigsRequest struct {
	DomainName    string   `json:"DomainName" validate:"required"`
	FunctionNames []string `json:"FunctionNames"`
}

type DescribeVodDomainConfigsResponse struct {
	DomainConfigList []DomainConfigDTO `json:"DomainConfigList"`
}

type RefreshVodObjectCachesRequest struct {
	ObjectPath string `json:"ObjectPath" validate:"required"`
	ObjectType string `json:"ObjectType"`
}

type RefreshVodObjectCachesResponse struct {
	RefreshTaskID string `json:"RefreshTaskId"`
	ObjectPath    string `json:"ObjectPath"`
}

type PreloadVodObjectCachesRequest struct {
	ObjectPath string `json:"ObjectPath" validate:"required"`
}

type PreloadVodObjectCachesResponse struct {
	PreloadTaskID string `json:"PreloadTaskId"`
	ObjectPath    string `json:"ObjectPath"`
}

type DescribeVodRefreshTasksResponse struct {
	RefreshTaskList []RefreshTaskDTO `json:"RefreshTaskList"`
	PageResult
}

type DescribeVodPreloadTasksResponse struct {
	PreloadTaskList []RefreshTaskDTO `json:"PreloadTaskList"`
	PageResult
}

type DescribeVodDomainUsageDataRequest struct {
	DomainName string `json:"DomainName" validate:"required"`
	TimeRange
}

type DescribeVodDomainUsageDataResponse struct {
	DomainUsageDataList []DomainUsageDTO `json:"DomainUsageDataList"`
}

type DescribeVodPlayerAccessKeyRequest struct {
}

type DescribeVodPlayerAccessKeyResponse struct {
	AccessKey string `json:"AccessKey"`
}

type SetVodPlayerAccessKeyRequest struct {
	AccessKey string `json:"AccessKey" validate:"required"`
}

type SetVodPlayerAccessKeyResponse struct {
}

type DescribeVodUsageDataRequest struct {
	TimeRange
}

type DescribeVodUsageDataResponse struct {
	UsageDataList []UsageDTO `json:"UsageDataList"`
}
