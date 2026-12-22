package mps

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// APIVersion is the MPS API version (same as Alibaba Cloud MPS).
const APIVersion = "2014-06-18"

// RegisterActions registers every MPS OpenAPI action.
func RegisterActions(srv *openapi.Server, svc *Service) {
	reg := func(name string, level openapi.AuthLevel, doc string, h openapi.Handler) {
		srv.RegisterVersioned(name, APIVersion, level, doc, h)
	}

	// ------------------------------------------------------------ jobs
	reg("SubmitJobs", openapi.AuthUser, "Submits a transcode job with one or more outputs.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Input           Input             `json:"Input" validate:"required"`
			Outputs         []Output          `json:"Outputs" validate:"required"`
			OutputBucket    string            `json:"OutputBucket"`
			OutputLocation  string            `json:"OutputLocation"`
			PipelineID      openapi.FlexInt64 `json:"PipelineId"`
			UserData        string            `json:"UserData"`
			ClientRequestID string            `json:"ClientRequestId"`
			Priority        int               `json:"Priority"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		jobs, err := svc.SubmitJobs(ctx, tenantID, SubmitJobsInput{
			Input: in.Input, Outputs: in.Outputs, OutputBucket: in.OutputBucket, OutputLocation: in.OutputLocation,
			PipelineID: in.PipelineID.Int64(), UserData: in.UserData, ClientRequestID: in.ClientRequestID, Priority: in.Priority,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"JobList": jobs}, nil
	})

	reg("SubmitTranscodeJob", openapi.AuthUser, "Submits a transcode job with a single output.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Input           Input             `json:"Input" validate:"required"`
			Output          Output            `json:"Output" validate:"required"`
			OutputBucket    string            `json:"OutputBucket"`
			OutputLocation  string            `json:"OutputLocation"`
			PipelineID      openapi.FlexInt64 `json:"PipelineId"`
			UserData        string            `json:"UserData"`
			ClientRequestID string            `json:"ClientRequestId"`
			Priority        int               `json:"Priority"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		jobs, err := svc.SubmitJobs(ctx, tenantID, SubmitJobsInput{
			Input: in.Input, Outputs: []Output{in.Output}, OutputBucket: in.OutputBucket, OutputLocation: in.OutputLocation,
			PipelineID: in.PipelineID.Int64(), UserData: in.UserData, ClientRequestID: in.ClientRequestID, Priority: in.Priority,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"JobList": jobs}, nil
	})

	reg("SubmitSnapshotJob", openapi.AuthUser, "Submits a snapshot or sprite job.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Input           Input             `json:"Input" validate:"required"`
			SnapshotConfig  SnapshotConfig    `json:"SnapshotConfig" validate:"required"`
			OutputBucket    string            `json:"OutputBucket"`
			OutputLocation  string            `json:"OutputLocation"`
			PipelineID      openapi.FlexInt64 `json:"PipelineId"`
			UserData        string            `json:"UserData"`
			ClientRequestID string            `json:"ClientRequestId"`
			Priority        int               `json:"Priority"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		job, err := svc.SubmitSnapshotJob(ctx, tenantID, struct {
			Input           Input
			SnapshotConfig  SnapshotConfig
			OutputBucket    string
			OutputLocation  string
			PipelineID      int64
			UserData        string
			ClientRequestID string
			Priority        int
		}{in.Input, in.SnapshotConfig, in.OutputBucket, in.OutputLocation, in.PipelineID.Int64(), in.UserData, in.ClientRequestID, in.Priority})
		if err != nil {
			return nil, err
		}
		return map[string]any{"Job": job}, nil
	})

	reg("SubmitMediaInfoJob", openapi.AuthUser, "Submits a media information job (ffprobe).", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Input           Input             `json:"Input" validate:"required"`
			PipelineID      openapi.FlexInt64 `json:"PipelineId"`
			UserData        string            `json:"UserData"`
			ClientRequestID string            `json:"ClientRequestId"`
			Priority        int               `json:"Priority"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		job, err := svc.SubmitSimpleJob(ctx, tenantID, JobTypeMediaInfo, struct {
			Input           Input
			AnalysisConfig  *ffmpeg.AnalysisConfig
			PipelineID      int64
			UserData        string
			ClientRequestID string
			Priority        int
		}{Input: in.Input, PipelineID: in.PipelineID.Int64(), UserData: in.UserData, ClientRequestID: in.ClientRequestID, Priority: in.Priority})
		if err != nil {
			return nil, err
		}
		return map[string]any{"Job": job}, nil
	})

	reg("SubmitAnalysisJob", openapi.AuthUser, "Submits a content analysis job (scenes, black frames, silence, loudness).", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Input           Input                  `json:"Input" validate:"required"`
			AnalysisConfig  *ffmpeg.AnalysisConfig `json:"AnalysisConfig"`
			PipelineID      openapi.FlexInt64      `json:"PipelineId"`
			UserData        string                 `json:"UserData"`
			ClientRequestID string                 `json:"ClientRequestId"`
			Priority        int                    `json:"Priority"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		job, err := svc.SubmitSimpleJob(ctx, tenantID, JobTypeAnalysis, struct {
			Input           Input
			AnalysisConfig  *ffmpeg.AnalysisConfig
			PipelineID      int64
			UserData        string
			ClientRequestID string
			Priority        int
		}{Input: in.Input, AnalysisConfig: in.AnalysisConfig, PipelineID: in.PipelineID.Int64(), UserData: in.UserData, ClientRequestID: in.ClientRequestID, Priority: in.Priority})
		if err != nil {
			return nil, err
		}
		return map[string]any{"Job": job}, nil
	})

	reg("QueryJobList", openapi.AuthUser, "Queries jobs by id.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		ids, err := idList(req, "JobIds")
		if err != nil {
			return nil, err
		}
		jobs, err := svc.QueryJobs(ctx, tenantID, ids)
		if err != nil {
			return nil, err
		}
		return map[string]any{"JobList": jobs}, nil
	})

	reg("QueryJob", openapi.AuthUser, "Queries one job.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id := req.String("JobId")
		if id == "" {
			return nil, openapi.MissingParameter("JobId")
		}
		job, err := svc.GetOwnedJob(ctx, id, tenantID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Job": job}, nil
	})

	reg("ListJobs", openapi.AuthUser, "Lists jobs of the user (newest first).", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		jobs, total, err := svc.store.ListJobs(ctx, tenantID, req.String("State"), req.String("JobType"), pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		return map[string]any{"JobList": jobs, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	reg("CancelJob", openapi.AuthUser, "Cancels a job.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id := req.String("JobId")
		if id == "" {
			return nil, openapi.MissingParameter("JobId")
		}
		job, err := svc.CancelJob(ctx, id, tenantID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"JobId": job.ID, "State": job.State}, nil
	})

	// ------------------------------------------------------------ transcode templates
	reg("AddTranscodeTemplate", openapi.AuthUser, "Creates a transcode template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		p, err := bindTranscodeTemplate(req, true)
		if err != nil {
			return nil, err
		}
		t, err := svc.CreateTemplate(ctx, KindTranscode, tenantID, p.Name, p.config, ValidateTranscodeConfig)
		if err != nil {
			return nil, err
		}
		return map[string]any{"TranscodeTemplate": templateDTO(t, "TranscodeTemplateId")}, nil
	})

	reg("UpdateTranscodeTemplate", openapi.AuthUser, "Updates a transcode template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id, err := req.Int64("TranscodeTemplateId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("TranscodeTemplateId")
		}
		p, err := bindTranscodeTemplate(req, false)
		if err != nil {
			return nil, err
		}
		t, err := svc.UpdateTemplate(ctx, KindTranscode, id, tenantID, p.Name, p.config, ValidateTranscodeConfig)
		if err != nil {
			return nil, err
		}
		return map[string]any{"TranscodeTemplate": templateDTO(t, "TranscodeTemplateId")}, nil
	})

	reg("DeleteTranscodeTemplate", openapi.AuthUser, "Deletes a transcode template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id, err := req.Int64("TranscodeTemplateId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("TranscodeTemplateId")
		}
		if err := svc.DeleteTemplate(ctx, KindTranscode, id, tenantID); err != nil {
			return nil, err
		}
		return map[string]any{"TranscodeTemplateId": strconv.FormatInt(id, 10)}, nil
	})

	reg("ListTranscodeTemplate", openapi.AuthUser, "Lists transcode templates.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		items, total, err := svc.ListTemplates(ctx, KindTranscode, tenantID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"TranscodeTemplateList": templateList(items, "TranscodeTemplateId"),
			"Total":                 total, "PageNo": pageNo, "PageSize": pageSize,
		}, nil
	})

	reg("QueryTranscodeTemplateList", openapi.AuthUser, "Queries transcode templates by id.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		ids, err := int64List(req, "TranscodeTemplateIds")
		if err != nil {
			return nil, err
		}
		items, err := svc.QueryTemplates(ctx, KindTranscode, tenantID, ids)
		if err != nil {
			return nil, err
		}
		return map[string]any{"TranscodeTemplateList": templateList(items, "TranscodeTemplateId")}, nil
	})

	// ------------------------------------------------------------ snapshot templates
	reg("AddSnapshotTemplate", openapi.AuthUser, "Creates a snapshot template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		p, err := bindSnapshotTemplate(req, true)
		if err != nil {
			return nil, err
		}
		t, err := svc.CreateTemplate(ctx, KindSnapshot, tenantID, p.Name, p.config, ValidateSnapshotConfig)
		if err != nil {
			return nil, err
		}
		return map[string]any{"SnapshotTemplate": templateDTO(t, "SnapshotTemplateId")}, nil
	})

	reg("UpdateSnapshotTemplate", openapi.AuthUser, "Updates a snapshot template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id, err := req.Int64("SnapshotTemplateId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("SnapshotTemplateId")
		}
		p, err := bindSnapshotTemplate(req, false)
		if err != nil {
			return nil, err
		}
		t, err := svc.UpdateTemplate(ctx, KindSnapshot, id, tenantID, p.Name, p.config, ValidateSnapshotConfig)
		if err != nil {
			return nil, err
		}
		return map[string]any{"SnapshotTemplate": templateDTO(t, "SnapshotTemplateId")}, nil
	})

	reg("DeleteSnapshotTemplate", openapi.AuthUser, "Deletes a snapshot template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id, err := req.Int64("SnapshotTemplateId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("SnapshotTemplateId")
		}
		if err := svc.DeleteTemplate(ctx, KindSnapshot, id, tenantID); err != nil {
			return nil, err
		}
		return map[string]any{"SnapshotTemplateId": strconv.FormatInt(id, 10)}, nil
	})

	reg("ListSnapshotTemplate", openapi.AuthUser, "Lists snapshot templates.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		items, total, err := svc.ListTemplates(ctx, KindSnapshot, tenantID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"SnapshotTemplateList": templateList(items, "SnapshotTemplateId"),
			"Total":                total, "PageNo": pageNo, "PageSize": pageSize,
		}, nil
	})

	reg("QuerySnapshotTemplateList", openapi.AuthUser, "Queries snapshot templates by id.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		ids, err := int64List(req, "SnapshotTemplateIds")
		if err != nil {
			return nil, err
		}
		items, err := svc.QueryTemplates(ctx, KindSnapshot, tenantID, ids)
		if err != nil {
			return nil, err
		}
		return map[string]any{"SnapshotTemplateList": templateList(items, "SnapshotTemplateId")}, nil
	})

	// ------------------------------------------------------------ watermark templates
	reg("AddWatermarkTemplate", openapi.AuthUser, "Creates a watermark template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		p, err := bindWatermarkTemplate(req, true)
		if err != nil {
			return nil, err
		}
		t, err := svc.CreateTemplate(ctx, KindWatermark, tenantID, p.Name, p.config, ValidateWatermarkConfig)
		if err != nil {
			return nil, err
		}
		return map[string]any{"WatermarkTemplate": templateDTO(t, "WatermarkTemplateId")}, nil
	})

	reg("UpdateWatermarkTemplate", openapi.AuthUser, "Updates a watermark template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id, err := req.Int64("WatermarkTemplateId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("WatermarkTemplateId")
		}
		p, err := bindWatermarkTemplate(req, false)
		if err != nil {
			return nil, err
		}
		t, err := svc.UpdateTemplate(ctx, KindWatermark, id, tenantID, p.Name, p.config, ValidateWatermarkConfig)
		if err != nil {
			return nil, err
		}
		return map[string]any{"WatermarkTemplate": templateDTO(t, "WatermarkTemplateId")}, nil
	})

	reg("DeleteWatermarkTemplate", openapi.AuthUser, "Deletes a watermark template.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id, err := req.Int64("WatermarkTemplateId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("WatermarkTemplateId")
		}
		if err := svc.DeleteTemplate(ctx, KindWatermark, id, tenantID); err != nil {
			return nil, err
		}
		return map[string]any{"WatermarkTemplateId": strconv.FormatInt(id, 10)}, nil
	})

	reg("ListWatermarkTemplate", openapi.AuthUser, "Lists watermark templates.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		items, total, err := svc.ListTemplates(ctx, KindWatermark, tenantID, pageNo, pageSize)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"WatermarkTemplateList": templateList(items, "WatermarkTemplateId"),
			"Total":                 total, "PageNo": pageNo, "PageSize": pageSize,
		}, nil
	})

	reg("QueryWatermarkTemplateList", openapi.AuthUser, "Queries watermark templates by id.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		ids, err := int64List(req, "WatermarkTemplateIds")
		if err != nil {
			return nil, err
		}
		items, err := svc.QueryTemplates(ctx, KindWatermark, tenantID, ids)
		if err != nil {
			return nil, err
		}
		return map[string]any{"WatermarkTemplateList": templateList(items, "WatermarkTemplateId")}, nil
	})

	// ------------------------------------------------------------ pipelines
	reg("AddPipeline", openapi.AuthUser, "Creates a pipeline (job queue and notification policy).", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Name            string       `json:"Name" validate:"required"`
			State           string       `json:"State"`
			NotifyConfig    NotifyConfig `json:"NotifyConfig"`
			CapabilityClass string       `json:"CapabilityClass"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		p, err := svc.CreatePipeline(ctx, tenantID, PipelineInput{Name: in.Name, State: in.State, NotifyConfig: in.NotifyConfig, CapabilityClass: in.CapabilityClass})
		if err != nil {
			return nil, err
		}
		return map[string]any{"Pipeline": pipelineDTO(p)}, nil
	})

	reg("UpdatePipeline", openapi.AuthUser, "Updates a pipeline.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			PipelineID      openapi.FlexInt64 `json:"PipelineId" validate:"required"`
			Name            string            `json:"Name"`
			State           string            `json:"State"`
			NotifyConfig    NotifyConfig      `json:"NotifyConfig"`
			CapabilityClass string            `json:"CapabilityClass"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		p, err := svc.UpdatePipeline(ctx, tenantID, PipelineInput{ID: in.PipelineID.Int64(), Name: in.Name, State: in.State, NotifyConfig: in.NotifyConfig, CapabilityClass: in.CapabilityClass})
		if err != nil {
			return nil, err
		}
		return map[string]any{"Pipeline": pipelineDTO(p)}, nil
	})

	reg("DeletePipeline", openapi.AuthUser, "Deletes a pipeline.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		id, err := req.Int64("PipelineId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("PipelineId")
		}
		if err := svc.DeletePipeline(ctx, id, tenantID); err != nil {
			return nil, err
		}
		return map[string]any{"PipelineId": strconv.FormatInt(id, 10)}, nil
	})

	reg("ListPipeline", openapi.AuthUser, "Lists pipelines.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		items, total, err := svc.ListPipelines(ctx, tenantID, pageNo, pageSize, "")
		if err != nil {
			return nil, err
		}
		return map[string]any{"PipelineList": pipelineList(items), "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	reg("SearchPipeline", openapi.AuthUser, "Searches pipelines by name.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		pageNo, pageSize, err := pageParams(req)
		if err != nil {
			return nil, err
		}
		items, total, err := svc.ListPipelines(ctx, tenantID, pageNo, pageSize, req.String("Name"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"PipelineList": pipelineList(items), "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	reg("QueryPipelineList", openapi.AuthUser, "Queries pipelines by id.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		ids, err := int64List(req, "PipelineIds")
		if err != nil {
			return nil, err
		}
		var items []Pipeline
		for _, id := range ids {
			p, err := svc.GetOwnedPipeline(ctx, id, tenantID)
			if err != nil {
				var e *openapi.Error
				if ok := asAPIError(err, &e); ok && e.Code == "InvalidPipelineId.NotFound" {
					continue
				}
				return nil, err
			}
			items = append(items, *p)
		}
		return map[string]any{"PipelineList": pipelineList(items)}, nil
	})

	// ------------------------------------------------------------ buckets
	reg("CreateBucket", openapi.AuthService, "Registers a platform bucket for a user. Only the platform administrator and service accounts may call this.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		name := req.String("Bucket")
		if name == "" {
			return nil, openapi.MissingParameter("Bucket")
		}
		b, err := svc.CreatePlatformBucket(ctx, tenantID, name, req.String("Store"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"Bucket": b}, nil
	})

	reg("RegisterBucket", openapi.AuthUser, "Registers a bucket in the user's own S3 compatible storage. The endpoint must be in the platform allowlist; the credentials are stored encrypted and probed (write, read, list, delete) before the bucket is accepted.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		// The storage credentials are AccessKey / SecretKey: "AccessKeyId"
		// is a common parameter of the protocol (the caller's own key) and
		// is filtered out before binding.
		var in struct {
			Bucket    string `json:"Bucket" validate:"required"`
			Endpoint  string `json:"Endpoint" validate:"required"`
			Region    string `json:"Region"`
			AccessKey string `json:"AccessKey" validate:"required"`
			SecretKey string `json:"SecretKey" validate:"required"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		b, err := svc.RegisterBucket(ctx, tenantID, RegisterBucketInput{
			Name: in.Bucket, Endpoint: in.Endpoint, Region: in.Region,
			AccessKeyID: in.AccessKey, AccessKeySecret: in.SecretKey,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"Bucket": b}, nil
	})

	reg("UpdateBucketCredentials", openapi.AuthUser, "Replaces the credentials of a bucket in the user's own storage; the new credentials are probed before they are stored.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			Bucket    string `json:"Bucket" validate:"required"`
			AccessKey string `json:"AccessKey" validate:"required"`
			SecretKey string `json:"SecretKey" validate:"required"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		b, err := svc.UpdateBucketCredentials(ctx, tenantID, in.Bucket, in.AccessKey, in.SecretKey)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Bucket": b}, nil
	})

	reg("ValidateBucket", openapi.AuthUser, "Runs the compatibility probe of a bucket again and records the result.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		name := req.String("Bucket")
		if name == "" {
			return nil, openapi.MissingParameter("Bucket")
		}
		b, err := svc.ValidateBucket(ctx, tenantID, name)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Bucket": b}, nil
	})

	reg("DisableBucket", openapi.AuthUser, "Disables a bucket: jobs can no longer reference it.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, trusted, err := scope(req)
		if err != nil {
			return nil, err
		}
		name := req.String("Bucket")
		if name == "" {
			return nil, openapi.MissingParameter("Bucket")
		}
		b, err := svc.SetBucketStatus(ctx, tenantID, name, BucketDisabled, trusted)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Bucket": b}, nil
	})

	reg("EnableBucket", openapi.AuthUser, "Enables a bucket again.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, trusted, err := scope(req)
		if err != nil {
			return nil, err
		}
		name := req.String("Bucket")
		if name == "" {
			return nil, openapi.MissingParameter("Bucket")
		}
		b, err := svc.SetBucketStatus(ctx, tenantID, name, BucketActive, trusted)
		if err != nil {
			return nil, err
		}
		return map[string]any{"Bucket": b}, nil
	})

	reg("ListBuckets", openapi.AuthUser, "Lists the buckets of the user.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, _, err := scope(req)
		if err != nil {
			return nil, err
		}
		items, err := svc.ListBuckets(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		if items == nil {
			items = []Bucket{}
		}
		return map[string]any{"BucketList": items}, nil
	})

	reg("DeleteBucket", openapi.AuthUser, "Unregisters a bucket. Objects in the bucket are not deleted.", func(ctx context.Context, req *openapi.Request) (any, error) {
		tenantID, trusted, err := scope(req)
		if err != nil {
			return nil, err
		}
		name := req.String("Bucket")
		if name == "" {
			return nil, openapi.MissingParameter("Bucket")
		}
		b, err := svc.store.GetBucket(ctx, tenantID, name)
		if err != nil {
			return nil, err
		}
		if b.Kind == BucketKindPlatform && !trusted {
			return nil, openapi.Forbidden("platform bucket %q can only be unregistered by the platform administrator or a service account", name)
		}
		if err := svc.DeleteBucket(ctx, tenantID, name); err != nil {
			return nil, err
		}
		return map[string]any{"Bucket": name}, nil
	})

	registerWorkflowActions(srv, svc)
}

// scope resolves the tenant a request acts on and whether the caller is a
// trusted service account. Service accounts and root must pass TenantId.
func scope(req *openapi.Request) (tenantID int64, trusted bool, err error) {
	trusted = req.Principal.Role == openapi.RoleService || req.Principal.Role == openapi.RoleRoot
	tenantID = req.TenantID()
	if tenantID == 0 || (trusted && req.String("TenantId") == "") {
		return 0, false, openapi.MissingParameter("TenantId")
	}
	return tenantID, trusted, nil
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

func int64List(req *openapi.Request, name string) ([]int64, error) {
	strs, err := idList(req, name)
	if err != nil {
		return nil, err
	}
	if len(strs) == 0 {
		return nil, openapi.MissingParameter(name)
	}
	out := make([]int64, 0, len(strs))
	for _, s := range strs {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id <= 0 {
			return nil, openapi.InvalidParameter("%s contains an invalid id %q", name, s)
		}
		out = append(out, id)
	}
	return out, nil
}

func asAPIError(err error, target **openapi.Error) bool {
	e, ok := err.(*openapi.Error)
	if ok {
		*target = e
	}
	return ok
}

// ---------------------------------------------------------------- DTOs

func templateDTO(t *Template, idField string) map[string]any {
	m := map[string]any{}
	var cfg map[string]json.RawMessage
	if json.Unmarshal([]byte(t.Config), &cfg) == nil {
		for k, v := range cfg {
			m[k] = v
		}
	}
	m[idField] = strconv.FormatInt(t.ID, 10)
	m["Name"] = t.Name
	m["Status"] = t.Status
	m["CreateTime"] = t.CreatedAt
	m["UpdateTime"] = t.UpdatedAt
	return m
}

func templateList(items []Template, idField string) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, templateDTO(&items[i], idField))
	}
	return out
}

func pipelineDTO(p *Pipeline) map[string]any {
	notify := p.NotifyConfig
	if notify.Secret != "" {
		notify.Secret = "******"
	}
	return map[string]any{
		"PipelineId":      strconv.FormatInt(p.ID, 10),
		"Name":            p.Name,
		"State":           p.State,
		"NotifyConfig":    notify,
		"CapabilityClass": p.CapabilityClass,
		"CreateTime":      p.CreatedAt,
		"UpdateTime":      p.UpdatedAt,
	}
}

func pipelineList(items []Pipeline) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, pipelineDTO(&items[i]))
	}
	return out
}

func workflowDTO(w *Workflow) map[string]any {
	return map[string]any{
		"MediaWorkflowId": strconv.FormatInt(w.ID, 10),
		"Name":            w.Name,
		"Topology":        w.Topology,
		"State":           w.State,
		"CreateTime":      w.CreatedAt,
		"UpdateTime":      w.UpdatedAt,
	}
}

func workflowList(items []Workflow) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, workflowDTO(&items[i]))
	}
	return out
}

type namedConfig struct {
	Name   string
	config string
}

func bindTranscodeTemplate(req *openapi.Request, requireName bool) (namedConfig, error) {
	var in struct {
		Name        string              `json:"Name"`
		Container   ffmpeg.Container    `json:"Container"`
		Video       ffmpeg.Video        `json:"Video"`
		Audio       ffmpeg.Audio        `json:"Audio"`
		TransConfig *ffmpeg.TransConfig `json:"TransConfig"`
		MuxConfig   *ffmpeg.MuxConfig   `json:"MuxConfig"`
		Watermarks  []ffmpeg.Watermark  `json:"Watermarks"`
	}
	if err := req.Bind(&in); err != nil {
		return namedConfig{}, err
	}
	if requireName && in.Name == "" {
		return namedConfig{}, openapi.MissingParameter("Name")
	}
	if in.Container.Format == "" {
		if requireName {
			return namedConfig{}, openapi.MissingParameter("Container.Format")
		}
		return namedConfig{Name: in.Name}, nil // name-only update
	}
	cfg, err := json.Marshal(ffmpeg.TranscodeTemplate{
		Container: in.Container, Video: in.Video, Audio: in.Audio,
		TransConfig: in.TransConfig, MuxConfig: in.MuxConfig, Watermarks: in.Watermarks,
	})
	if err != nil {
		return namedConfig{}, openapi.InternalError("failed to encode template: %v", err)
	}
	return namedConfig{Name: in.Name, config: string(cfg)}, nil
}

func bindSnapshotTemplate(req *openapi.Request, requireName bool) (namedConfig, error) {
	var in struct {
		Name           string                  `json:"Name"`
		SnapshotConfig ffmpeg.SnapshotTemplate `json:"SnapshotConfig"`
		Type           string                  `json:"Type"`
		Count          int                     `json:"Count"`
		Interval       float64                 `json:"Interval"`
		Time           float64                 `json:"Time"`
		StartTime      float64                 `json:"StartTime"`
		EndTime        float64                 `json:"EndTime"`
		Width          int                     `json:"Width"`
		Height         int                     `json:"Height"`
		Format         string                  `json:"Format"`
		Rows           int                     `json:"Rows"`
		Cols           int                     `json:"Cols"`
	}
	if err := req.Bind(&in); err != nil {
		return namedConfig{}, err
	}
	if requireName && in.Name == "" {
		return namedConfig{}, openapi.MissingParameter("Name")
	}
	cfg := in.SnapshotConfig
	provided := req.Has("SnapshotConfig") || cfg.Type != "" || cfg.Count != 0 || cfg.Interval != 0 || len(cfg.Times) > 0 ||
		cfg.StartTime != 0 || cfg.EndTime != 0 || cfg.Width != 0 || cfg.Height != 0 || cfg.Format != "" ||
		cfg.Rows != 0 || cfg.Cols != 0 || cfg.ScaleType != "" ||
		in.Type != "" || in.Count != 0 || in.Interval != 0 || in.Time != 0 ||
		in.Width != 0 || in.Height != 0 || in.Format != "" || in.Rows != 0 || in.Cols != 0
	if !provided {
		if requireName {
			return namedConfig{}, openapi.MissingParameter("SnapshotConfig")
		}
		return namedConfig{Name: in.Name}, nil
	}
	if in.Type != "" {
		cfg.Type = in.Type
	}
	if in.Count != 0 {
		cfg.Count = in.Count
	}
	if in.Interval != 0 {
		cfg.Interval = in.Interval
	}
	if in.Time != 0 {
		cfg.Times = []float64{in.Time}
	}
	if in.StartTime != 0 {
		cfg.StartTime = in.StartTime
	}
	if in.EndTime != 0 {
		cfg.EndTime = in.EndTime
	}
	if in.Width != 0 {
		cfg.Width = in.Width
	}
	if in.Height != 0 {
		cfg.Height = in.Height
	}
	if in.Format != "" {
		cfg.Format = in.Format
	}
	if in.Rows != 0 {
		cfg.Rows = in.Rows
	}
	if in.Cols != 0 {
		cfg.Cols = in.Cols
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return namedConfig{}, openapi.InternalError("failed to encode template: %v", err)
	}
	return namedConfig{Name: in.Name, config: string(raw)}, nil
}

func bindWatermarkTemplate(req *openapi.Request, requireName bool) (namedConfig, error) {
	var in struct {
		Name            string           `json:"Name"`
		WatermarkConfig ffmpeg.Watermark `json:"WatermarkConfig"`
	}
	if err := req.Bind(&in); err != nil {
		return namedConfig{}, err
	}
	if requireName && in.Name == "" {
		return namedConfig{}, openapi.MissingParameter("Name")
	}
	cfg := in.WatermarkConfig
	provided := req.Has("WatermarkConfig") || cfg.Type != "" || cfg.Content != ""
	if !provided {
		if requireName {
			return namedConfig{}, openapi.MissingParameter("WatermarkConfig")
		}
		return namedConfig{Name: in.Name}, nil
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return namedConfig{}, openapi.InternalError("failed to encode template: %v", err)
	}
	return namedConfig{Name: in.Name, config: string(raw)}, nil
}
