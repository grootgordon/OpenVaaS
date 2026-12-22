package vod

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// MPSVersion is the MPS OpenAPI version VOD talks to.
const MPSVersion = "2014-06-18"

// MPSConfig configures the connection to the MPS service. VOD authenticates
// with a trusted service account and acts on behalf of its tenants by
// passing TenantId on every call.
type MPSConfig struct {
	Endpoint        string `yaml:"endpoint"`
	AccessKeyID     string `yaml:"access_key_id"`
	AccessKeySecret string `yaml:"access_key_secret"`
	// CallbackURL is where MPS posts job completion events (a VOD endpoint).
	CallbackURL    string        `yaml:"callback_url"`
	CallbackSecret string        `yaml:"callback_secret"`
	Timeout        time.Duration `yaml:"timeout"`
}

// Wire types of the MPS API (the subset VOD uses).
type mpsOutput struct {
	OutputObject  string  `json:"OutputObject"`
	VariantObject string  `json:"VariantObject"`
	MasterObject  string  `json:"MasterObject"`
	State         string  `json:"State"`
	Size          int64   `json:"Size"`
	Duration      float64 `json:"Duration"`
	Bitrate       int64   `json:"Bitrate"`
	Width         int     `json:"Width"`
	Height        int     `json:"Height"`
	Fps           float64 `json:"Fps"`
	Format        string  `json:"Format"`
	VideoCodec    string  `json:"VideoCodec"`
	AudioCodec    string  `json:"AudioCodec"`
	AudioBitrate  int64   `json:"AudioBitrate"`
	UserData      string  `json:"UserData"`
	Code          string  `json:"Code"`
	Message       string  `json:"Message"`
}

type mpsSnapshot struct {
	ID     int     `json:"Id"`
	Object string  `json:"Object"`
	Time   float64 `json:"Time"`
	Width  int     `json:"Width"`
	Height int     `json:"Height"`
	Size   int64   `json:"Size"`
}

type mpsSpriteFrame struct {
	ID   int     `json:"Id"`
	Time float64 `json:"Time"`
	X    int     `json:"X"`
	Y    int     `json:"Y"`
}

type mpsSprite struct {
	Object     string           `json:"Object"`
	Width      int              `json:"Width"`
	Height     int              `json:"Height"`
	Rows       int              `json:"Rows"`
	Cols       int              `json:"Cols"`
	Count      int              `json:"Count"`
	Interval   float64          `json:"Interval"`
	CellWidth  int              `json:"CellWidth"`
	CellHeight int              `json:"CellHeight"`
	Frames     []mpsSpriteFrame `json:"Frames"`
}

type mpsJob struct {
	JobID    string `json:"JobId"`
	UserID   int64  `json:"UserId"`
	JobType  string `json:"JobType"`
	State    string `json:"State"`
	Code     string `json:"Code"`
	Message  string `json:"Message"`
	UserData string `json:"UserData"`
	Input    struct {
		Bucket string `json:"Bucket"`
		Object string `json:"Object"`
	} `json:"Input"`
	Outputs   []mpsOutput       `json:"Outputs"`
	Snapshots []mpsSnapshot     `json:"Snapshots"`
	Sprite    *mpsSprite        `json:"Sprite"`
	MediaInfo *ffmpeg.MediaInfo `json:"MediaInfo"`
	Analysis  json.RawMessage   `json:"Analysis"`
}

// MPSClient is the typed client VOD uses to drive MPS.
type MPSClient struct {
	api    *openapi.Client
	logger *slog.Logger
}

func NewMPSClient(cfg MPSConfig, logger *slog.Logger) *MPSClient {
	c := openapi.NewClient(cfg.Endpoint, cfg.AccessKeyID, cfg.AccessKeySecret, MPSVersion)
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	c.HTTP = &http.Client{Timeout: timeout}
	c.UserAgent = "openvod/1.0"
	return &MPSClient{api: c, logger: logger}
}

func (m *MPSClient) call(ctx context.Context, action string, params map[string]any, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	if err := m.api.DoInto(ctx, action, params, out); err != nil {
		var e *openapi.Error
		if errors.As(err, &e) {
			status := e.HTTPStatus
			if status == 0 {
				status = http.StatusBadGateway
			}
			return openapi.NewError(e.Code, status, "mps: %s", e.Message)
		}
		return openapi.ServiceUnavailable("mps: %v", err)
	}
	return nil
}

// CreateBucket registers a bucket for a tenant in MPS.
func (m *MPSClient) CreateBucket(ctx context.Context, tenantID int64, bucket, store string) error {
	return m.call(ctx, "CreateBucket", map[string]any{"TenantId": tenantID, "Bucket": bucket, "Store": store}, nil)
}

// EnsurePipeline returns the id of the tenant's callback pipeline, creating
// it when it does not exist yet.
func (m *MPSClient) EnsurePipeline(ctx context.Context, tenantID int64, name, url, secret string, events []string) (int64, error) {
	var created struct {
		Pipeline struct {
			PipelineID string `json:"PipelineId"`
		} `json:"Pipeline"`
	}
	err := m.call(ctx, "AddPipeline", map[string]any{
		"TenantId": tenantID, "Name": name, "State": "Active",
		"NotifyConfig": map[string]any{"Type": "Webhook", "URL": url, "Secret": secret, "Events": events},
	}, &created)
	if err == nil {
		var id int64
		if _, e := fmt.Sscan(created.Pipeline.PipelineID, &id); e != nil || id == 0 {
			return 0, openapi.InternalError("mps: invalid pipeline id %q", created.Pipeline.PipelineID)
		}
		return id, nil
	}
	if !openapi.IsCode(err, "EntityAlreadyExists.Pipeline") {
		return 0, err
	}
	var found struct {
		PipelineList []struct {
			PipelineID string `json:"PipelineId"`
		} `json:"PipelineList"`
	}
	if err := m.call(ctx, "SearchPipeline", map[string]any{"TenantId": tenantID, "Name": name}, &found); err != nil {
		return 0, err
	}
	for _, p := range found.PipelineList {
		var id int64
		if _, e := fmt.Sscan(p.PipelineID, &id); e == nil && id != 0 {
			return id, nil
		}
	}
	return 0, openapi.InternalError("mps: pipeline %q was not found after a conflict", name)
}

// AddTranscodeTemplate mirrors a VOD template into MPS.
func (m *MPSClient) AddTranscodeTemplate(ctx context.Context, tenantID int64, name string, tpl ffmpeg.TranscodeTemplate) (int64, error) {
	var out struct {
		TranscodeTemplate struct {
			TranscodeTemplateID string `json:"TranscodeTemplateId"`
		} `json:"TranscodeTemplate"`
	}
	err := m.call(ctx, "AddTranscodeTemplate", map[string]any{
		"TenantId": tenantID, "Name": name, "Container": tpl.Container, "Video": tpl.Video, "Audio": tpl.Audio,
		"TransConfig": tpl.TransConfig, "MuxConfig": tpl.MuxConfig,
	}, &out)
	if err != nil {
		return 0, err
	}
	var id int64
	if _, e := fmt.Sscan(out.TranscodeTemplate.TranscodeTemplateID, &id); e != nil || id == 0 {
		return 0, openapi.InternalError("mps: invalid template id %q", out.TranscodeTemplate.TranscodeTemplateID)
	}
	return id, nil
}

func (m *MPSClient) UpdateTranscodeTemplate(ctx context.Context, tenantID, id int64, name string, tpl ffmpeg.TranscodeTemplate) error {
	return m.call(ctx, "UpdateTranscodeTemplate", map[string]any{
		"TenantId": tenantID, "TranscodeTemplateId": id, "Name": name, "Container": tpl.Container,
		"Video": tpl.Video, "Audio": tpl.Audio, "TransConfig": tpl.TransConfig, "MuxConfig": tpl.MuxConfig,
	}, nil)
}

func (m *MPSClient) DeleteTranscodeTemplate(ctx context.Context, tenantID, id int64) error {
	return m.call(ctx, "DeleteTranscodeTemplate", map[string]any{"TenantId": tenantID, "TranscodeTemplateId": id}, nil)
}

// SubmitTranscode submits a transcode job and returns its id.
func (m *MPSClient) SubmitTranscode(ctx context.Context, tenantID int64, bucket, object string, outputs []map[string]any, pipelineID int64, userData string) (string, error) {
	var out struct {
		JobList []struct {
			JobID string `json:"JobId"`
		} `json:"JobList"`
	}
	err := m.call(ctx, "SubmitJobs", map[string]any{
		"TenantId":     tenantID,
		"Input":        map[string]any{"Bucket": bucket, "Object": object},
		"Outputs":      outputs,
		"OutputBucket": bucket,
		"PipelineId":   pipelineID,
		"UserData":     userData,
	}, &out)
	if err != nil {
		return "", err
	}
	if len(out.JobList) == 0 {
		return "", openapi.InternalError("mps: SubmitJobs returned no job")
	}
	return out.JobList[0].JobID, nil
}

// SubmitMediaInfo submits a probe job.
func (m *MPSClient) SubmitMediaInfo(ctx context.Context, tenantID int64, bucket, object string, pipelineID int64, userData string) (string, error) {
	var out struct {
		Job struct {
			JobID string `json:"JobId"`
		} `json:"Job"`
	}
	err := m.call(ctx, "SubmitMediaInfoJob", map[string]any{
		"TenantId": tenantID, "Input": map[string]any{"Bucket": bucket, "Object": object},
		"PipelineId": pipelineID, "UserData": userData,
	}, &out)
	if err != nil {
		return "", err
	}
	return out.Job.JobID, nil
}

// SubmitSnapshot submits a snapshot or sprite job.
func (m *MPSClient) SubmitSnapshot(ctx context.Context, tenantID int64, bucket, object string, cfg map[string]any, pipelineID int64, userData string) (string, error) {
	var out struct {
		Job struct {
			JobID string `json:"JobId"`
		} `json:"Job"`
	}
	err := m.call(ctx, "SubmitSnapshotJob", map[string]any{
		"TenantId": tenantID, "Input": map[string]any{"Bucket": bucket, "Object": object},
		"SnapshotConfig": cfg, "OutputBucket": bucket, "PipelineId": pipelineID, "UserData": userData,
	}, &out)
	if err != nil {
		return "", err
	}
	return out.Job.JobID, nil
}

// QueryJobs returns the jobs with the given ids (missing ids are skipped).
func (m *MPSClient) QueryJobs(ctx context.Context, tenantID int64, jobIDs []string) ([]mpsJob, error) {
	if len(jobIDs) == 0 {
		return nil, nil
	}
	var out struct {
		JobList []mpsJob `json:"JobList"`
	}
	if err := m.call(ctx, "QueryJobList", map[string]any{"TenantId": tenantID, "JobIds": jobIDs}, &out); err != nil {
		return nil, err
	}
	return out.JobList, nil
}

func (m *MPSClient) CancelJob(ctx context.Context, tenantID int64, jobID string) error {
	return m.call(ctx, "CancelJob", map[string]any{"TenantId": tenantID, "JobId": jobID}, nil)
}

// Ping verifies that MPS is reachable and the credentials work.
func (m *MPSClient) Ping(ctx context.Context) error {
	return m.call(ctx, "ListBuckets", map[string]any{"TenantId": 1}, nil)
}
