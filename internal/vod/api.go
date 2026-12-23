package vod

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// APIVersion is the VOD API version (same as Alibaba Cloud VOD).
const APIVersion = "2017-03-21"

func registerTyped[Req any, Resp any](srv *openapi.Server, svc *Service, name, doc string, h openapi.TypedHandler[Req, Resp]) {
	openapi.RegisterTyped(srv, APIVersion, name, openapi.AuthUser, doc, func(ctx context.Context, req *openapi.Request, in *Req) (*Resp, error) {
		if _, err := svc.Settings(ctx, req.TenantID()); err != nil {
			return nil, err
		}
		return h(ctx, req, in)
	})
	srv.SetUserScope(name, openapi.UserScopeResource)
}

// RegisterActions registers every VOD OpenAPI action.
func RegisterActions(srv *openapi.Server, svc *Service) {
	registerTyped(srv, svc, "GetVodOverview", "Returns current account inventory, activity, quotas and consumption.", func(ctx context.Context, req *openapi.Request, _ *GetVodOverviewRequest) (*GetVodOverviewResponse, error) {
		return svc.store.overview(ctx, req.TenantID())
	})

	// ------------------------------------------------------------ upload
	registerTyped(srv, svc, "CreateUploadVideo", "Registers a video and returns an upload credential.", func(ctx context.Context, req *openapi.Request, in *CreateUploadVideoRequest) (*VideoUploadResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		ticket, err := svc.CreateUploadVideo(ctx, tenantID, CreateUploadInput{
			Title: in.Title, FileName: in.FileName, FileSize: in.FileSize.Int64(), Description: in.Description,
			Tags: in.Tags, CoverURL: in.CoverURL, CategoryID: in.CategoryID.Int64(),
			TemplateGroupID: in.TemplateGroupID.Int64(), WorkflowID: in.WorkflowID.Int64(), UserData: in.UserData,
		})
		if err != nil {
			return nil, err
		}
		return videoUploadResponse(ticket), nil
	})

	registerTyped(srv, svc, "RefreshUploadVideo", "Issues a new upload credential for a pending video.", func(ctx context.Context, req *openapi.Request, in *VideoRequest) (*VideoUploadResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		ticket, err := svc.RefreshUpload(ctx, tenantID, KindVideo, in.VideoID)
		if err != nil {
			return nil, err
		}
		return videoUploadResponse(ticket), nil
	})

	registerTyped(srv, svc, "CreateUploadImage", "Registers an image and returns an upload credential.", func(ctx context.Context, req *openapi.Request, in *CreateUploadImageRequest) (*CreateUploadImageResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		fileName := in.FileName
		if fileName == "" {
			if in.ImageExt == "" {
				return nil, openapi.MissingParameter("ImageExt")
			}
			fileName = "image." + strings.TrimPrefix(in.ImageExt, ".")
		}
		ticket, err := svc.CreateUploadImage(ctx, tenantID, in.Title, fileName, in.Description, in.Tags, in.CategoryID.Int64())
		if err != nil {
			return nil, err
		}
		return &CreateUploadImageResponse{ImageID: ticket.ID, UploadAddress: ticket.UploadAddress, UploadAuth: ticket.UploadAuth}, nil
	})

	registerTyped(srv, svc, "CreateUploadAttachedFile", "Registers an attached file and returns an upload credential.", func(ctx context.Context, req *openapi.Request, in *CreateUploadAttachedFileRequest) (*CreateUploadAttachedFileResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		fileName := in.FileName
		if fileName == "" {
			if in.FileExt == "" {
				return nil, openapi.MissingParameter("FileExt")
			}
			fileName = "file." + strings.TrimPrefix(in.FileExt, ".")
		}
		ticket, err := svc.CreateUploadAttachedFile(ctx, tenantID, in.Title, fileName, in.VideoID)
		if err != nil {
			return nil, err
		}
		return &CreateUploadAttachedFileResponse{FileID: ticket.ID, UploadAddress: ticket.UploadAddress, UploadAuth: ticket.UploadAuth}, nil
	})

	registerTyped(srv, svc, "UploadMediaByURL", "Pulls videos from URLs into the media library.", func(ctx context.Context, req *openapi.Request, in *UploadMediaByURLRequest) (*UploadMediaByURLResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		items := make([]UploadURLItem, 0, len(in.UploadURLs))
		for _, u := range in.UploadURLs {
			items = append(items, UploadURLItem{
				SourceURL: u.SourceURL, Title: u.Title, FileName: u.FileName, CategoryID: u.CategoryID.Int64(),
				Tags: u.Tags, Description: u.Description, CoverURL: u.CoverURL, TemplateGroupID: u.TemplateGroupID.Int64(),
			})
		}
		ids, err := svc.UploadMediaByURL(ctx, tenantID, items, in.TemplateGroupID.Int64(), in.UserData)
		if err != nil {
			return nil, err
		}
		return &UploadMediaByURLResponse{UploadJobIDs: ids}, nil
	})

	registerTyped(srv, svc, "GetURLUploadInfo", "Queries URL pull upload jobs.", func(ctx context.Context, req *openapi.Request, in *GetURLUploadInfoRequest) (*GetURLUploadInfoResponse, error) {
		tenantID := req.TenantID()
		ids, err := idList(req, "UploadJobIds")
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, openapi.MissingParameter("UploadJobIds")
		}
		jobs, err := svc.GetURLUploadInfo(ctx, tenantID, ids)
		if err != nil {
			return nil, err
		}
		out := make([]URLUploadInfo, 0, len(jobs))
		for _, j := range jobs {
			out = append(out, urlUploadInfo(j, req.Principal.Scope == openapi.ScopeReadonly))
		}
		return &GetURLUploadInfoResponse{URLUploadInfoList: out}, nil
	})

	registerTyped(srv, svc, "ListURLUploadJobs", "Lists URL pull jobs, omitting query parameters from source URLs.", func(ctx context.Context, req *openapi.Request, in *ListURLUploadJobsRequest) (*ListURLUploadJobsResponse, error) {
		page, size, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		return svc.store.listPulls(ctx, req.TenantID(), req.String("UploadJobId"), page, size)
	})

	// ------------------------------------------------------------ media
	registerTyped(srv, svc, "GetVideoInfo", "Queries a video.", func(ctx context.Context, req *openapi.Request, in *VideoRequest) (*GetVideoInfoResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		v, err := svc.GetVideo(ctx, tenantID, in.VideoID)
		if err != nil {
			return nil, err
		}
		return &GetVideoInfoResponse{Video: svc.videoDTO(ctx, v, true)}, nil
	})

	registerTyped(srv, svc, "GetVideoInfos", "Queries several videos.", func(ctx context.Context, req *openapi.Request, in *GetVideoInfosRequest) (*GetVideoInfosResponse, error) {
		tenantID := req.TenantID()
		ids, err := idList(req, "VideoIds")
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, openapi.MissingParameter("VideoIds")
		}
		if len(ids) > 20 {
			return nil, openapi.InvalidParameter("at most 20 video ids per request")
		}
		out := []VideoDTO{}
		for _, id := range ids {
			v, err := svc.GetVideo(ctx, tenantID, id)
			if err != nil {
				if isNotFoundCode(err, "InvalidVideo.NotFound") {
					continue
				}
				return nil, err
			}
			out = append(out, svc.videoDTO(ctx, v, true))
		}
		return &GetVideoInfosResponse{VideoList: out}, nil
	})

	registerTyped(srv, svc, "UpdateVideoInfo", "Updates the metadata of a video.", func(ctx context.Context, req *openapi.Request, in *UpdateVideoInfoRequest) (*UpdateVideoInfoResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		upd := UpdateVideoInput{Title: in.Title, Tags: in.Tags, CoverURL: in.CoverURL}
		if req.Params.Has("Description") {
			upd.Description = &in.Description
		}
		if in.CategoryID != nil {
			id := in.CategoryID.Int64()
			upd.CategoryID = &id
		}
		v, err := svc.UpdateVideo(ctx, tenantID, in.VideoID, upd)
		if err != nil {
			return nil, err
		}
		return &UpdateVideoInfoResponse{Video: svc.videoDTO(ctx, v, false)}, nil
	})

	registerTyped(srv, svc, "DeleteVideo", "Deletes a video and its objects.", func(ctx context.Context, req *openapi.Request, in *DeleteVideoRequest) (*DeleteVideoResponse, error) {
		tenantID := req.TenantID()
		id := req.String("VideoId")
		if id == "" {
			return nil, openapi.MissingParameter("VideoId")
		}
		if err := svc.DeleteVideo(ctx, tenantID, id); err != nil {
			return nil, err
		}
		return &DeleteVideoResponse{VideoID: id}, nil
	})

	registerTyped(srv, svc, "DeleteVideos", "Deletes several videos.", func(ctx context.Context, req *openapi.Request, in *DeleteVideosRequest) (*DeleteVideosResponse, error) {
		tenantID := req.TenantID()
		ids, err := idList(req, "VideoIds")
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, openapi.MissingParameter("VideoIds")
		}
		for _, id := range ids {
			if err := svc.DeleteVideo(ctx, tenantID, id); err != nil {
				return nil, err
			}
		}
		return &DeleteVideosResponse{VideoIDs: ids}, nil
	})

	registerTyped(srv, svc, "ListVideos", "Lists videos.", func(ctx context.Context, req *openapi.Request, in *ListVideosRequest) (*ListVideosResponse, error) {
		tenantID := req.TenantID()
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		categoryID, err := req.Int64("CategoryId")
		if err != nil {
			return nil, err
		}
		start, err := req.Time("StartTime")
		if err != nil {
			return nil, err
		}
		end, err := req.Time("EndTime")
		if err != nil {
			return nil, err
		}
		f := VideoFilter{
			Status: req.String("Status"), CategoryID: categoryID, StartTime: start, EndTime: end,
			Asc: strings.EqualFold(req.String("SortBy"), "CreationTime:Asc"),
		}
		videos, total, err := svc.ListVideos(ctx, tenantID, f, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]VideoDTO, 0, len(videos))
		for i := range videos {
			out = append(out, svc.videoDTO(ctx, &videos[i], false))
		}
		return &ListVideosResponse{VideoList: out, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})
	registerTyped(srv, svc, "SearchMedia", "Searches media by keyword (Title, or the Match parameter) with optional status and category filters.", func(ctx context.Context, req *openapi.Request, in *SearchMediaRequest) (*SearchMediaResponse, error) {
		tenantID := req.TenantID()
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		keyword := req.String("Title")
		if keyword == "" {
			keyword = req.String("Match")
		}
		categoryID, err := req.Int64("CategoryId")
		if err != nil {
			return nil, err
		}
		videos, total, err := svc.ListVideos(ctx, tenantID, VideoFilter{
			Status: req.String("Status"), CategoryID: categoryID, Keyword: keyword,
		}, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]MediaDTO, 0, len(videos))
		for i := range videos {
			out = append(out, svc.mediaDTO(ctx, &videos[i], false))
		}
		return &SearchMediaResponse{MediaList: out, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})

	registerTyped(srv, svc, "GetMediaInfo", "Queries a media asset with its source and transcode information.", func(ctx context.Context, req *openapi.Request, in *GetMediaInfoRequest) (*GetMediaInfoResponse, error) {
		tenantID := req.TenantID()
		id := req.String("MediaId")
		if id == "" {
			return nil, openapi.MissingParameter("MediaId")
		}
		v, err := svc.GetVideo(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		return &GetMediaInfoResponse{MediaInfo: svc.mediaDTO(ctx, v, true)}, nil
	})

	// ------------------------------------------------------------ categories
	registerTyped(srv, svc, "AddCategory", "Creates a category.", func(ctx context.Context, req *openapi.Request, in *AddCategoryRequest) (*AddCategoryResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		c, err := svc.AddCategory(ctx, tenantID, in.ParentID.Int64(), in.CategoryName, in.SortValue)
		if err != nil {
			return nil, err
		}
		return &AddCategoryResponse{Category: c}, nil
	})

	registerTyped(srv, svc, "UpdateCategory", "Updates a category.", func(ctx context.Context, req *openapi.Request, in *UpdateCategoryRequest) (*UpdateCategoryResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		c, err := svc.UpdateCategory(ctx, tenantID, in.CategoryID.Int64(), in.CategoryName, in.SortValue)
		if err != nil {
			return nil, err
		}
		return &UpdateCategoryResponse{Category: c}, nil
	})

	registerTyped(srv, svc, "DeleteCategory", "Deletes an empty category.", func(ctx context.Context, req *openapi.Request, in *DeleteCategoryRequest) (*DeleteCategoryResponse, error) {
		tenantID := req.TenantID()
		id, err := req.Int64("CategoryId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("CategoryId")
		}
		if err := svc.DeleteCategory(ctx, tenantID, id); err != nil {
			return nil, err
		}
		return &DeleteCategoryResponse{CategoryID: id}, nil
	})

	registerTyped(srv, svc, "GetCategories", "Lists root categories with their sub-categories, or the sub-categories of one category.", func(ctx context.Context, req *openapi.Request, in *GetCategoriesRequest) (*GetCategoriesResponse, error) {
		tenantID := req.TenantID()
		id, err := req.Int64("CategoryId")
		if err != nil {
			return nil, err
		}
		cats, err := svc.GetCategories(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		return &GetCategoriesResponse{CategoryList: cats, Total: len(cats)}, nil
	})

	// ------------------------------------------------------------ transcode templates
	registerTyped(srv, svc, "CreateTranscodeTemplateGroup", "Creates a transcode template group (mirrored to MPS).", func(ctx context.Context, req *openapi.Request, in *CreateTranscodeTemplateGroupRequest) (*CreateTranscodeTemplateGroupResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		g, err := svc.CreateTemplateGroup(ctx, tenantID, in.Name, in.TranscodeTemplateList, in.IsDefault)
		if err != nil {
			return nil, err
		}
		return &CreateTranscodeTemplateGroupResponse{TranscodeTemplateGroupID: strconv.FormatInt(g.ID, 10), TranscodeTemplateGroup: groupDTO(g)}, nil
	})

	registerTyped(srv, svc, "UpdateTranscodeTemplateGroup", "Updates a transcode template group.", func(ctx context.Context, req *openapi.Request, in *UpdateTranscodeTemplateGroupRequest) (*UpdateTranscodeTemplateGroupResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		g, err := svc.UpdateTemplateGroup(ctx, tenantID, in.GroupID.Int64(), in.Name, in.TranscodeTemplateList, in.IsDefault)
		if err != nil {
			return nil, err
		}
		return &UpdateTranscodeTemplateGroupResponse{TranscodeTemplateGroup: groupDTO(g)}, nil
	})

	registerTyped(srv, svc, "DeleteTranscodeTemplateGroup", "Deletes a transcode template group.", func(ctx context.Context, req *openapi.Request, in *DeleteTranscodeTemplateGroupRequest) (*DeleteTranscodeTemplateGroupResponse, error) {
		tenantID := req.TenantID()
		id, err := req.Int64("TranscodeTemplateGroupId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("TranscodeTemplateGroupId")
		}
		if err := svc.DeleteTemplateGroup(ctx, tenantID, id); err != nil {
			return nil, err
		}
		return &DeleteTranscodeTemplateGroupResponse{TranscodeTemplateGroupID: strconv.FormatInt(id, 10)}, nil
	})

	registerTyped(srv, svc, "ListTranscodeTemplateGroups", "Lists transcode template groups.", func(ctx context.Context, req *openapi.Request, in *PageRequest) (*ListTranscodeTemplateGroupsResponse, error) {
		tenantID := req.TenantID()
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		groups, total, err := svc.store.ListTemplateGroups(ctx, tenantID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]TemplateGroupDTO, 0, len(groups))
		for i := range groups {
			out = append(out, groupDTO(&groups[i]))
		}
		return &ListTranscodeTemplateGroupsResponse{TranscodeTemplateGroupList: out, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})

	registerTyped(srv, svc, "GetTranscodeTemplateGroup", "Queries a transcode template group.", func(ctx context.Context, req *openapi.Request, in *GetTranscodeTemplateGroupRequest) (*GetTranscodeTemplateGroupResponse, error) {
		tenantID := req.TenantID()
		id, err := req.Int64("TranscodeTemplateGroupId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("TranscodeTemplateGroupId")
		}
		g, err := svc.store.GetTemplateGroup(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		return &GetTranscodeTemplateGroupResponse{TranscodeTemplateGroup: groupDTO(g)}, nil
	})

	// ------------------------------------------------------------ watermarks
	registerTyped(srv, svc, "AddWatermark", "Creates a watermark template.", func(ctx context.Context, req *openapi.Request, in *AddWatermarkRequest) (*AddWatermarkResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		w, err := svc.AddWatermark(ctx, tenantID, in.Name, in.WatermarkConfig)
		if err != nil {
			return nil, err
		}
		return &AddWatermarkResponse{WatermarkID: strconv.FormatInt(w.ID, 10), Watermark: watermarkDTO(w)}, nil
	})

	registerTyped(srv, svc, "UpdateWatermark", "Updates a watermark template.", func(ctx context.Context, req *openapi.Request, in *UpdateWatermarkRequest) (*UpdateWatermarkResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		w, err := svc.UpdateWatermark(ctx, tenantID, in.WatermarkID.Int64(), in.Name, in.WatermarkConfig)
		if err != nil {
			return nil, err
		}
		return &UpdateWatermarkResponse{Watermark: watermarkDTO(w)}, nil
	})

	registerTyped(srv, svc, "DeleteWatermark", "Deletes a watermark template.", func(ctx context.Context, req *openapi.Request, in *DeleteWatermarkRequest) (*DeleteWatermarkResponse, error) {
		tenantID := req.TenantID()
		id, err := req.Int64("WatermarkId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("WatermarkId")
		}
		if err := svc.store.DeleteWatermark(ctx, tenantID, id); err != nil {
			return nil, err
		}
		return &DeleteWatermarkResponse{WatermarkID: strconv.FormatInt(id, 10)}, nil
	})

	registerTyped(srv, svc, "ListWatermark", "Lists watermark templates.", func(ctx context.Context, req *openapi.Request, in *PageRequest) (*ListWatermarkResponse, error) {
		tenantID := req.TenantID()
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		items, total, err := svc.store.ListWatermarks(ctx, tenantID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]WatermarkDTO, 0, len(items))
		for i := range items {
			out = append(out, watermarkDTO(&items[i]))
		}
		return &ListWatermarkResponse{WatermarkList: out, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})

	registerTyped(srv, svc, "GetWatermark", "Queries a watermark template.", func(ctx context.Context, req *openapi.Request, in *GetWatermarkRequest) (*GetWatermarkResponse, error) {
		tenantID := req.TenantID()
		id, err := req.Int64("WatermarkId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("WatermarkId")
		}
		w, err := svc.store.GetWatermark(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		return &GetWatermarkResponse{Watermark: watermarkDTO(w)}, nil
	})

	// ------------------------------------------------------------ transcode jobs
	registerTyped(srv, svc, "SubmitTranscodeJobs", "Submits a transcode job for a video.", func(ctx context.Context, req *openapi.Request, in *SubmitTranscodeJobsRequest) (*SubmitTranscodeJobsResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		opts := TranscodeOptions{UserData: in.UserData, Priority: in.Priority}
		if in.EncryptConfig != nil {
			if !strings.EqualFold(in.EncryptConfig.EncryptType, "HLS") {
				return nil, openapi.InvalidParameter("EncryptConfig.EncryptType must be HLS")
			}
			opts.ForceEncrypt = true
		}
		for _, w := range in.WatermarkData {
			opts.WatermarkIDs = append(opts.WatermarkIDs, w.WatermarkID.Int64())
		}
		task, err := svc.SubmitTranscode(ctx, tenantID, in.VideoID, in.TemplateGroupID.Int64(), opts)
		if err != nil {
			return nil, err
		}
		return &SubmitTranscodeJobsResponse{TranscodeTaskList: []TaskRef{{TaskID: task.TaskID, VideoID: task.VideoID}}}, nil
	})

	registerTyped(srv, svc, "GetTranscodeTask", "Queries a transcode task.", func(ctx context.Context, req *openapi.Request, in *GetTranscodeTaskRequest) (*GetTranscodeTaskResponse, error) {
		tenantID := req.TenantID()
		id := req.String("TaskId")
		if id == "" {
			return nil, openapi.MissingParameter("TaskId")
		}
		t, err := svc.store.GetTranscodeTask(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		return &GetTranscodeTaskResponse{TranscodeTask: taskDTO(t)}, nil
	})

	registerTyped(srv, svc, "ListTranscodeTask", "Lists transcode tasks, optionally filtered by video.", func(ctx context.Context, req *openapi.Request, in *ListTranscodeTaskRequest) (*ListTranscodeTaskResponse, error) {
		tenantID := req.TenantID()
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		videoID := req.String("VideoId")
		if videoID != "" {
			if _, err := svc.GetVideo(ctx, tenantID, videoID); err != nil {
				return nil, err
			}
		}
		tasks, total, err := svc.store.ListTranscodeTasks(ctx, tenantID, videoID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]TranscodeTaskDTO, 0, len(tasks))
		for i := range tasks {
			out = append(out, taskDTO(&tasks[i]))
		}
		return &ListTranscodeTaskResponse{TranscodeTaskList: out, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})

	// ------------------------------------------------------------ snapshots
	registerTyped(srv, svc, "SubmitSnapshotJob", "Submits a snapshot or sprite job.", func(ctx context.Context, req *openapi.Request, in *SubmitSnapshotJobRequest) (*SubmitSnapshotJobResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		job, err := svc.SubmitSnapshot(ctx, tenantID, SubmitSnapshotInput{
			VideoID: in.VideoID, SnapshotType: in.SnapshotType, Count: in.Count, Interval: in.Interval,
			CoverSnapshot: in.CoverSnapshot, NormalSnapshotConfig: in.NormalSnapshotConfig, SpriteSnapshotConfig: in.SpriteSnapshotConfig,
		})
		if err != nil {
			return nil, err
		}
		return &SubmitSnapshotJobResponse{JobID: job.JobID, VideoID: job.VideoID}, nil
	})

	registerTyped(srv, svc, "ListSnapshotJob", "Lists snapshot jobs, optionally filtered by video.", func(ctx context.Context, req *openapi.Request, in *ListSnapshotJobRequest) (*ListSnapshotJobResponse, error) {
		tenantID := req.TenantID()
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		videoID := req.String("VideoId")
		jobs, total, err := svc.store.ListSnapshotJobs(ctx, tenantID, videoID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]SnapshotJobDTO, 0, len(jobs))
		for i := range jobs {
			out = append(out, svc.snapshotJobDTO(ctx, &jobs[i]))
		}
		return &ListSnapshotJobResponse{SnapshotJobList: out, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})

	// ------------------------------------------------------------ images
	registerTyped(srv, svc, "GetImageInfo", "Queries an image.", func(ctx context.Context, req *openapi.Request, in *GetImageInfoRequest) (*GetImageInfoResponse, error) {
		tenantID := req.TenantID()
		im, err := svc.store.GetImage(ctx, tenantID, req.String("ImageId"))
		if err != nil {
			return nil, err
		}
		return &GetImageInfoResponse{ImageInfo: svc.imageDTO(ctx, im)}, nil
	})

	registerTyped(srv, svc, "UpdateImageInfo", "Updates the metadata of an image.", func(ctx context.Context, req *openapi.Request, in *UpdateImageInfoRequest) (*UpdateImageInfoResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		im, err := svc.store.GetImage(ctx, tenantID, in.ImageID)
		if err != nil {
			return nil, err
		}
		if in.Title != "" {
			im.Title = in.Title
		}
		if req.Params.Has("Description") {
			im.Description = in.Description
		}
		if in.CategoryID != nil {
			if in.CategoryID.Int64() != 0 {
				if _, err := svc.store.GetCategory(ctx, tenantID, in.CategoryID.Int64()); err != nil {
					return nil, err
				}
			}
			im.CategoryID = in.CategoryID.Int64()
		}
		if in.Tags != nil {
			im.Tags = parseTags(*in.Tags)
		}
		if err := svc.store.UpdateImage(ctx, im); err != nil {
			return nil, err
		}
		return &UpdateImageInfoResponse{ImageInfo: svc.imageDTO(ctx, im)}, nil
	})

	registerTyped(srv, svc, "DeleteImage", "Deletes an image.", func(ctx context.Context, req *openapi.Request, in *DeleteImageRequest) (*DeleteImageResponse, error) {
		tenantID := req.TenantID()
		id := req.String("ImageId")
		if id == "" {
			return nil, openapi.MissingParameter("ImageId")
		}
		im, err := svc.store.GetImage(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		if err := svc.store.SoftDeleteImage(ctx, tenantID, id); err != nil {
			return nil, err
		}
		if st, err := svc.store.GetSettings(ctx, tenantID); err == nil {
			if store, err := svc.objectStore(st); err == nil {
				_ = store.Delete(ctx, im.Bucket, im.ObjectKey)
			}
		}
		return &DeleteImageResponse{ImageID: id}, nil
	})

	registerTyped(srv, svc, "ListImages", "Lists images.", func(ctx context.Context, req *openapi.Request, in *ListImagesRequest) (*ListImagesResponse, error) {
		tenantID := req.TenantID()
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		categoryID, err := req.Int64("CategoryId")
		if err != nil {
			return nil, err
		}
		images, total, err := svc.store.ListImages(ctx, tenantID, categoryID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]ImageDTO, 0, len(images))
		for i := range images {
			out = append(out, svc.imageDTO(ctx, &images[i]))
		}
		return &ListImagesResponse{ImageList: out, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})

	// ------------------------------------------------------------ attached files
	registerTyped(srv, svc, "GetAttachedFileInfo", "Queries an attached file.", func(ctx context.Context, req *openapi.Request, in *GetAttachedFileInfoRequest) (*GetAttachedFileInfoResponse, error) {
		tenantID := req.TenantID()
		f, err := svc.store.GetAttachedFile(ctx, tenantID, req.String("FileId"))
		if err != nil {
			return nil, err
		}
		return &GetAttachedFileInfoResponse{AttachedFileInfo: svc.attachedDTO(ctx, f)}, nil
	})

	registerTyped(srv, svc, "ListAttachedFiles", "Lists attached files.", func(ctx context.Context, req *openapi.Request, in *ListAttachedFilesRequest) (*ListAttachedFilesResponse, error) {
		tenantID := req.TenantID()
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		files, total, err := svc.store.ListAttachedFiles(ctx, tenantID, req.String("VideoId"), pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]AttachedFileDTO, 0, len(files))
		for i := range files {
			out = append(out, svc.attachedDTO(ctx, &files[i]))
		}
		return &ListAttachedFilesResponse{AttachedFileList: out, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})

	registerTyped(srv, svc, "UpdateAttachedFileInfo", "Updates the metadata of an attached file.", func(ctx context.Context, req *openapi.Request, in *UpdateAttachedFileInfoRequest) (*UpdateAttachedFileInfoResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		f, err := svc.store.GetAttachedFile(ctx, tenantID, in.FileID)
		if err != nil {
			return nil, err
		}
		if in.Title != "" {
			f.Title = in.Title
		}
		if in.VideoID != "" {
			if _, err := svc.store.GetVideo(ctx, tenantID, in.VideoID); err != nil {
				return nil, err
			}
			f.VideoID = in.VideoID
		}
		if err := svc.store.UpdateAttachedFile(ctx, f); err != nil {
			return nil, err
		}
		return &UpdateAttachedFileInfoResponse{AttachedFileInfo: svc.attachedDTO(ctx, f)}, nil
	})

	registerTyped(srv, svc, "DeleteAttachedFiles", "Deletes attached files.", func(ctx context.Context, req *openapi.Request, in *DeleteAttachedFilesRequest) (*DeleteAttachedFilesResponse, error) {
		tenantID := req.TenantID()
		ids, err := idList(req, "FileIds")
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, openapi.MissingParameter("FileIds")
		}
		st, _ := svc.store.GetSettings(ctx, tenantID)
		for _, id := range ids {
			f, err := svc.store.GetAttachedFile(ctx, tenantID, id)
			if err != nil {
				return nil, err
			}
			if err := svc.store.DeleteAttachedFile(ctx, tenantID, id); err != nil {
				return nil, err
			}
			if st != nil {
				if store, err := svc.objectStore(st); err == nil {
					_ = store.Delete(ctx, f.Bucket, f.ObjectKey)
				}
			}
		}
		return &DeleteAttachedFilesResponse{FileIDs: ids}, nil
	})

	// ------------------------------------------------------------ play
	registerTyped(srv, svc, "GetPlayInfo", "Returns the playable renditions of a video.", func(ctx context.Context, req *openapi.Request, in *GetPlayInfoRequest) (*PlayInfoResult, error) {
		tenantID := req.TenantID()
		in.VideoID = req.String("VideoId")
		if in.VideoID == "" {
			return nil, openapi.MissingParameter("VideoId")
		}
		var err error
		in.Formats, err = req.Strings("Formats")
		if err != nil {
			return nil, err
		}
		in.AuthTimeout, err = req.Int64("AuthTimeout")
		if err != nil {
			return nil, err
		}
		return svc.GetPlayInfo(ctx, tenantID, in.VideoID, in.Formats, req.String("Definition"), req.String("PlayDomain"), in.AuthTimeout)
	})

	registerTyped(srv, svc, "GetVideoPlayAuth", "Returns a PlayAuth token for player SDKs.", func(ctx context.Context, req *openapi.Request, in *GetVideoPlayAuthRequest) (*GetVideoPlayAuthResponse, error) {
		tenantID := req.TenantID()
		videoID := req.String("VideoId")
		if videoID == "" {
			return nil, openapi.MissingParameter("VideoId")
		}
		authTimeout, err := req.Int64("AuthTimeout")
		if err != nil {
			return nil, err
		}
		auth, err := svc.GetPlayAuth(ctx, tenantID, videoID, authTimeout, req.String("PlayDomain"))
		if err != nil {
			return nil, err
		}
		return &GetVideoPlayAuthResponse{PlayAuth: auth, VideoID: videoID}, nil
	})

	// ------------------------------------------------------------ callbacks
	registerTyped(srv, svc, "SetMessageCallback", "Configures the callback endpoint of the user.", func(ctx context.Context, req *openapi.Request, in *SetMessageCallbackRequest) (*SetMessageCallbackResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		if err := svc.SetMessageCallback(ctx, tenantID, in.CallbackURL, in.AuthKey, in.EventTypes); err != nil {
			return nil, err
		}
		return &SetMessageCallbackResponse{}, nil
	})

	registerTyped(srv, svc, "GetMessageCallback", "Queries the callback configuration of the user.", func(ctx context.Context, req *openapi.Request, in *GetMessageCallbackRequest) (*GetMessageCallbackResponse, error) {
		tenantID := req.TenantID()
		cb, err := svc.GetMessageCallback(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		if req.Principal.Scope == openapi.ScopeReadonly {
			cb.CallbackURL = safeSource(cb.CallbackURL)
		}
		return &GetMessageCallbackResponse{MessageCallback: cb}, nil
	})

	registerTyped(srv, svc, "ListVodCallbacks", "Lists event deliveries for this account without their payloads.", func(ctx context.Context, req *openapi.Request, in *ListVodCallbacksRequest) (*ListVodCallbacksResponse, error) {
		page, size, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		return svc.store.listCallbacks(ctx, req.TenantID(), req.String("Status"), page, size)
	})
	registerTyped(srv, svc, "RetryVodCallback", "Requeues one failed callback at the current endpoint with its original event ID.", func(ctx context.Context, req *openapi.Request, in *RetryVodCallbackRequest) (*RetryVodCallbackResponse, error) {
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		st, err := svc.store.GetSettings(ctx, req.TenantID())
		if err != nil {
			return nil, err
		}
		if st.CallbackURL == "" {
			return nil, openapi.Conflict("InvalidCallback.Endpoint", "configure a callback endpoint before retrying")
		}
		id := in.CallbackID.Int64()
		if err = svc.store.retryCallback(ctx, req.TenantID(), id); err != nil {
			return nil, err
		}
		return &RetryVodCallbackResponse{CallbackID: strconv.FormatInt(id, 10)}, nil
	})

	// ------------------------------------------------------------ CDN
	registerTyped(srv, svc, "AddVodDomain", "Adds a CDN acceleration domain.", func(ctx context.Context, req *openapi.Request, in *AddVodDomainRequest) (*AddVodDomainResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		d, err := svc.AddDomain(ctx, tenantID, in.DomainName, in.SourceType, in.OriginAddress, in.Description)
		if err != nil {
			return nil, err
		}
		return &AddVodDomainResponse{Domain: domainDTO(d)}, nil
	})

	registerTyped(srv, svc, "UpdateVodDomain", "Updates a CDN domain.", func(ctx context.Context, req *openapi.Request, in *UpdateVodDomainRequest) (*UpdateVodDomainResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		d, err := svc.UpdateDomain(ctx, tenantID, in.DomainName, in.SourceType, in.OriginAddress, in.Description, in.DomainStatus)
		if err != nil {
			return nil, err
		}
		return &UpdateVodDomainResponse{Domain: domainDTO(d)}, nil
	})

	registerTyped(srv, svc, "DeleteVodDomain", "Removes a CDN domain.", func(ctx context.Context, req *openapi.Request, in *DeleteVodDomainRequest) (*DeleteVodDomainResponse, error) {
		tenantID := req.TenantID()
		name := req.String("DomainName")
		if name == "" {
			return nil, openapi.MissingParameter("DomainName")
		}
		if err := svc.DeleteDomain(ctx, tenantID, name); err != nil {
			return nil, err
		}
		return &DeleteVodDomainResponse{DomainName: name}, nil
	})

	registerTyped(srv, svc, "GetVodDomain", "Queries a CDN domain.", func(ctx context.Context, req *openapi.Request, in *GetVodDomainRequest) (*GetVodDomainResponse, error) {
		tenantID := req.TenantID()
		name := req.String("DomainName")
		if name == "" {
			return nil, openapi.MissingParameter("DomainName")
		}
		d, err := svc.store.GetDomain(ctx, tenantID, name)
		if err != nil {
			return nil, err
		}
		return &GetVodDomainResponse{Domain: domainDTO(d)}, nil
	})

	registerTyped(srv, svc, "ListVodDomain", "Lists CDN domains.", func(ctx context.Context, req *openapi.Request, in *ListVodDomainRequest) (*ListVodDomainResponse, error) {
		tenantID := req.TenantID()
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		status := req.String("DomainStatus")
		if status == "enabled" {
			status = "Enabled"
		} else if status == "disabled" {
			status = "Disabled"
		}
		domains, total, err := svc.store.ListDomains(ctx, tenantID, req.String("DomainName"), status, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]DomainDTO, 0, len(domains))
		for i := range domains {
			out = append(out, domainDTO(&domains[i]))
		}
		return &ListVodDomainResponse{DomainList: out, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})

	registerTyped(srv, svc, "BatchSetVodDomainConfigs", "Sets configuration functions on one or more domains.", func(ctx context.Context, req *openapi.Request, in *BatchSetVodDomainConfigsRequest) (*BatchSetVodDomainConfigsResponse, error) {
		tenantID := req.TenantID()
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		if err := svc.SetDomainConfigs(ctx, tenantID, in.DomainNames, in.Functions); err != nil {
			return nil, err
		}
		return &BatchSetVodDomainConfigsResponse{DomainNames: in.DomainNames}, nil
	})

	registerTyped(srv, svc, "DescribeVodDomainConfigs", "Queries the configuration of a domain.", func(ctx context.Context, req *openapi.Request, in *DescribeVodDomainConfigsRequest) (*DescribeVodDomainConfigsResponse, error) {
		tenantID := req.TenantID()
		name := req.String("DomainName")
		if name == "" {
			return nil, openapi.MissingParameter("DomainName")
		}
		functions, err := req.Strings("FunctionNames")
		if err != nil {
			return nil, err
		}
		configs, err := svc.DescribeDomainConfigs(ctx, tenantID, name, functions)
		if err != nil {
			return nil, err
		}
		if req.Principal.Scope == openapi.ScopeReadonly {
			for _, config := range configs {
				for i := range config.FunctionArgs {
					switch config.FunctionName {
					case FnURLAuth, FnOrigin, FnSetResponseHeader:
						config.FunctionArgs[i].ArgValue = "******"
					}
				}
			}
		}
		return &DescribeVodDomainConfigsResponse{DomainConfigList: configs}, nil
	})

	registerTyped(srv, svc, "RefreshVodObjectCaches", "Refreshes cached objects (File) or purges a directory (Directory).", func(ctx context.Context, req *openapi.Request, in *RefreshVodObjectCachesRequest) (*RefreshVodObjectCachesResponse, error) {
		tenantID := req.TenantID()
		t, err := svc.RefreshObjects(ctx, tenantID, req.String("ObjectPath"), req.String("ObjectType"))
		if err != nil {
			return nil, err
		}
		return &RefreshVodObjectCachesResponse{RefreshTaskID: t.TaskID, ObjectPath: t.ObjectPath}, nil
	})

	registerTyped(srv, svc, "PreloadVodObjectCaches", "Preloads objects into edge caches.", func(ctx context.Context, req *openapi.Request, in *PreloadVodObjectCachesRequest) (*PreloadVodObjectCachesResponse, error) {
		tenantID := req.TenantID()
		t, err := svc.PreloadObjects(ctx, tenantID, req.String("ObjectPath"))
		if err != nil {
			return nil, err
		}
		return &PreloadVodObjectCachesResponse{PreloadTaskID: t.TaskID, ObjectPath: t.ObjectPath}, nil
	})

	registerTyped(srv, svc, "DescribeVodRefreshTasks", "Lists cache refresh tasks.", func(ctx context.Context, req *openapi.Request, in *PageRequest) (*DescribeVodRefreshTasksResponse, error) {
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		tasks, total, err := svc.ListRefreshTasks(ctx, req.TenantID(), []string{"Refresh", "Dir"}, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		return &DescribeVodRefreshTasksResponse{RefreshTaskList: tasks, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})
	registerTyped(srv, svc, "DescribeVodPreloadTasks", "Lists cache preload tasks.", func(ctx context.Context, req *openapi.Request, in *PageRequest) (*DescribeVodPreloadTasksResponse, error) {
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		tasks, total, err := svc.ListRefreshTasks(ctx, req.TenantID(), []string{"Preload"}, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		return &DescribeVodPreloadTasksResponse{PreloadTaskList: tasks, PageResult: PageResult{Total: total, PageNo: pageNo, PageSize: pageSize}}, nil
	})
	registerTyped(srv, svc, "DescribeVodDomainUsageData", "Queries hourly traffic of a domain.", func(ctx context.Context, req *openapi.Request, in *DescribeVodDomainUsageDataRequest) (*DescribeVodDomainUsageDataResponse, error) {
		tenantID := req.TenantID()
		name := req.String("DomainName")
		if name == "" {
			return nil, openapi.MissingParameter("DomainName")
		}
		start, err := req.Time("StartTime")
		if err != nil {
			return nil, err
		}
		end, err := req.Time("EndTime")
		if err != nil {
			return nil, err
		}
		usage, err := svc.DomainUsage(ctx, tenantID, name, start, end)
		if err != nil {
			return nil, err
		}
		return &DescribeVodDomainUsageDataResponse{DomainUsageDataList: usage}, nil
	})

	// ------------------------------------------------------------ keys & usage
	registerTyped(srv, svc, "DescribeVodPlayerAccessKey", "Returns the play key used for URL authentication.", func(ctx context.Context, req *openapi.Request, in *DescribeVodPlayerAccessKeyRequest) (*DescribeVodPlayerAccessKeyResponse, error) {
		tenantID := req.TenantID()
		key, err := svc.DescribePlayerAccessKey(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		return &DescribeVodPlayerAccessKeyResponse{AccessKey: key}, nil
	})

	registerTyped(srv, svc, "SetVodPlayerAccessKey", "Rotates the play key used for URL authentication.", func(ctx context.Context, req *openapi.Request, in *SetVodPlayerAccessKeyRequest) (*SetVodPlayerAccessKeyResponse, error) {
		tenantID := req.TenantID()
		key := req.String("AccessKey")
		if key == "" {
			return nil, openapi.MissingParameter("AccessKey")
		}
		if err := svc.SetPlayerAccessKey(ctx, tenantID, key); err != nil {
			return nil, err
		}
		return &SetVodPlayerAccessKeyResponse{}, nil
	})

	registerTyped(srv, svc, "DescribeVodUsageData", "Queries the daily usage of the user (storage, transcode, CDN).", func(ctx context.Context, req *openapi.Request, in *DescribeVodUsageDataRequest) (*DescribeVodUsageDataResponse, error) {
		tenantID := req.TenantID()
		start, err := req.Time("StartTime")
		if err != nil {
			return nil, err
		}
		end, err := req.Time("EndTime")
		if err != nil {
			return nil, err
		}
		usage, err := svc.Usage(ctx, tenantID, start, end)
		if err != nil {
			return nil, err
		}
		return &DescribeVodUsageDataResponse{UsageDataList: usage}, nil
	})
}

// ---------------------------------------------------------------- helpers

func pageParams(req *openapi.Request) (int, int, error) {
	pageNo, err := req.Int64Default("PageNo", 1)
	if err != nil {
		return 0, 0, err
	}
	pageSize, err := req.Int64Default("PageSize", 20)
	if err != nil {
		return 0, 0, err
	}
	if pageNo < 1 || pageSize < 1 || pageSize > 100 {
		return 0, 0, openapi.InvalidParameter("PageNo must be >= 1 and PageSize between 1 and 100")
	}
	return int(pageNo), int(pageSize), nil
}

func idList(req *openapi.Request, name string) ([]string, error) {
	if strings.HasPrefix(strings.TrimSpace(req.String(name)), "[") {
		return req.Strings(name)
	}
	var out []string
	for _, v := range req.Params[name] {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	// Name.1 / Name.2 style, in index order.
	type indexed struct {
		idx int
		val string
	}
	var items []indexed
	for k, vals := range req.Params {
		if !strings.HasPrefix(k, name+".") || len(vals) == 0 {
			continue
		}
		idx, err := strconv.Atoi(k[len(name)+1:])
		if err != nil || vals[0] == "" {
			continue
		}
		items = append(items, indexed{idx, vals[0]})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].idx < items[j].idx })
	for _, it := range items {
		out = append(out, it.val)
	}
	return out, nil
}

// ---------------------------------------------------------------- DTOs

// TranscodeStreamInfo describes one rendition in GetMediaInfo.
type TranscodeStreamInfo struct {
	StreamType   string    `json:"StreamType"`
	Definition   string    `json:"Definition"`
	Format       string    `json:"Format"`
	Codec        string    `json:"Codec"`
	Width        int       `json:"Width"`
	Height       int       `json:"Height"`
	Bitrate      int64     `json:"Bitrate"`
	Fps          string    `json:"Fps"`
	Duration     string    `json:"Duration"`
	Size         int64     `json:"Size"`
	Encrypt      int       `json:"Encrypt"`
	PlayURL      string    `json:"PlayURL"`
	FileURL      string    `json:"FileURL"`
	CreationTime time.Time `json:"CreationTime"`
}

// MediaDTO is the media asset representation (SearchMedia / GetMediaInfo).
type MediaDTO struct {
	MediaID          string         `json:"MediaId"`
	MediaType        string         `json:"MediaType"`
	Title            string         `json:"Title"`
	Description      string         `json:"Description"`
	CategoryID       int64          `json:"CategoryId"`
	CategoryName     string         `json:"CategoryName,omitempty"`
	Tags             string         `json:"Tags"`
	Status           string         `json:"Status"`
	CoverURL         string         `json:"CoverURL"`
	Duration         string         `json:"Duration"`
	CreationTime     time.Time      `json:"CreationTime"`
	ModificationTime time.Time      `json:"ModificationTime"`
	SourceInfo       *SourceInfo    `json:"SourceInfo,omitempty"`
	TranscodeInfo    *TranscodeInfo `json:"TranscodeInfo,omitempty"`
}

// TranscodeInfo lists the renditions of a media asset.
type TranscodeInfo struct {
	TranscodeStreamInfos []TranscodeStreamInfo `json:"TranscodeStreamInfos"`
}

func (s *Service) mediaDTO(ctx context.Context, v *Video, withStreams bool) MediaDTO {
	vd := s.videoDTO(ctx, v, withStreams)
	m := MediaDTO{
		MediaID: v.VideoID, MediaType: "video", Title: vd.Title, Description: vd.Description, CategoryID: vd.CategoryID,
		CategoryName: vd.CategoryName, Tags: vd.Tags, Status: vd.Status, CoverURL: vd.CoverURL, Duration: vd.Duration,
		CreationTime: vd.CreationTime, ModificationTime: vd.ModificationTime, SourceInfo: vd.SourceInfo,
	}
	if withStreams {
		streams, err := s.store.ListStreams(ctx, v.TenantID, v.VideoID, true)
		if err == nil {
			infos := make([]TranscodeStreamInfo, 0, len(streams))
			for _, st := range streams {
				url := s.assetURL(ctx, v.TenantID, st.ObjectKey)
				infos = append(infos, TranscodeStreamInfo{
					StreamType: "video", Definition: st.Definition, Format: st.Format, Codec: st.Codec,
					Width: st.Width, Height: st.Height, Bitrate: st.Bitrate, Fps: fmtFloat(st.FPS),
					Duration: fmtFloat(st.Duration), Size: st.Size, Encrypt: boolInt(st.Encrypt),
					PlayURL: url, FileURL: url, CreationTime: st.CreatedAt,
				})
			}
			m.TranscodeInfo = &TranscodeInfo{TranscodeStreamInfos: infos}
		}
	}
	return m
}

func (s *Service) imageDTO(ctx context.Context, im *Image) ImageDTO {
	return ImageDTO{
		ImageID: im.ImageID, Title: im.Title, Description: im.Description, CategoryID: im.CategoryID,
		Tags: strings.Join(im.Tags, ","), URL: s.assetURL(ctx, im.TenantID, im.ObjectKey), Size: im.Size,
		Width: im.Width, Height: im.Height, Format: im.Format, CreationTime: im.CreatedAt,
		ModificationTime: im.UpdatedAt,
	}
}

func (s *Service) attachedDTO(ctx context.Context, f *AttachedFile) AttachedFileDTO {
	return AttachedFileDTO{
		FileID: f.FileID, VideoID: f.VideoID, Title: f.Title, FileName: f.FileName, FileExt: f.FileExt,
		URL: s.assetURL(ctx, f.TenantID, f.ObjectKey), Size: f.Size, Status: f.Status, CreationTime: f.CreatedAt,
		ModificationTime: f.UpdatedAt,
	}
}

func groupDTO(g *TemplateGroup) TemplateGroupDTO {
	return TemplateGroupDTO{
		TranscodeTemplateGroupID: strconv.FormatInt(g.ID, 10), Name: g.Name, IsDefault: g.IsDefault,
		CreationTime: g.CreatedAt, ModificationTime: g.UpdatedAt, TranscodeTemplateList: g.Templates,
	}
}

func watermarkDTO(w *Watermark) WatermarkDTO {
	return WatermarkDTO{
		WatermarkID: strconv.FormatInt(w.ID, 10), Name: w.Name, WatermarkConfig: w.Config,
		CreationTime: w.CreatedAt, ModificationTime: w.UpdatedAt,
	}
}

func taskDTO(t *TranscodeTask) TranscodeTaskDTO {
	out := TranscodeTaskDTO{
		TaskID: t.TaskID, VideoID: t.VideoID, TemplateGroupID: strconv.FormatInt(t.TemplateGroupID, 10),
		Status: strings.ToLower(t.Status), CreationTime: t.CreatedAt, ErrorCode: t.ErrorCode,
		ErrorMessage: t.ErrorMessage, UserData: t.UserData,
	}
	if t.FinishedAt != nil {
		out.CompleteTime = t.FinishedAt
	}
	return out
}

func (s *Service) snapshotJobDTO(ctx context.Context, j *SnapshotJob) SnapshotJobDTO {
	out := SnapshotJobDTO{
		JobID: j.JobID, VideoID: j.VideoID, SnapshotType: j.SnapshotType, Status: strings.ToLower(j.Status),
		CreationTime: j.CreatedAt, ErrorMessage: j.ErrorMessage,
	}
	if j.Result != "" {
		var result SnapshotResult
		if json.Unmarshal([]byte(j.Result), &result) == nil {
			for i := range result.Snapshots {
				item := &result.Snapshots[i]
				item.URL = s.assetURL(ctx, j.TenantID, item.Object)
			}
			if result.Sprite != nil {
				result.Sprite.URL = s.assetURL(ctx, j.TenantID, result.Sprite.Object)
			}
			out.Result = &result
		}
	}
	return out
}
