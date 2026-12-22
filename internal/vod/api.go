package vod

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// APIVersion is the VOD API version (same as Alibaba Cloud VOD).
const APIVersion = "2017-03-21"

// RegisterActions registers every VOD OpenAPI action.
func RegisterActions(srv *openapi.Server, svc *Service) {
	reg := func(name, doc string, h openapi.Handler) {
		srv.RegisterVersioned(name, APIVersion, openapi.AuthUser, doc, h)
	}

	// ------------------------------------------------------------ upload
	reg("CreateUploadVideo", "Registers a video and returns an upload credential.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Title           string            `json:"Title"`
			FileName        string            `json:"FileName" validate:"required"`
			FileSize        openapi.FlexInt64 `json:"FileSize"`
			Description     string            `json:"Description"`
			Tags            string            `json:"Tags"`
			CoverURL        string            `json:"CoverURL"`
			CategoryID      openapi.FlexInt64 `json:"CategoryId"`
			TemplateGroupID openapi.FlexInt64 `json:"TemplateGroupId"`
			WorkflowID      openapi.FlexInt64 `json:"WorkflowId"`
			UserData        string            `json:"UserData"`
			StorageLocation string            `json:"StorageLocation"`
		}
		if err := req.Bind(&in); err != nil {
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
		return map[string]any{"VideoId": ticket.ID, "UploadAddress": ticket.UploadAddress, "UploadAuth": ticket.UploadAuth}, nil
	})

	reg("RefreshUploadVideo", "Issues a new upload credential for a pending video.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id := req.String("VideoId")
		if id == "" {
			return nil, openapi.MissingParameter("VideoId")
		}
		ticket, err := svc.RefreshUpload(ctx, tenantID, KindVideo, id)
		if err != nil {
			return nil, err
		}
		return map[string]any{"VideoId": ticket.ID, "UploadAddress": ticket.UploadAddress, "UploadAuth": ticket.UploadAuth}, nil
	})

	reg("CreateUploadImage", "Registers an image and returns an upload credential.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Title       string            `json:"Title"`
			ImageExt    string            `json:"ImageExt"`
			FileName    string            `json:"FileName"`
			Description string            `json:"Description"`
			Tags        string            `json:"Tags"`
			CategoryID  openapi.FlexInt64 `json:"CategoryId"`
		}
		if err := req.Bind(&in); err != nil {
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
		return map[string]any{"ImageId": ticket.ID, "UploadAddress": ticket.UploadAddress, "UploadAuth": ticket.UploadAuth}, nil
	})

	reg("CreateUploadAttachedFile", "Registers an attached file and returns an upload credential.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Title    string `json:"Title"`
			FileName string `json:"FileName"`
			FileExt  string `json:"FileExt"`
			VideoID  string `json:"VideoId"`
		}
		if err := req.Bind(&in); err != nil {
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
		return map[string]any{"FileId": ticket.ID, "UploadAddress": ticket.UploadAddress, "UploadAuth": ticket.UploadAuth}, nil
	})

	reg("UploadMediaByURL", "Pulls videos from URLs into the media library.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			UploadURLs []struct {
				SourceURL       string            `json:"SourceURL" validate:"required"`
				Title           string            `json:"Title"`
				FileName        string            `json:"FileName"`
				CategoryID      openapi.FlexInt64 `json:"CategoryId"`
				Tags            string            `json:"Tags"`
				Description     string            `json:"Description"`
				CoverURL        string            `json:"CoverURL"`
				TemplateGroupID openapi.FlexInt64 `json:"TemplateGroupId"`
			} `json:"UploadURLs" validate:"required"`
			TemplateGroupID openapi.FlexInt64 `json:"TemplateGroupId"`
			UserData        string            `json:"UserData"`
		}
		if err := req.Bind(&in); err != nil {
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
		return map[string]any{"UploadJobIds": ids}, nil
	})

	reg("GetURLUploadInfo", "Queries URL pull upload jobs.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		out := make([]map[string]any, 0, len(jobs))
		for _, j := range jobs {
			out = append(out, map[string]any{
				"UploadJobId": j.JobID, "SourceURL": j.SourceURL, "Title": j.Title, "Status": strings.ToLower(j.Status),
				"VideoId": j.VideoID, "ErrorCode": j.Code, "ErrorMessage": j.Message, "CreationTime": j.CreatedAt,
				"FinishTime": j.UpdatedAt,
			})
		}
		return map[string]any{"URLUploadInfoList": out}, nil
	})

	// ------------------------------------------------------------ media
	reg("GetVideoInfo", "Queries a video.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		v, err := svc.GetVideo(ctx, tenantID, req.String("VideoId"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"Video": svc.videoDTO(ctx, v, true)}, nil
	})

	reg("GetVideoInfos", "Queries several videos.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"VideoList": out}, nil
	})

	reg("UpdateVideoInfo", "Updates the metadata of a video.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			VideoID     string             `json:"VideoId" validate:"required"`
			Title       string             `json:"Title"`
			Description string             `json:"Description"`
			CategoryID  *openapi.FlexInt64 `json:"CategoryId"`
			Tags        *string            `json:"Tags"`
			CoverURL    *string            `json:"CoverURL"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		upd := UpdateVideoInput{Title: in.Title, Description: in.Description, Tags: in.Tags, CoverURL: in.CoverURL}
		if in.CategoryID != nil {
			id := in.CategoryID.Int64()
			upd.CategoryID = &id
		}
		v, err := svc.UpdateVideo(ctx, tenantID, in.VideoID, upd)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Video": svc.videoDTO(ctx, v, false)}, nil
	})

	reg("DeleteVideo", "Deletes a video and its objects.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id := req.String("VideoId")
		if id == "" {
			return nil, openapi.MissingParameter("VideoId")
		}
		if err := svc.DeleteVideo(ctx, tenantID, id); err != nil {
			return nil, err
		}
		return map[string]any{"VideoId": id}, nil
	})

	reg("DeleteVideos", "Deletes several videos.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"VideoIds": ids}, nil
	})

	listVideos := func(ctx context.Context, req *openapi.Request, keyword string) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
			Status: req.String("Status"), CategoryID: categoryID, Keyword: keyword, StartTime: start, EndTime: end,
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
		return map[string]any{"VideoList": out, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	}
	reg("ListVideos", "Lists videos.", func(ctx context.Context, req *openapi.Request) (any, error) {
		return listVideos(ctx, req, "")
	})
	reg("SearchMedia", "Searches media by keyword (Title, or the Match parameter) with optional status and category filters.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"MediaList": out, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	reg("GetMediaInfo", "Queries a media asset with its source and transcode information.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id := req.String("MediaId")
		if id == "" {
			return nil, openapi.MissingParameter("MediaId")
		}
		v, err := svc.GetVideo(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		return map[string]any{"MediaInfo": svc.mediaDTO(ctx, v, true)}, nil
	})

	// ------------------------------------------------------------ categories
	reg("AddCategory", "Creates a category.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			ParentID     openapi.FlexInt64 `json:"ParentId"`
			CategoryName string            `json:"CategoryName" validate:"required"`
			SortValue    int               `json:"SortValue"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		c, err := svc.AddCategory(ctx, tenantID, in.ParentID.Int64(), in.CategoryName, in.SortValue)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Category": c}, nil
	})

	reg("UpdateCategory", "Updates a category.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			CategoryID   openapi.FlexInt64 `json:"CategoryId" validate:"required"`
			CategoryName string            `json:"CategoryName"`
			SortValue    *int              `json:"SortValue"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		c, err := svc.UpdateCategory(ctx, tenantID, in.CategoryID.Int64(), in.CategoryName, in.SortValue)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Category": c}, nil
	})

	reg("DeleteCategory", "Deletes an empty category.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"CategoryId": id}, nil
	})

	reg("GetCategories", "Lists root categories with their sub-categories, or the sub-categories of one category.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id, err := req.Int64("CategoryId")
		if err != nil {
			return nil, err
		}
		cats, err := svc.GetCategories(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		return map[string]any{"CategoryList": cats, "Total": len(cats)}, nil
	})

	// ------------------------------------------------------------ transcode templates
	reg("CreateTranscodeTemplateGroup", "Creates a transcode template group (mirrored to MPS).", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Name                  string          `json:"Name" validate:"required"`
			TranscodeTemplateList []GroupTemplate `json:"TranscodeTemplateList" validate:"required"`
			IsDefault             bool            `json:"IsDefault"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		g, err := svc.CreateTemplateGroup(ctx, tenantID, in.Name, in.TranscodeTemplateList, in.IsDefault)
		if err != nil {
			return nil, err
		}
		return map[string]any{"TranscodeTemplateGroupId": strconv.FormatInt(g.ID, 10), "TranscodeTemplateGroup": groupDTO(g)}, nil
	})

	reg("UpdateTranscodeTemplateGroup", "Updates a transcode template group.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			GroupID               openapi.FlexInt64 `json:"TranscodeTemplateGroupId" validate:"required"`
			Name                  string            `json:"Name"`
			TranscodeTemplateList []GroupTemplate   `json:"TranscodeTemplateList"`
			IsDefault             *bool             `json:"IsDefault"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		g, err := svc.UpdateTemplateGroup(ctx, tenantID, in.GroupID.Int64(), in.Name, in.TranscodeTemplateList, in.IsDefault)
		if err != nil {
			return nil, err
		}
		return map[string]any{"TranscodeTemplateGroup": groupDTO(g)}, nil
	})

	reg("DeleteTranscodeTemplateGroup", "Deletes a transcode template group.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"TranscodeTemplateGroupId": strconv.FormatInt(id, 10)}, nil
	})

	reg("ListTranscodeTemplateGroups", "Lists transcode template groups.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		groups, total, err := svc.store.ListTemplateGroups(ctx, tenantID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(groups))
		for i := range groups {
			out = append(out, groupDTO(&groups[i]))
		}
		return map[string]any{"TranscodeTemplateGroupList": out, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	reg("GetTranscodeTemplateGroup", "Queries a transcode template group.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"TranscodeTemplateGroup": groupDTO(g)}, nil
	})

	// ------------------------------------------------------------ watermarks
	reg("AddWatermark", "Creates a watermark template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Name            string           `json:"Name" validate:"required"`
			WatermarkConfig ffmpeg.Watermark `json:"WatermarkConfig" validate:"required"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		w, err := svc.AddWatermark(ctx, tenantID, in.Name, in.WatermarkConfig)
		if err != nil {
			return nil, err
		}
		return map[string]any{"WatermarkId": strconv.FormatInt(w.ID, 10), "Watermark": watermarkDTO(w)}, nil
	})

	reg("UpdateWatermark", "Updates a watermark template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			WatermarkID     openapi.FlexInt64 `json:"WatermarkId" validate:"required"`
			Name            string            `json:"Name"`
			WatermarkConfig *ffmpeg.Watermark `json:"WatermarkConfig"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		w, err := svc.UpdateWatermark(ctx, tenantID, in.WatermarkID.Int64(), in.Name, in.WatermarkConfig)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Watermark": watermarkDTO(w)}, nil
	})

	reg("DeleteWatermark", "Deletes a watermark template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"WatermarkId": strconv.FormatInt(id, 10)}, nil
	})

	reg("ListWatermark", "Lists watermark templates.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		items, total, err := svc.store.ListWatermarks(ctx, tenantID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(items))
		for i := range items {
			out = append(out, watermarkDTO(&items[i]))
		}
		return map[string]any{"WatermarkList": out, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	reg("GetWatermark", "Queries a watermark template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"Watermark": watermarkDTO(w)}, nil
	})

	// ------------------------------------------------------------ transcode jobs
	reg("SubmitTranscodeJobs", "Submits a transcode job for a video.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			VideoID         string            `json:"VideoId" validate:"required"`
			TemplateGroupID openapi.FlexInt64 `json:"TemplateGroupId" validate:"required"`
			EncryptConfig   *EncryptConfig    `json:"EncryptConfig"`
			WatermarkData   []struct {
				WatermarkID openapi.FlexInt64 `json:"WatermarkId"`
			} `json:"WatermarkData"`
			UserData string `json:"UserData"`
			Priority int    `json:"Priority"`
		}
		if err := req.Bind(&in); err != nil {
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
		return map[string]any{"TranscodeTaskList": []map[string]any{{"TaskId": task.TaskID, "VideoId": task.VideoID}}}, nil
	})

	reg("GetTranscodeTask", "Queries a transcode task.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id := req.String("TaskId")
		if id == "" {
			return nil, openapi.MissingParameter("TaskId")
		}
		t, err := svc.store.GetTranscodeTask(ctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		return map[string]any{"TranscodeTask": taskDTO(t)}, nil
	})

	reg("ListTranscodeTask", "Lists the transcode tasks of a video.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		videoID := req.String("VideoId")
		if videoID == "" {
			return nil, openapi.MissingParameter("VideoId")
		}
		if _, err := svc.GetVideo(ctx, tenantID, videoID); err != nil {
			return nil, err
		}
		tasks, total, err := svc.store.ListTranscodeTasks(ctx, tenantID, videoID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(tasks))
		for i := range tasks {
			out = append(out, taskDTO(&tasks[i]))
		}
		return map[string]any{"TranscodeTaskList": out, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	// ------------------------------------------------------------ snapshots
	reg("SubmitSnapshotJob", "Submits a snapshot or sprite job.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			VideoID              string         `json:"VideoId" validate:"required"`
			SnapshotType         string         `json:"SnapshotType"`
			Count                int            `json:"Count"`
			Interval             float64        `json:"Interval"`
			CoverSnapshot        bool           `json:"CoverSnapshot"`
			NormalSnapshotConfig map[string]any `json:"NormalSnapshotConfig"`
			SpriteSnapshotConfig map[string]any `json:"SpriteSnapshotConfig"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		job, err := svc.SubmitSnapshot(ctx, tenantID, SubmitSnapshotInput{
			VideoID: in.VideoID, SnapshotType: in.SnapshotType, Count: in.Count, Interval: in.Interval,
			CoverSnapshot: in.CoverSnapshot, NormalSnapshotConfig: in.NormalSnapshotConfig, SpriteSnapshotConfig: in.SpriteSnapshotConfig,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"JobId": job.JobID, "VideoId": job.VideoID}, nil
	})

	reg("ListSnapshotJob", "Lists the snapshot jobs of a video.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		videoID := req.String("VideoId")
		if videoID == "" {
			return nil, openapi.MissingParameter("VideoId")
		}
		jobs, total, err := svc.store.ListSnapshotJobs(ctx, tenantID, videoID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(jobs))
		for i := range jobs {
			out = append(out, snapshotJobDTO(&jobs[i]))
		}
		return map[string]any{"SnapshotJobList": out, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	// ------------------------------------------------------------ images
	reg("GetImageInfo", "Queries an image.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		im, err := svc.store.GetImage(ctx, tenantID, req.String("ImageId"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"ImageInfo": svc.imageDTO(ctx, im)}, nil
	})

	reg("UpdateImageInfo", "Updates the metadata of an image.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			ImageID     string             `json:"ImageId" validate:"required"`
			Title       string             `json:"Title"`
			Description string             `json:"Description"`
			CategoryID  *openapi.FlexInt64 `json:"CategoryId"`
			Tags        *string            `json:"Tags"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		im, err := svc.store.GetImage(ctx, tenantID, in.ImageID)
		if err != nil {
			return nil, err
		}
		if in.Title != "" {
			im.Title = in.Title
		}
		if in.Description != "" {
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
		return map[string]any{"ImageInfo": svc.imageDTO(ctx, im)}, nil
	})

	reg("DeleteImage", "Deletes an image.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"ImageId": id}, nil
	})

	reg("ListImages", "Lists images.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		out := make([]map[string]any, 0, len(images))
		for i := range images {
			out = append(out, svc.imageDTO(ctx, &images[i]))
		}
		return map[string]any{"ImageList": out, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	// ------------------------------------------------------------ attached files
	reg("GetAttachedFileInfo", "Queries an attached file.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		f, err := svc.store.GetAttachedFile(ctx, tenantID, req.String("FileId"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"AttachedFileInfo": svc.attachedDTO(ctx, f)}, nil
	})

	reg("ListAttachedFiles", "Lists attached files.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		files, total, err := svc.store.ListAttachedFiles(ctx, tenantID, req.String("VideoId"), pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(files))
		for i := range files {
			out = append(out, svc.attachedDTO(ctx, &files[i]))
		}
		return map[string]any{"AttachedFileList": out, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	reg("UpdateAttachedFileInfo", "Updates the metadata of an attached file.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			FileID  string `json:"FileId" validate:"required"`
			Title   string `json:"Title"`
			VideoID string `json:"VideoId"`
		}
		if err := req.Bind(&in); err != nil {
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
		return map[string]any{"AttachedFileInfo": svc.attachedDTO(ctx, f)}, nil
	})

	reg("DeleteAttachedFiles", "Deletes attached files.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"FileIds": ids}, nil
	})

	// ------------------------------------------------------------ play
	reg("GetPlayInfo", "Returns the playable renditions of a video.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		videoID := req.String("VideoId")
		if videoID == "" {
			return nil, openapi.MissingParameter("VideoId")
		}
		formats, err := req.Strings("Formats")
		if err != nil {
			return nil, err
		}
		authTimeout, err := req.Int64("AuthTimeout")
		if err != nil {
			return nil, err
		}
		return svc.GetPlayInfo(ctx, tenantID, videoID, formats, req.String("Definition"), req.String("PlayDomain"), authTimeout)
	})

	reg("GetVideoPlayAuth", "Returns a PlayAuth token for player SDKs.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"PlayAuth": auth, "VideoId": videoID}, nil
	})

	// ------------------------------------------------------------ callbacks
	reg("SetMessageCallback", "Configures the callback endpoint of the user.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			CallbackURL string   `json:"CallbackURL"`
			AuthKey     string   `json:"AuthKey"`
			EventTypes  []string `json:"EventTypes"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		if err := svc.SetMessageCallback(ctx, tenantID, in.CallbackURL, in.AuthKey, in.EventTypes); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	})

	reg("GetMessageCallback", "Queries the callback configuration of the user.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		cb, err := svc.GetMessageCallback(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"MessageCallback": cb}, nil
	})

	// ------------------------------------------------------------ CDN
	reg("AddVodDomain", "Adds a CDN acceleration domain.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			DomainName    string `json:"DomainName" validate:"required"`
			SourceType    string `json:"SourceType"`
			OriginAddress string `json:"OriginAddress"`
			Description   string `json:"Description"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		d, err := svc.AddDomain(ctx, tenantID, in.DomainName, in.SourceType, in.OriginAddress, in.Description)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Domain": domainDTO(d)}, nil
	})

	reg("UpdateVodDomain", "Updates a CDN domain.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			DomainName    string `json:"DomainName" validate:"required"`
			SourceType    string `json:"SourceType"`
			OriginAddress string `json:"OriginAddress"`
			Description   string `json:"Description"`
			DomainStatus  string `json:"DomainStatus"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		d, err := svc.UpdateDomain(ctx, tenantID, in.DomainName, in.SourceType, in.OriginAddress, in.Description, in.DomainStatus)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Domain": domainDTO(d)}, nil
	})

	reg("DeleteVodDomain", "Removes a CDN domain.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		name := req.String("DomainName")
		if name == "" {
			return nil, openapi.MissingParameter("DomainName")
		}
		if err := svc.DeleteDomain(ctx, tenantID, name); err != nil {
			return nil, err
		}
		return map[string]any{"DomainName": name}, nil
	})

	reg("GetVodDomain", "Queries a CDN domain.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		name := req.String("DomainName")
		if name == "" {
			return nil, openapi.MissingParameter("DomainName")
		}
		d, err := svc.store.GetDomain(ctx, tenantID, name)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Domain": domainDTO(d)}, nil
	})

	reg("ListVodDomain", "Lists CDN domains.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"DomainList": out, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	reg("BatchSetVodDomainConfigs", "Sets configuration functions on one or more domains.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			DomainNames []string       `json:"DomainNames" validate:"required"`
			Functions   []FunctionSpec `json:"Functions" validate:"required"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		if err := svc.SetDomainConfigs(ctx, tenantID, in.DomainNames, in.Functions); err != nil {
			return nil, err
		}
		return map[string]any{"DomainNames": in.DomainNames}, nil
	})

	reg("DescribeVodDomainConfigs", "Queries the configuration of a domain.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"DomainConfigList": configs}, nil
	})

	reg("RefreshVodObjectCaches", "Refreshes cached objects (File) or purges a directory (Directory).", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		t, err := svc.RefreshObjects(ctx, tenantID, req.String("ObjectPath"), req.String("ObjectType"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"RefreshTaskId": t.TaskID, "ObjectPath": t.ObjectPath}, nil
	})

	reg("PreloadVodObjectCaches", "Preloads objects into edge caches.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		t, err := svc.PreloadObjects(ctx, tenantID, req.String("ObjectPath"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"PreloadTaskId": t.TaskID, "ObjectPath": t.ObjectPath}, nil
	})

	listTasks := func(taskTypes []string, key string) openapi.Handler {
		return func(ctx context.Context, req *openapi.Request) (any, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			pageNo, pageSize, err := pageParams(req)
			if err != nil {
				return nil, err
			}
			tasks, total, err := svc.ListRefreshTasks(ctx, tenantID, taskTypes, pageNo, pageSize)
			if err != nil {
				return nil, err
			}
			return map[string]any{key: tasks, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
		}
	}
	reg("DescribeVodRefreshTasks", "Lists cache refresh tasks.", listTasks([]string{"Refresh", "Dir"}, "RefreshTaskList"))
	reg("DescribeVodPreloadTasks", "Lists cache preload tasks.", listTasks([]string{"Preload"}, "PreloadTaskList"))

	reg("DescribeVodDomainUsageData", "Queries hourly traffic of a domain.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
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
		return map[string]any{"DomainUsageDataList": usage}, nil
	})

	// ------------------------------------------------------------ keys & usage
	reg("DescribeVodPlayerAccessKey", "Returns the play key used for URL authentication.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		key, err := svc.DescribePlayerAccessKey(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"AccessKey": key}, nil
	})

	reg("SetVodPlayerAccessKey", "Rotates the play key used for URL authentication.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		key := req.String("AccessKey")
		if key == "" {
			return nil, openapi.MissingParameter("AccessKey")
		}
		if err := svc.SetPlayerAccessKey(ctx, tenantID, key); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	})

	reg("DescribeVodUsageData", "Queries the daily usage of the user (storage, transcode, CDN).", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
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
		usage, err := svc.Usage(ctx, tenantID, start, end)
		if err != nil {
			return nil, err
		}
		return map[string]any{"UsageDataList": usage}, nil
	})
}

// ---------------------------------------------------------------- helpers

// scope resolves the tenant a request acts on. Service accounts and root
// must pass TenantId; regular tenants always act on their own tenant.
func scope(req *openapi.Request) (tenantID int64, trusted bool, err error) {
	trusted = req.Principal.Role == openapi.RoleService || req.Principal.Role == openapi.RoleRoot
	tenantID = req.TenantID()
	if tenantID == 0 || (trusted && req.String("TenantId") == "") {
		return 0, false, openapi.MissingParameter("TenantId")
	}
	// Make sure the tenant is provisioned (bucket, MPS pipeline, default
	// domain and template group). After the first success this is a single
	// cached lookup.
	ctx := context.Background()
	if req.HTTP != nil {
		ctx = req.HTTP.Context()
	}
	if _, err := serviceOf(req).Settings(ctx, tenantID); err != nil {
		return 0, false, err
	}
	return tenantID, trusted, nil
}

// serviceOf returns the service behind an API request. The server installs
// itself in the request context so that the shared helpers can reach it.
func serviceOf(req *openapi.Request) *Service {
	if svc, ok := req.HTTP.Context().Value(serviceKey{}).(*Service); ok {
		return svc
	}
	return nil
}

type serviceKey struct{}

// WithService attaches the service to a context (used by the HTTP handler).
func WithService(ctx context.Context, svc *Service) context.Context {
	return context.WithValue(ctx, serviceKey{}, svc)
}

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

func (s *Service) imageDTO(ctx context.Context, im *Image) map[string]any {
	return map[string]any{
		"ImageId": im.ImageID, "Title": im.Title, "Description": im.Description, "CategoryId": im.CategoryID,
		"Tags": strings.Join(im.Tags, ","), "URL": s.assetURL(ctx, im.TenantID, im.ObjectKey), "Size": im.Size,
		"Width": im.Width, "Height": im.Height, "Format": im.Format, "CreationTime": im.CreatedAt,
		"ModificationTime": im.UpdatedAt,
	}
}

func (s *Service) attachedDTO(ctx context.Context, f *AttachedFile) map[string]any {
	return map[string]any{
		"FileId": f.FileID, "VideoId": f.VideoID, "Title": f.Title, "FileName": f.FileName, "FileExt": f.FileExt,
		"URL": s.assetURL(ctx, f.TenantID, f.ObjectKey), "Size": f.Size, "Status": f.Status, "CreationTime": f.CreatedAt,
		"ModificationTime": f.UpdatedAt,
	}
}

func groupDTO(g *TemplateGroup) map[string]any {
	return map[string]any{
		"TranscodeTemplateGroupId": strconv.FormatInt(g.ID, 10), "Name": g.Name, "IsDefault": g.IsDefault,
		"CreationTime": g.CreatedAt, "ModificationTime": g.UpdatedAt, "TranscodeTemplateList": g.Templates,
	}
}

func watermarkDTO(w *Watermark) map[string]any {
	return map[string]any{
		"WatermarkId": strconv.FormatInt(w.ID, 10), "Name": w.Name, "WatermarkConfig": w.Config,
		"CreationTime": w.CreatedAt, "ModificationTime": w.UpdatedAt,
	}
}

func taskDTO(t *TranscodeTask) map[string]any {
	out := map[string]any{
		"TaskId": t.TaskID, "VideoId": t.VideoID, "TemplateGroupId": strconv.FormatInt(t.TemplateGroupID, 10),
		"Status": strings.ToLower(t.Status), "CreationTime": t.CreatedAt, "ErrorCode": t.ErrorCode,
		"ErrorMessage": t.ErrorMessage, "UserData": t.UserData,
	}
	if t.FinishedAt != nil {
		out["CompleteTime"] = *t.FinishedAt
	}
	return out
}

func snapshotJobDTO(j *SnapshotJob) map[string]any {
	out := map[string]any{
		"JobId": j.JobID, "VideoId": j.VideoID, "SnapshotType": j.SnapshotType, "Status": strings.ToLower(j.Status),
		"CreationTime": j.CreatedAt, "ErrorMessage": j.ErrorMessage,
	}
	if j.Result != "" {
		var result any
		if json.Unmarshal([]byte(j.Result), &result) == nil {
			out["Result"] = result
		}
	}
	return out
}
