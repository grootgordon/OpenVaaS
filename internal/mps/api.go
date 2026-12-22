package mps

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// APIVersion is the MPS API version (same as Alibaba Cloud MPS).
const APIVersion = "2014-06-18"

// registerTyped registers one action with the named request and response
// types of the contract (contract.go).
func registerTyped[Req any, Resp any](srv *openapi.Server, name string, level openapi.AuthLevel, doc string, h openapi.TypedHandler[Req, Resp]) {
	openapi.RegisterTyped(srv, APIVersion, name, level, doc, h)
}

// RegisterActions registers every MPS OpenAPI action.
func RegisterActions(srv *openapi.Server, svc *Service) {
	// ------------------------------------------------------------ jobs
	registerTyped[SubmitJobsRequest, SubmitJobsResponse](srv, "SubmitJobs", openapi.AuthUser, "Submits a transcode job with one or more outputs.",
		func(ctx context.Context, req *openapi.Request, in *SubmitJobsRequest) (*SubmitJobsResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			jobs, err := svc.SubmitJobs(ctx, tenantID, SubmitJobsInput{
				Input: in.Input, Outputs: in.Outputs, OutputBucket: in.OutputBucket, OutputLocation: in.OutputLocation,
				PipelineID: in.PipelineID.Int64(), UserData: in.UserData, ClientRequestID: in.ClientRequestID, Priority: in.Priority,
			})
			if err != nil {
				return nil, err
			}
			return &SubmitJobsResponse{JobList: jobs}, nil
		})

	registerTyped[SubmitTranscodeJobRequest, SubmitTranscodeJobResponse](srv, "SubmitTranscodeJob", openapi.AuthUser, "Submits a transcode job with a single output.",
		func(ctx context.Context, req *openapi.Request, in *SubmitTranscodeJobRequest) (*SubmitTranscodeJobResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			jobs, err := svc.SubmitJobs(ctx, tenantID, SubmitJobsInput{
				Input: in.Input, Outputs: []Output{in.Output}, OutputBucket: in.OutputBucket, OutputLocation: in.OutputLocation,
				PipelineID: in.PipelineID.Int64(), UserData: in.UserData, ClientRequestID: in.ClientRequestID, Priority: in.Priority,
			})
			if err != nil {
				return nil, err
			}
			return &SubmitTranscodeJobResponse{JobList: jobs}, nil
		})

	registerTyped[SubmitSnapshotJobRequest, SubmitSnapshotJobResponse](srv, "SubmitSnapshotJob", openapi.AuthUser, "Submits a snapshot or sprite job.",
		func(ctx context.Context, req *openapi.Request, in *SubmitSnapshotJobRequest) (*SubmitSnapshotJobResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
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
			return &SubmitSnapshotJobResponse{Job: job}, nil
		})

	registerTyped[SubmitMediaInfoJobRequest, SubmitMediaInfoJobResponse](srv, "SubmitMediaInfoJob", openapi.AuthUser, "Submits a media information job (ffprobe).",
		func(ctx context.Context, req *openapi.Request, in *SubmitMediaInfoJobRequest) (*SubmitMediaInfoJobResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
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
			return &SubmitMediaInfoJobResponse{Job: job}, nil
		})

	registerTyped[SubmitAnalysisJobRequest, SubmitAnalysisJobResponse](srv, "SubmitAnalysisJob", openapi.AuthUser, "Submits a content analysis job (scenes, black frames, silence, loudness).",
		func(ctx context.Context, req *openapi.Request, in *SubmitAnalysisJobRequest) (*SubmitAnalysisJobResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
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
			return &SubmitAnalysisJobResponse{Job: job}, nil
		})

	registerTyped[QueryJobListRequest, QueryJobListResponse](srv, "QueryJobList", openapi.AuthUser, "Queries jobs by id.",
		func(ctx context.Context, req *openapi.Request, in *QueryJobListRequest) (*QueryJobListResponse, error) {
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
			if includeLog(req) {
				for _, j := range jobs {
					j.FfmpegLog, _ = svc.store.JobFFmpegLog(ctx, j.ID)
				}
			}
			return &QueryJobListResponse{JobList: nonNilJobs(jobs)}, nil
		})

	registerTyped[QueryJobRequest, QueryJobResponse](srv, "QueryJob", openapi.AuthUser, "Queries one job.",
		func(ctx context.Context, req *openapi.Request, in *QueryJobRequest) (*QueryJobResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			job, err := svc.GetOwnedJob(ctx, in.JobId, tenantID)
			if err != nil {
				return nil, err
			}
			if includeLog(req) {
				job.FfmpegLog, _ = svc.store.JobFFmpegLog(ctx, in.JobId)
			}
			return &QueryJobResponse{Job: job}, nil
		})

	registerTyped[ListJobsRequest, ListJobsResponse](srv, "ListJobs", openapi.AuthUser, "Lists jobs of the user (newest first).",
		func(ctx context.Context, req *openapi.Request, in *ListJobsRequest) (*ListJobsResponse, error) {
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
			return &ListJobsResponse{JobList: nonNilJobs(jobs), Total: total, PageNo: pageNo, PageSize: pageSize}, nil
		})

	registerTyped[CancelJobRequest, CancelJobResponse](srv, "CancelJob", openapi.AuthUser, "Cancels a job.",
		func(ctx context.Context, req *openapi.Request, in *CancelJobRequest) (*CancelJobResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			job, err := svc.CancelJob(ctx, in.JobId, tenantID)
			if err != nil {
				return nil, err
			}
			return &CancelJobResponse{JobId: job.ID, State: job.State}, nil
		})

	// ------------------------------------------------------------ transcode templates
	registerTyped[AddTranscodeTemplateRequest, AddTranscodeTemplateResponse](srv, "AddTranscodeTemplate", openapi.AuthUser, "Creates a transcode template.",
		func(ctx context.Context, req *openapi.Request, in *AddTranscodeTemplateRequest) (*AddTranscodeTemplateResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			p, err := transcodeConfig(transcodeParams{
				Name: in.Name, Container: in.Container, Video: in.Video, Audio: in.Audio,
				TransConfig: in.TransConfig, MuxConfig: in.MuxConfig, Watermarks: in.Watermarks,
			}, true)
			if err != nil {
				return nil, err
			}
			t, err := svc.CreateTemplate(ctx, KindTranscode, tenantID, p.Name, p.config, ValidateTranscodeConfig)
			if err != nil {
				return nil, err
			}
			return &AddTranscodeTemplateResponse{TranscodeTemplate: transcodeTemplateDTO(t)}, nil
		})

	registerTyped[UpdateTranscodeTemplateRequest, UpdateTranscodeTemplateResponse](srv, "UpdateTranscodeTemplate", openapi.AuthUser, "Updates a transcode template.",
		func(ctx context.Context, req *openapi.Request, in *UpdateTranscodeTemplateRequest) (*UpdateTranscodeTemplateResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			p, err := transcodeConfig(transcodeParams{
				Name: in.Name, Container: in.Container, Video: in.Video, Audio: in.Audio,
				TransConfig: in.TransConfig, MuxConfig: in.MuxConfig, Watermarks: in.Watermarks,
			}, false)
			if err != nil {
				return nil, err
			}
			t, err := svc.UpdateTemplate(ctx, KindTranscode, in.TranscodeTemplateId.Int64(), tenantID, p.Name, p.config, ValidateTranscodeConfig)
			if err != nil {
				return nil, err
			}
			return &UpdateTranscodeTemplateResponse{TranscodeTemplate: transcodeTemplateDTO(t)}, nil
		})

	registerTyped[DeleteTranscodeTemplateRequest, DeleteTranscodeTemplateResponse](srv, "DeleteTranscodeTemplate", openapi.AuthUser, "Deletes a transcode template.",
		func(ctx context.Context, req *openapi.Request, in *DeleteTranscodeTemplateRequest) (*DeleteTranscodeTemplateResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			id := in.TranscodeTemplateId.Int64()
			if err := svc.DeleteTemplate(ctx, KindTranscode, id, tenantID); err != nil {
				return nil, err
			}
			return &DeleteTranscodeTemplateResponse{TranscodeTemplateId: strconv.FormatInt(id, 10)}, nil
		})

	registerTyped[ListTranscodeTemplateRequest, ListTranscodeTemplateResponse](srv, "ListTranscodeTemplate", openapi.AuthUser, "Lists transcode templates.",
		func(ctx context.Context, req *openapi.Request, in *ListTranscodeTemplateRequest) (*ListTranscodeTemplateResponse, error) {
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
			return &ListTranscodeTemplateResponse{
				TranscodeTemplateList: transcodeTemplateList(items), Total: total, PageNo: pageNo, PageSize: pageSize,
			}, nil
		})

	registerTyped[QueryTranscodeTemplateListRequest, QueryTranscodeTemplateListResponse](srv, "QueryTranscodeTemplateList", openapi.AuthUser, "Queries transcode templates by id.",
		func(ctx context.Context, req *openapi.Request, in *QueryTranscodeTemplateListRequest) (*QueryTranscodeTemplateListResponse, error) {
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
			return &QueryTranscodeTemplateListResponse{TranscodeTemplateList: transcodeTemplateList(items)}, nil
		})

	// ------------------------------------------------------------ snapshot templates
	registerTyped[AddSnapshotTemplateRequest, AddSnapshotTemplateResponse](srv, "AddSnapshotTemplate", openapi.AuthUser, "Creates a snapshot template.",
		func(ctx context.Context, req *openapi.Request, in *AddSnapshotTemplateRequest) (*AddSnapshotTemplateResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			p, err := snapshotConfig(req, snapshotParams{
				Name: in.Name, SnapshotConfig: in.SnapshotConfig, Type: in.Type, Count: in.Count, Interval: in.Interval,
				Time: in.Time, StartTime: in.StartTime, EndTime: in.EndTime, Width: in.Width, Height: in.Height,
				Format: in.Format, Rows: in.Rows, Cols: in.Cols,
			}, true)
			if err != nil {
				return nil, err
			}
			t, err := svc.CreateTemplate(ctx, KindSnapshot, tenantID, p.Name, p.config, ValidateSnapshotConfig)
			if err != nil {
				return nil, err
			}
			return &AddSnapshotTemplateResponse{SnapshotTemplate: snapshotTemplateDTO(t)}, nil
		})

	registerTyped[UpdateSnapshotTemplateRequest, UpdateSnapshotTemplateResponse](srv, "UpdateSnapshotTemplate", openapi.AuthUser, "Updates a snapshot template.",
		func(ctx context.Context, req *openapi.Request, in *UpdateSnapshotTemplateRequest) (*UpdateSnapshotTemplateResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			p, err := snapshotConfig(req, snapshotParams{
				Name: in.Name, SnapshotConfig: in.SnapshotConfig, Type: in.Type, Count: in.Count, Interval: in.Interval,
				Time: in.Time, StartTime: in.StartTime, EndTime: in.EndTime, Width: in.Width, Height: in.Height,
				Format: in.Format, Rows: in.Rows, Cols: in.Cols,
			}, false)
			if err != nil {
				return nil, err
			}
			t, err := svc.UpdateTemplate(ctx, KindSnapshot, in.SnapshotTemplateId.Int64(), tenantID, p.Name, p.config, ValidateSnapshotConfig)
			if err != nil {
				return nil, err
			}
			return &UpdateSnapshotTemplateResponse{SnapshotTemplate: snapshotTemplateDTO(t)}, nil
		})

	registerTyped[DeleteSnapshotTemplateRequest, DeleteSnapshotTemplateResponse](srv, "DeleteSnapshotTemplate", openapi.AuthUser, "Deletes a snapshot template.",
		func(ctx context.Context, req *openapi.Request, in *DeleteSnapshotTemplateRequest) (*DeleteSnapshotTemplateResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			id := in.SnapshotTemplateId.Int64()
			if err := svc.DeleteTemplate(ctx, KindSnapshot, id, tenantID); err != nil {
				return nil, err
			}
			return &DeleteSnapshotTemplateResponse{SnapshotTemplateId: strconv.FormatInt(id, 10)}, nil
		})

	registerTyped[ListSnapshotTemplateRequest, ListSnapshotTemplateResponse](srv, "ListSnapshotTemplate", openapi.AuthUser, "Lists snapshot templates.",
		func(ctx context.Context, req *openapi.Request, in *ListSnapshotTemplateRequest) (*ListSnapshotTemplateResponse, error) {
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
			return &ListSnapshotTemplateResponse{
				SnapshotTemplateList: snapshotTemplateList(items), Total: total, PageNo: pageNo, PageSize: pageSize,
			}, nil
		})

	registerTyped[QuerySnapshotTemplateListRequest, QuerySnapshotTemplateListResponse](srv, "QuerySnapshotTemplateList", openapi.AuthUser, "Queries snapshot templates by id.",
		func(ctx context.Context, req *openapi.Request, in *QuerySnapshotTemplateListRequest) (*QuerySnapshotTemplateListResponse, error) {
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
			return &QuerySnapshotTemplateListResponse{SnapshotTemplateList: snapshotTemplateList(items)}, nil
		})

	// ------------------------------------------------------------ watermark templates
	registerTyped[AddWatermarkTemplateRequest, AddWatermarkTemplateResponse](srv, "AddWatermarkTemplate", openapi.AuthUser, "Creates a watermark template.",
		func(ctx context.Context, req *openapi.Request, in *AddWatermarkTemplateRequest) (*AddWatermarkTemplateResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			p, err := watermarkConfig(req, watermarkParams{Name: in.Name, WatermarkConfig: in.WatermarkConfig}, true)
			if err != nil {
				return nil, err
			}
			t, err := svc.CreateTemplate(ctx, KindWatermark, tenantID, p.Name, p.config, ValidateWatermarkConfig)
			if err != nil {
				return nil, err
			}
			return &AddWatermarkTemplateResponse{WatermarkTemplate: watermarkTemplateDTO(t)}, nil
		})

	registerTyped[UpdateWatermarkTemplateRequest, UpdateWatermarkTemplateResponse](srv, "UpdateWatermarkTemplate", openapi.AuthUser, "Updates a watermark template.",
		func(ctx context.Context, req *openapi.Request, in *UpdateWatermarkTemplateRequest) (*UpdateWatermarkTemplateResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			p, err := watermarkConfig(req, watermarkParams{Name: in.Name, WatermarkConfig: in.WatermarkConfig}, false)
			if err != nil {
				return nil, err
			}
			t, err := svc.UpdateTemplate(ctx, KindWatermark, in.WatermarkTemplateId.Int64(), tenantID, p.Name, p.config, ValidateWatermarkConfig)
			if err != nil {
				return nil, err
			}
			return &UpdateWatermarkTemplateResponse{WatermarkTemplate: watermarkTemplateDTO(t)}, nil
		})

	registerTyped[DeleteWatermarkTemplateRequest, DeleteWatermarkTemplateResponse](srv, "DeleteWatermarkTemplate", openapi.AuthUser, "Deletes a watermark template.",
		func(ctx context.Context, req *openapi.Request, in *DeleteWatermarkTemplateRequest) (*DeleteWatermarkTemplateResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			id := in.WatermarkTemplateId.Int64()
			if err := svc.DeleteTemplate(ctx, KindWatermark, id, tenantID); err != nil {
				return nil, err
			}
			return &DeleteWatermarkTemplateResponse{WatermarkTemplateId: strconv.FormatInt(id, 10)}, nil
		})

	registerTyped[ListWatermarkTemplateRequest, ListWatermarkTemplateResponse](srv, "ListWatermarkTemplate", openapi.AuthUser, "Lists watermark templates.",
		func(ctx context.Context, req *openapi.Request, in *ListWatermarkTemplateRequest) (*ListWatermarkTemplateResponse, error) {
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
			return &ListWatermarkTemplateResponse{
				WatermarkTemplateList: watermarkTemplateList(items), Total: total, PageNo: pageNo, PageSize: pageSize,
			}, nil
		})

	registerTyped[QueryWatermarkTemplateListRequest, QueryWatermarkTemplateListResponse](srv, "QueryWatermarkTemplateList", openapi.AuthUser, "Queries watermark templates by id.",
		func(ctx context.Context, req *openapi.Request, in *QueryWatermarkTemplateListRequest) (*QueryWatermarkTemplateListResponse, error) {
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
			return &QueryWatermarkTemplateListResponse{WatermarkTemplateList: watermarkTemplateList(items)}, nil
		})

	// ------------------------------------------------------------ pipelines
	registerTyped[AddPipelineRequest, AddPipelineResponse](srv, "AddPipeline", openapi.AuthUser, "Creates a pipeline (job queue, concurrency quota and notification policy).",
		func(ctx context.Context, req *openapi.Request, in *AddPipelineRequest) (*AddPipelineResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			quota, err := quotaParam(req)
			if err != nil {
				return nil, err
			}
			p, err := svc.CreatePipeline(ctx, tenantID, PipelineInput{Name: in.Name, State: in.State, NotifyConfig: in.NotifyConfig, CapabilityClass: in.CapabilityClass, MaxConcurrency: quota})
			if err != nil {
				return nil, err
			}
			return &AddPipelineResponse{Pipeline: pipelineDTO(p)}, nil
		})

	registerTyped[UpdatePipelineRequest, UpdatePipelineResponse](srv, "UpdatePipeline", openapi.AuthUser, "Updates a pipeline.",
		func(ctx context.Context, req *openapi.Request, in *UpdatePipelineRequest) (*UpdatePipelineResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			quota, err := quotaParam(req)
			if err != nil {
				return nil, err
			}
			p, err := svc.UpdatePipeline(ctx, tenantID, PipelineInput{ID: in.PipelineId.Int64(), Name: in.Name, State: in.State, NotifyConfig: in.NotifyConfig, CapabilityClass: in.CapabilityClass, MaxConcurrency: quota})
			if err != nil {
				return nil, err
			}
			return &UpdatePipelineResponse{Pipeline: pipelineDTO(p)}, nil
		})

	registerTyped[DeletePipelineRequest, DeletePipelineResponse](srv, "DeletePipeline", openapi.AuthUser, "Deletes a pipeline.",
		func(ctx context.Context, req *openapi.Request, in *DeletePipelineRequest) (*DeletePipelineResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			id := in.PipelineId.Int64()
			if err := svc.DeletePipeline(ctx, id, tenantID); err != nil {
				return nil, err
			}
			return &DeletePipelineResponse{PipelineId: strconv.FormatInt(id, 10)}, nil
		})

	registerTyped[ListPipelineRequest, ListPipelineResponse](srv, "ListPipeline", openapi.AuthUser, "Lists pipelines.",
		func(ctx context.Context, req *openapi.Request, in *ListPipelineRequest) (*ListPipelineResponse, error) {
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
			return &ListPipelineResponse{PipelineList: pipelineList(items), Total: total, PageNo: pageNo, PageSize: pageSize}, nil
		})

	registerTyped[SearchPipelineRequest, SearchPipelineResponse](srv, "SearchPipeline", openapi.AuthUser, "Searches pipelines by name.",
		func(ctx context.Context, req *openapi.Request, in *SearchPipelineRequest) (*SearchPipelineResponse, error) {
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
			return &SearchPipelineResponse{PipelineList: pipelineList(items), Total: total, PageNo: pageNo, PageSize: pageSize}, nil
		})

	registerTyped[QueryPipelineListRequest, QueryPipelineListResponse](srv, "QueryPipelineList", openapi.AuthUser, "Queries pipelines by id.",
		func(ctx context.Context, req *openapi.Request, in *QueryPipelineListRequest) (*QueryPipelineListResponse, error) {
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
			return &QueryPipelineListResponse{PipelineList: pipelineList(items)}, nil
		})

	// ------------------------------------------------------------ buckets
	registerTyped[CreateBucketRequest, CreateBucketResponse](srv, "CreateBucket", openapi.AuthService, "Registers a platform bucket for a user. Only the platform administrator and service accounts may call this.",
		func(ctx context.Context, req *openapi.Request, in *CreateBucketRequest) (*CreateBucketResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			b, err := svc.CreatePlatformBucket(ctx, tenantID, in.Bucket, in.Store)
			if err != nil {
				return nil, err
			}
			return &CreateBucketResponse{Bucket: b}, nil
		})

	registerTyped[RegisterBucketRequest, RegisterBucketResponse](srv, "RegisterBucket", openapi.AuthUser, "Registers a bucket in the user's own S3 compatible storage. The endpoint must be in the platform allowlist; the credentials are stored encrypted and probed (write, read, list, delete) before the bucket is accepted.",
		func(ctx context.Context, req *openapi.Request, in *RegisterBucketRequest) (*RegisterBucketResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			b, err := svc.RegisterBucket(ctx, tenantID, RegisterBucketInput{
				Name: in.Bucket, Endpoint: in.Endpoint, Region: in.Region,
				AccessKeyID: in.AccessKey, AccessKeySecret: in.SecretKey,
			})
			if err != nil {
				return nil, err
			}
			return &RegisterBucketResponse{Bucket: b}, nil
		})

	registerTyped[UpdateBucketCredentialsRequest, UpdateBucketCredentialsResponse](srv, "UpdateBucketCredentials", openapi.AuthUser, "Replaces the credentials of a bucket in the user's own storage; the new credentials are probed before they are stored.",
		func(ctx context.Context, req *openapi.Request, in *UpdateBucketCredentialsRequest) (*UpdateBucketCredentialsResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			b, err := svc.UpdateBucketCredentials(ctx, tenantID, in.Bucket, in.AccessKey, in.SecretKey)
			if err != nil {
				return nil, err
			}
			return &UpdateBucketCredentialsResponse{Bucket: b}, nil
		})

	registerTyped[ValidateBucketRequest, ValidateBucketResponse](srv, "ValidateBucket", openapi.AuthUser, "Runs the compatibility probe of a bucket again and records the result.",
		func(ctx context.Context, req *openapi.Request, in *ValidateBucketRequest) (*ValidateBucketResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			b, err := svc.ValidateBucket(ctx, tenantID, in.Bucket)
			if err != nil {
				return nil, err
			}
			return &ValidateBucketResponse{Bucket: b}, nil
		})

	registerTyped[DisableBucketRequest, DisableBucketResponse](srv, "DisableBucket", openapi.AuthUser, "Disables a bucket: jobs can no longer reference it.",
		func(ctx context.Context, req *openapi.Request, in *DisableBucketRequest) (*DisableBucketResponse, error) {
			tenantID, trusted, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			b, err := svc.SetBucketStatus(ctx, tenantID, in.Bucket, BucketDisabled, trusted)
			if err != nil {
				return nil, err
			}
			return &DisableBucketResponse{Bucket: b}, nil
		})

	registerTyped[EnableBucketRequest, EnableBucketResponse](srv, "EnableBucket", openapi.AuthUser, "Enables a bucket again.",
		func(ctx context.Context, req *openapi.Request, in *EnableBucketRequest) (*EnableBucketResponse, error) {
			tenantID, trusted, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			b, err := svc.SetBucketStatus(ctx, tenantID, in.Bucket, BucketActive, trusted)
			if err != nil {
				return nil, err
			}
			return &EnableBucketResponse{Bucket: b}, nil
		})

	registerTyped[ListBucketsRequest, ListBucketsResponse](srv, "ListBuckets", openapi.AuthUser, "Lists the buckets of the user.",
		func(ctx context.Context, req *openapi.Request, in *ListBucketsRequest) (*ListBucketsResponse, error) {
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
			return &ListBucketsResponse{BucketList: items}, nil
		})

	registerTyped[DeleteBucketRequest, DeleteBucketResponse](srv, "DeleteBucket", openapi.AuthUser, "Unregisters a bucket. Objects in the bucket are not deleted.",
		func(ctx context.Context, req *openapi.Request, in *DeleteBucketRequest) (*DeleteBucketResponse, error) {
			tenantID, trusted, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			b, err := svc.store.GetBucket(ctx, tenantID, in.Bucket)
			if err != nil {
				return nil, err
			}
			if b.Kind == BucketKindPlatform && !trusted {
				return nil, openapi.Forbidden("platform bucket %q can only be unregistered by the platform administrator or a service account", in.Bucket)
			}
			if err := svc.DeleteBucket(ctx, tenantID, in.Bucket); err != nil {
				return nil, err
			}
			return &DeleteBucketResponse{Bucket: in.Bucket}, nil
		})

	// ------------------------------------------------------------ notifications
	registerTyped[ListNotificationsRequest, ListNotificationsResponse](srv, "ListNotifications", openapi.AuthUser, "Lists the job completion notification records of the user (newest first).",
		func(ctx context.Context, req *openapi.Request, in *ListNotificationsRequest) (*ListNotificationsResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			pageNo, pageSize, err := pageParams(req)
			if err != nil {
				return nil, err
			}
			items, total, err := svc.store.ListNotifications(ctx, tenantID, req.String("JobId"), req.String("Status"), pageNo, pageSize)
			if err != nil {
				return nil, err
			}
			return &ListNotificationsResponse{NotificationList: notificationList(items), Total: total, PageNo: pageNo, PageSize: pageSize}, nil
		})

	registerTyped[ResendNotificationRequest, ResendNotificationResponse](srv, "ResendNotification", openapi.AuthUser, "Queues a notification for another delivery.",
		func(ctx context.Context, req *openapi.Request, in *ResendNotificationRequest) (*ResendNotificationResponse, error) {
			tenantID, _, err := scope(req)
			if err != nil {
				return nil, err
			}
			if err := req.Bind(in); err != nil {
				return nil, err
			}
			id := in.NotificationId.Int64()
			if _, err := svc.store.GetNotification(ctx, tenantID, id); err != nil {
				return nil, err
			}
			if err := svc.store.ResetNotification(ctx, id); err != nil {
				return nil, err
			}
			n, err := svc.store.GetNotification(ctx, tenantID, id)
			if err != nil {
				return nil, err
			}
			return &ResendNotificationResponse{Notification: notificationDTO(*n)}, nil
		})

	// ------------------------------------------------------------ workers
	registerTyped[ListWorkersRequest, ListWorkersResponse](srv, "ListWorkers", openapi.AuthUser, "Lists the workers that are online and their load.",
		func(ctx context.Context, req *openapi.Request, in *ListWorkersRequest) (*ListWorkersResponse, error) {
			if _, _, err := scope(req); err != nil {
				return nil, err
			}
			workers, err := svc.store.OnlineWorkers(ctx, db.Now()-workerOfflineAfter.Milliseconds())
			if err != nil {
				return nil, err
			}
			out := make([]WorkerInfo, 0, len(workers))
			for _, w := range workers {
				out = append(out, WorkerInfo{
					WorkerId: w.ID, CapabilityClass: w.CapabilityClass, GpuSpec: w.GPUSpec,
					Concurrency: w.Concurrency, Running: w.Running, Status: w.Status, Version: w.Version,
					StartedAt: db.Time(w.StartedAt), LastHeartbeatAt: db.Time(w.HeartbeatAt),
				})
			}
			return &ListWorkersResponse{WorkerList: out, Total: len(out)}, nil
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

// workerOfflineAfter is how long a worker may skip a heartbeat before it
// counts as offline (DESIGN-PLATFORM.md 7.6).
const workerOfflineAfter = 30 * time.Second

// includeLog reports whether the caller asked for the ffmpeg log tail.
func includeLog(req *openapi.Request) bool {
	v := strings.ToLower(strings.TrimSpace(req.String("IncludeFfmpegLog")))
	return v == "true" || v == "1"
}

// quotaParam reads the optional MaxConcurrency parameter: nil when it was
// not sent (keep the current value).
func quotaParam(req *openapi.Request) (*int, error) {
	if !req.Has("MaxConcurrency") {
		return nil, nil
	}
	v, err := req.Int64("MaxConcurrency")
	if err != nil {
		return nil, err
	}
	q := int(v)
	return &q, nil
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

func nonNilJobs(jobs []*Job) []*Job {
	if jobs == nil {
		return []*Job{}
	}
	return jobs
}

// namedConfig is a template name with its stored configuration JSON.
type namedConfig struct {
	Name   string
	config string
}

// transcodeParams are the fields of a transcode template request.
type transcodeParams struct {
	Name        string
	Container   ffmpeg.Container
	Video       ffmpeg.Video
	Audio       ffmpeg.Audio
	TransConfig *ffmpeg.TransConfig
	MuxConfig   *ffmpeg.MuxConfig
	Watermarks  []ffmpeg.Watermark
}

func transcodeConfig(in transcodeParams, requireName bool) (namedConfig, error) {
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

// snapshotParams are the fields of a snapshot template request.
type snapshotParams struct {
	Name           string
	SnapshotConfig ffmpeg.SnapshotTemplate
	Type           string
	Count          int
	Interval       float64
	Time           float64
	StartTime      float64
	EndTime        float64
	Width          int
	Height         int
	Format         string
	Rows           int
	Cols           int
}

func snapshotConfig(req *openapi.Request, in snapshotParams, requireName bool) (namedConfig, error) {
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

// watermarkParams are the fields of a watermark template request.
type watermarkParams struct {
	Name            string
	WatermarkConfig ffmpeg.Watermark
}

func watermarkConfig(req *openapi.Request, in watermarkParams, requireName bool) (namedConfig, error) {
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

// The template DTOs decode the stored configuration into the contract type,
// so a response carries exactly the fields the configuration had.

func transcodeTemplateDTO(t *Template) TranscodeTemplate {
	var out TranscodeTemplate
	_ = json.Unmarshal([]byte(t.Config), &out.TranscodeTemplate)
	out.TranscodeTemplateId = strconv.FormatInt(t.ID, 10)
	out.Name, out.Status, out.CreateTime, out.UpdateTime = t.Name, t.Status, t.CreatedAt, t.UpdatedAt
	return out
}

func transcodeTemplateList(items []Template) []TranscodeTemplate {
	out := make([]TranscodeTemplate, 0, len(items))
	for i := range items {
		out = append(out, transcodeTemplateDTO(&items[i]))
	}
	return out
}

func snapshotTemplateDTO(t *Template) SnapshotTemplate {
	var out SnapshotTemplate
	_ = json.Unmarshal([]byte(t.Config), &out.SnapshotTemplate)
	out.SnapshotTemplateId = strconv.FormatInt(t.ID, 10)
	out.Name, out.Status, out.CreateTime, out.UpdateTime = t.Name, t.Status, t.CreatedAt, t.UpdatedAt
	return out
}

func snapshotTemplateList(items []Template) []SnapshotTemplate {
	out := make([]SnapshotTemplate, 0, len(items))
	for i := range items {
		out = append(out, snapshotTemplateDTO(&items[i]))
	}
	return out
}

func watermarkTemplateDTO(t *Template) WatermarkTemplate {
	var out WatermarkTemplate
	_ = json.Unmarshal([]byte(t.Config), &out.Watermark)
	out.WatermarkTemplateId = strconv.FormatInt(t.ID, 10)
	out.Name, out.Status, out.CreateTime, out.UpdateTime = t.Name, t.Status, t.CreatedAt, t.UpdatedAt
	return out
}

func watermarkTemplateList(items []Template) []WatermarkTemplate {
	out := make([]WatermarkTemplate, 0, len(items))
	for i := range items {
		out = append(out, watermarkTemplateDTO(&items[i]))
	}
	return out
}

func pipelineDTO(p *Pipeline) PipelineInfo {
	notify := p.NotifyConfig
	if notify.Secret != "" {
		notify.Secret = "******"
	}
	return PipelineInfo{
		PipelineId: strconv.FormatInt(p.ID, 10), Name: p.Name, State: p.State,
		NotifyConfig: notify, CapabilityClass: p.CapabilityClass, MaxConcurrency: p.MaxConcurrency,
		CreateTime: p.CreatedAt, UpdateTime: p.UpdatedAt,
	}
}

func pipelineList(items []Pipeline) []PipelineInfo {
	out := make([]PipelineInfo, 0, len(items))
	for i := range items {
		out = append(out, pipelineDTO(&items[i]))
	}
	return out
}

func notificationDTO(n Notification) NotificationInfo {
	info := NotificationInfo{
		NotificationId: strconv.FormatInt(n.ID, 10), JobId: n.JobID, EventType: n.EventType, Url: n.URL,
		Status: n.Status, Attempts: n.Attempts, LastError: n.LastError, CreateTime: n.CreatedAt, UpdateTime: n.UpdatedAt,
	}
	if n.NextRetryAt > 0 {
		t := db.Time(n.NextRetryAt)
		info.NextRetryTime = &t
	}
	return info
}

func notificationList(items []Notification) []NotificationInfo {
	out := make([]NotificationInfo, 0, len(items))
	for _, n := range items {
		out = append(out, notificationDTO(n))
	}
	return out
}

func workflowDTO(w *Workflow) MediaWorkflow {
	return MediaWorkflow{
		MediaWorkflowId: strconv.FormatInt(w.ID, 10), Name: w.Name, Topology: w.Topology,
		State: w.State, CreateTime: w.CreatedAt, UpdateTime: w.UpdatedAt,
	}
}

func workflowList(items []Workflow) []MediaWorkflow {
	out := make([]MediaWorkflow, 0, len(items))
	for i := range items {
		out = append(out, workflowDTO(&items[i]))
	}
	return out
}
