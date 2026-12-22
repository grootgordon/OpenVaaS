package vod

import "github.com/grootgordon/OpenVaaS/pkg/openapi"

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

type VideoUploadResponse struct {
	VideoID string `json:"VideoId"`
	// Base64-encoded JSON containing the upload gateway address and object path.
	UploadAddress string `json:"UploadAddress"`
	// Base64-encoded JSON containing the temporary upload token and expiry.
	UploadAuth string `json:"UploadAuth"`
}

func videoUploadResponse(ticket *UploadTicket) *VideoUploadResponse {
	return &VideoUploadResponse{VideoID: ticket.ID, UploadAddress: ticket.UploadAddress, UploadAuth: ticket.UploadAuth}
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
