package vod

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// ---------------------------------------------------------------- template groups

func normalizeContainer(c string) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "m3u8", "hls":
		return "hls"
	default:
		return strings.ToLower(strings.TrimSpace(c))
	}
}

func containerExt(format string) string {
	switch format {
	case "hls":
		return "m3u8"
	case "mkv":
		return "mkv"
	case "mov":
		return "mov"
	case "ts":
		return "ts"
	case "m4a":
		return "m4a"
	default:
		return format
	}
}

// toMPSTemplate converts a VOD group template into an MPS transcode template.
func toMPSTemplate(t GroupTemplate) (ffmpeg.TranscodeTemplate, error) {
	format := normalizeContainer(t.Container)
	tpl := ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: format}, Video: t.Video, Audio: t.Audio,
	}
	if format == "hls" {
		tpl.MuxConfig = &ffmpeg.MuxConfig{SegmentDuration: "10"}
		if t.MuxConfig != nil && t.MuxConfig.Segment.Duration != "" {
			tpl.MuxConfig.SegmentDuration = t.MuxConfig.Segment.Duration
		}
	}
	if err := tpl.Validate(); err != nil {
		return tpl, err
	}
	return tpl, nil
}

func (s *Service) validateGroupTemplates(ctx context.Context, tenantID int64, templates []GroupTemplate) error {
	if len(templates) == 0 {
		return openapi.MissingParameter("TranscodeTemplateList")
	}
	if len(templates) > 20 {
		return openapi.InvalidParameter("a template group accepts at most 20 templates")
	}
	seen := map[string]bool{}
	for i, t := range templates {
		if strings.TrimSpace(t.Definition) == "" {
			return openapi.InvalidParameter("TranscodeTemplateList.%d.Definition is required", i+1)
		}
		if seen[t.Definition] {
			return openapi.InvalidParameter("Definition %q is duplicated", t.Definition)
		}
		seen[t.Definition] = true
		if _, err := toMPSTemplate(t); err != nil {
			return openapi.InvalidParameter("TranscodeTemplateList.%d: %v", i+1, err)
		}
		if t.EncryptConfig != nil {
			if !strings.EqualFold(t.EncryptConfig.EncryptType, "HLS") {
				return openapi.InvalidParameter("TranscodeTemplateList.%d.EncryptConfig.EncryptType must be HLS", i+1)
			}
			if normalizeContainer(t.Container) != "hls" {
				return openapi.InvalidParameter("TranscodeTemplateList.%d: encryption requires an HLS container", i+1)
			}
		}
		for _, id := range t.WatermarkIDs {
			wid, err := strconv.ParseInt(id, 10, 64)
			if err != nil {
				return openapi.InvalidParameter("TranscodeTemplateList.%d.WatermarkIds contains an invalid id %q", i+1, id)
			}
			if _, err := s.store.GetWatermark(ctx, tenantID, wid); err != nil {
				return err
			}
		}
	}
	return nil
}

// syncGroup mirrors the group templates into MPS and fills MpsTemplateID.
func (s *Service) syncGroup(ctx context.Context, tenantID int64, g *TemplateGroup, old []GroupTemplate) error {
	mpsClient := s.mps.ForUser(tenantID)
	oldByDef := map[string]GroupTemplate{}
	for _, t := range old {
		oldByDef[t.Definition] = t
	}
	keep := map[int64]bool{}
	for i := range g.Templates {
		t := &g.Templates[i]
		tpl, err := toMPSTemplate(*t)
		if err != nil {
			return openapi.InvalidParameter("TranscodeTemplateList.%d: %v", i+1, err)
		}
		name := g.Name + "-" + t.Definition
		if prev, ok := oldByDef[t.Definition]; ok && prev.MpsTemplateID != 0 {
			if err := mpsClient.UpdateTranscodeTemplate(ctx, prev.MpsTemplateID, name, tpl); err != nil {
				if !openapi.IsCode(err, "InvalidTemplateId.NotFound") {
					return err
				}
			} else {
				t.MpsTemplateID = prev.MpsTemplateID
				keep[t.MpsTemplateID] = true
				continue
			}
		}
		id, err := mpsClient.AddTranscodeTemplate(ctx, name, tpl)
		if err != nil {
			return err
		}
		t.MpsTemplateID = id
		keep[id] = true
	}
	for _, t := range old {
		if t.MpsTemplateID != 0 && !keep[t.MpsTemplateID] {
			if err := mpsClient.DeleteTranscodeTemplate(ctx, t.MpsTemplateID); err != nil {
				s.logger.Warn("vod: failed to delete mirrored MPS template", "template_id", t.MpsTemplateID, "error", err)
			}
		}
	}
	return nil
}

func (s *Service) CreateTemplateGroup(ctx context.Context, tenantID int64, name string, templates []GroupTemplate, isDefault bool) (*TemplateGroup, error) {
	if strings.TrimSpace(name) == "" {
		return nil, openapi.MissingParameter("Name")
	}
	if err := s.validateGroupTemplates(ctx, tenantID, templates); err != nil {
		return nil, err
	}
	g := &TemplateGroup{TenantID: tenantID, Name: name, IsDefault: isDefault, Templates: templates}
	if err := s.syncGroup(ctx, tenantID, g, nil); err != nil {
		return nil, err
	}
	if err := s.store.CreateTemplateGroup(ctx, g); err != nil {
		return nil, err
	}
	if isDefault {
		if err := s.store.ClearDefaultTemplateGroups(ctx, tenantID, g.ID); err != nil {
			return nil, err
		}
	}
	return g, nil
}

func (s *Service) UpdateTemplateGroup(ctx context.Context, tenantID, id int64, name string, templates []GroupTemplate, isDefault *bool) (*TemplateGroup, error) {
	g, err := s.store.GetTemplateGroup(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if name != "" {
		g.Name = name
	}
	if isDefault != nil {
		g.IsDefault = *isDefault
	}
	if templates != nil {
		if err := s.validateGroupTemplates(ctx, tenantID, templates); err != nil {
			return nil, err
		}
		old := g.Templates
		g.Templates = templates
		if err := s.syncGroup(ctx, tenantID, g, old); err != nil {
			return nil, err
		}
	}
	if err := s.store.UpdateTemplateGroup(ctx, g); err != nil {
		return nil, err
	}
	if g.IsDefault {
		if err := s.store.ClearDefaultTemplateGroups(ctx, tenantID, g.ID); err != nil {
			return nil, err
		}
	}
	return g, nil
}

func (s *Service) DeleteTemplateGroup(ctx context.Context, tenantID, id int64) error {
	g, err := s.store.GetTemplateGroup(ctx, tenantID, id)
	if err != nil {
		return err
	}
	mpsClient := s.mps.ForUser(tenantID)
	for _, t := range g.Templates {
		if t.MpsTemplateID != 0 {
			if err := mpsClient.DeleteTranscodeTemplate(ctx, t.MpsTemplateID); err != nil {
				s.logger.Warn("vod: failed to delete mirrored MPS template", "template_id", t.MpsTemplateID, "error", err)
			}
		}
	}
	return s.store.DeleteTemplateGroup(ctx, tenantID, id)
}

// ensureDefaultTemplateGroup creates the built-in HLS ladder of a tenant.
func (s *Service) ensureDefaultTemplateGroup(ctx context.Context, tenantID int64) error {
	if existing, err := s.store.FindTemplateGroupByName(ctx, tenantID, "standard"); err != nil {
		return err
	} else if existing != nil {
		return nil
	}
	rendition := func(def string, w, h int, bitrate, audio string) GroupTemplate {
		return GroupTemplate{
			Definition: def, Container: "hls",
			Video: ffmpeg.Video{Codec: "H.264", Width: w, Height: h, Bitrate: bitrate, Fps: "25", Gop: "50", Preset: "medium", Profile: "main"},
			Audio: ffmpeg.Audio{Codec: "AAC", Bitrate: audio, SampleRate: "44100", Channels: "2"},
			MuxConfig: &MuxConfig{Segment: struct {
				Duration string `json:"Duration"`
			}{Duration: "10"}},
		}
	}
	templates := []GroupTemplate{
		rendition("LD", 640, 360, "600", "96"),
		rendition("SD", 1280, 720, "1500", "128"),
		rendition("HD", 1920, 1080, "3500", "192"),
	}
	_, err := s.CreateTemplateGroup(ctx, tenantID, "standard", templates, true)
	if openapi.IsCode(err, "EntityAlreadyExists.MediaWorkflow") {
		return nil
	}
	return err
}

// ---------------------------------------------------------------- watermarks

func (s *Service) AddWatermark(ctx context.Context, tenantID int64, name string, cfg ffmpeg.Watermark) (*Watermark, error) {
	if strings.TrimSpace(name) == "" {
		return nil, openapi.MissingParameter("Name")
	}
	cfg.TemplateID = 0
	if err := validateWatermark(cfg); err != nil {
		return nil, err
	}
	w := &Watermark{TenantID: tenantID, Name: name, Config: cfg}
	if err := s.store.CreateWatermark(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

func validateWatermark(cfg ffmpeg.Watermark) error {
	switch strings.ToLower(cfg.Type) {
	case "text":
		if cfg.Content == "" {
			return openapi.MissingParameter("WatermarkConfig.Content")
		}
	case "image":
		if cfg.Content == "" {
			return openapi.MissingParameter("WatermarkConfig.Content")
		}
	default:
		return openapi.InvalidParameter("WatermarkConfig.Type must be Text or Image")
	}
	if cfg.Opacity < 0 || cfg.Opacity > 1 {
		return openapi.InvalidParameter("WatermarkConfig.Opacity must be between 0 and 1")
	}
	return nil
}

func (s *Service) UpdateWatermark(ctx context.Context, tenantID, id int64, name string, cfg *ffmpeg.Watermark) (*Watermark, error) {
	w, err := s.store.GetWatermark(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if name != "" {
		w.Name = name
	}
	if cfg != nil {
		cfg.TemplateID = 0
		if err := validateWatermark(*cfg); err != nil {
			return nil, err
		}
		w.Config = *cfg
	}
	if err := s.store.UpdateWatermark(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

// ---------------------------------------------------------------- transcode

// TranscodeOptions carries the per-job overrides of SubmitTranscodeJobs.
type TranscodeOptions struct {
	UserData     string
	Priority     int
	ForceEncrypt bool
	WatermarkIDs []int64
}

// SubmitTranscode starts transcoding a video with a template group.
func (s *Service) SubmitTranscode(ctx context.Context, tenantID int64, videoID string, groupID int64, opts TranscodeOptions) (*TranscodeTask, error) {
	v, err := s.store.GetVideo(ctx, tenantID, videoID)
	if err != nil {
		return nil, err
	}
	if v.Status == StatusUploading || v.SourceKey == "" {
		return nil, openapi.Conflict("InvalidVideo.Status", "video %q has not finished uploading", videoID)
	}
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	group, err := s.store.GetTemplateGroup(ctx, tenantID, groupID)
	if err != nil {
		return nil, err
	}
	if err := s.checkTranscodeQuota(ctx, st, v.Duration); err != nil {
		return nil, err
	}

	hlsCount := 0
	for _, t := range group.Templates {
		if normalizeContainer(t.Container) == "hls" {
			hlsCount++
		}
	}
	master := hlsCount > 1
	taskID := idgen.Hex(16)
	outputs := make([]map[string]any, 0, len(group.Templates))
	expected := make([]ExpectedStream, 0, len(group.Templates))
	for _, t := range group.Templates {
		format := normalizeContainer(t.Container)
		ext := containerExt(format)
		objectKey := fmt.Sprintf("video/%s/%s.%s", videoID, t.Definition, ext)
		variant, masterKey, expectedKey := "", "", objectKey
		if format == "hls" && master {
			objectKey = fmt.Sprintf("video/%s/hls.m3u8", videoID)
			masterKey = objectKey
			variant = t.Definition
			expectedKey = fmt.Sprintf("video/%s/hls_%s/index.m3u8", videoID, t.Definition)
		}
		outUserData, _ := json.Marshal(map[string]any{"vod": map[string]string{
			"kind": "transcode", "taskId": taskID, "videoId": videoID, "definition": t.Definition,
		}})
		out := map[string]any{"OutputObject": objectKey, "TemplateId": t.MpsTemplateID, "UserData": string(outUserData)}
		if variant != "" {
			out["Variant"] = variant
		}
		var wms []ffmpeg.Watermark
		for _, id := range t.WatermarkIDs {
			wid, err := strconv.ParseInt(id, 10, 64)
			if err != nil {
				continue
			}
			w, err := s.store.GetWatermark(ctx, tenantID, wid)
			if err != nil {
				return nil, err
			}
			wms = append(wms, w.Config)
		}
		for _, wid := range opts.WatermarkIDs {
			w, err := s.store.GetWatermark(ctx, tenantID, wid)
			if err != nil {
				return nil, err
			}
			wms = append(wms, w.Config)
		}
		if len(wms) > 0 {
			out["Watermarks"] = wms
		}
		encrypt := false
		wantEncrypt := opts.ForceEncrypt || (t.EncryptConfig != nil && strings.EqualFold(t.EncryptConfig.EncryptType, "HLS"))
		if wantEncrypt && format != "hls" {
			return nil, openapi.InvalidParameter("encryption requires HLS renditions; template %q is %s", t.Definition, t.Container)
		}
		if wantEncrypt {
			key := make([]byte, 16)
			if _, err := rand.Read(key); err != nil {
				return nil, openapi.InternalError("failed to generate content key: %v", err)
			}
			out["Encryption"] = map[string]any{"Type": "AES128", "Key": base64.StdEncoding.EncodeToString(key), "KeyFile": "enc.key"}
			encrypt = true
		}
		outputs = append(outputs, out)
		expected = append(expected, ExpectedStream{
			Definition: t.Definition, Format: format, ObjectKey: expectedKey, MasterKey: masterKey, Encrypt: encrypt,
		})
	}
	taskUserData, _ := json.Marshal(map[string]any{"vod": map[string]string{"kind": "transcode", "taskId": taskID, "videoId": videoID}})

	jobID, err := s.mps.ForUser(tenantID).SubmitTranscode(ctx, v.Bucket, v.SourceKey, outputs, st.MPSPipelineID, string(taskUserData))
	if err != nil {
		return nil, err
	}
	task := &TranscodeTask{
		TaskID: taskID, VideoID: videoID, TenantID: tenantID, TemplateGroupID: groupID, MPSJobID: jobID,
		Status: TaskSubmitted, Streams: expected, UserData: opts.UserData,
	}
	if err := s.store.CreateTranscodeTask(ctx, task); err != nil {
		return nil, err
	}
	if v.Status == StatusNormal {
		if err := s.store.UpdateVideoStatus(ctx, tenantID, videoID, StatusTranscoding); err != nil {
			s.logger.Warn("vod: failed to update video status", "video_id", videoID, "error", err)
		}
	}
	return task, nil
}

// vodUserData is the correlation payload VOD puts into MPS UserData.
type vodUserData struct {
	VOD struct {
		Kind       string `json:"kind"`
		VideoID    string `json:"videoId"`
		TaskID     string `json:"taskId"`
		JobID      string `json:"jobId"`
		Definition string `json:"definition"`
	} `json:"vod"`
}

// ApplyMPSJob folds an MPS job result (from a callback or reconciliation)
// into the media asset. It is idempotent.
func (s *Service) ApplyMPSJob(ctx context.Context, job mpsJob) error {
	var ud vodUserData
	_ = json.Unmarshal([]byte(job.UserData), &ud)
	tenantID := job.UserID
	switch ud.VOD.Kind {
	case "mediainfo":
		if job.State != "Success" || job.MediaInfo == nil {
			return nil
		}
		return s.store.UpdateVideoMediaInfo(ctx, tenantID, ud.VOD.VideoID, job.MediaInfo, job.MediaInfo.DurationSeconds())
	case "transcode":
		return s.applyTranscodeResult(ctx, tenantID, job, ud)
	case "snapshot":
		return s.applySnapshotResult(ctx, tenantID, job, ud)
	}
	return nil
}

func terminalTask(status string) bool {
	return status == TaskSuccess || status == TaskFail || status == TaskCanceled
}

func (s *Service) applyTranscodeResult(ctx context.Context, tenantID int64, job mpsJob, ud vodUserData) error {
	task, err := s.store.GetTranscodeTaskByMPSJob(ctx, job.JobID)
	if err != nil {
		return err
	}
	if task == nil && ud.VOD.TaskID != "" {
		task, err = s.store.GetTranscodeTask(ctx, tenantID, ud.VOD.TaskID)
		if err != nil && !isNotFoundCode(err, "InvalidTaskId.NotFound") {
			return err
		}
	}
	if task == nil {
		s.logger.Warn("vod: received result for unknown transcode job", "job_id", job.JobID)
		return nil
	}
	if terminalTask(task.Status) {
		return nil
	}
	now := time.Now()
	videoID := task.VideoID
	switch job.State {
	case "Success":
		expected := map[string]ExpectedStream{}
		for _, e := range task.Streams {
			expected[e.Definition] = e
		}
		var streams []Stream
		var totalSeconds float64
		for i, o := range job.Outputs {
			if o.State != "Success" {
				continue
			}
			var oud vodUserData
			_ = json.Unmarshal([]byte(o.UserData), &oud)
			definition := oud.VOD.Definition
			if definition == "" && i < len(task.Streams) {
				definition = task.Streams[i].Definition
			}
			key := o.VariantObject
			if key == "" {
				key = o.OutputObject
			}
			exp := expected[definition]
			streams = append(streams, Stream{
				ID: idgen.Hex(16), VideoID: videoID, TenantID: tenantID, TaskID: task.TaskID, JobID: job.JobID,
				Definition: definition, Format: normalizeContainer(o.Format), Codec: o.VideoCodec,
				Width: o.Width, Height: o.Height, FPS: o.Fps, Bitrate: o.Bitrate, Duration: o.Duration, Size: o.Size,
				ObjectKey: key, MasterKey: o.MasterObject, Encrypt: exp.Encrypt, Status: TaskSuccess,
			})
			totalSeconds += o.Duration
		}
		if len(streams) == 0 {
			task.Status, task.ErrorCode, task.ErrorMessage = TaskFail, "TranscodeFail", "the job succeeded but produced no output"
			task.FinishedAt = &now
		} else {
			if err := s.store.ReplaceStreams(ctx, tenantID, videoID, streams); err != nil {
				return err
			}
			task.Status, task.FinishedAt = TaskSuccess, &now
			if err := s.store.AddTranscodeSeconds(ctx, tenantID, totalSeconds); err != nil {
				s.logger.Warn("vod: failed to record transcode usage", "task_id", task.TaskID, "error", err)
			}
		}
	case "Fail", "Canceled":
		task.Status = TaskFail
		if job.State == "Canceled" {
			task.Status = TaskCanceled
		}
		task.ErrorCode, task.ErrorMessage, task.FinishedAt = job.Code, job.Message, &now
	default:
		task.Status = TaskProcessing
	}
	if err := s.store.UpdateTranscodeTask(ctx, task); err != nil {
		return err
	}
	if terminalTask(task.Status) {
		s.settleVideoStatus(ctx, tenantID, videoID)
	}
	payload := map[string]any{
		"VideoId": videoID, "TaskId": task.TaskID, "Status": strings.ToLower(task.Status),
		"ErrorCode": task.ErrorCode, "ErrorMessage": task.ErrorMessage,
	}
	if task.Status == TaskSuccess {
		streams, err := s.store.ListStreams(ctx, tenantID, videoID, true)
		if err == nil {
			infos := make([]map[string]any, 0, len(streams))
			for _, st := range streams {
				if st.TaskID != task.TaskID {
					continue
				}
				infos = append(infos, map[string]any{
					"StreamType": "video", "Definition": st.Definition, "Format": st.Format, "Width": st.Width,
					"Height": st.Height, "Bitrate": st.Bitrate, "Duration": st.Duration, "Size": st.Size,
					"Encrypt": boolInt(st.Encrypt), "FileURL": s.assetURL(ctx, tenantID, st.ObjectKey),
				})
			}
			payload["StreamInfos"] = infos
		}
	}
	s.emit(ctx, tenantID, EventTranscodeComplete, payload)
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// settleVideoStatus returns a video to Normal once no transcode task is active.
func (s *Service) settleVideoStatus(ctx context.Context, tenantID int64, videoID string) {
	tasks, _, err := s.store.ListTranscodeTasks(ctx, tenantID, videoID, 1, 100)
	if err != nil {
		return
	}
	for _, t := range tasks {
		if !terminalTask(t.Status) {
			return
		}
	}
	v, err := s.store.GetVideo(ctx, tenantID, videoID)
	if err != nil || v.Status != StatusTranscoding {
		return
	}
	if err := s.store.UpdateVideoStatus(ctx, tenantID, videoID, StatusNormal); err != nil {
		s.logger.Warn("vod: failed to update video status", "video_id", videoID, "error", err)
	}
}

// ---------------------------------------------------------------- snapshots

// SubmitSnapshotInput are the parameters of SubmitSnapshotJob.
type SubmitSnapshotInput struct {
	VideoID              string
	SnapshotType         string
	Count                int
	Interval             float64
	CoverSnapshot        bool
	NormalSnapshotConfig map[string]any
	SpriteSnapshotConfig map[string]any
}

func number(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	return 0
}

// SubmitSnapshot starts a snapshot or sprite job for a video.
func (s *Service) SubmitSnapshot(ctx context.Context, tenantID int64, in SubmitSnapshotInput) (*SnapshotJob, error) {
	v, err := s.store.GetVideo(ctx, tenantID, in.VideoID)
	if err != nil {
		return nil, err
	}
	if v.Status == StatusUploading || v.SourceKey == "" {
		return nil, openapi.Conflict("InvalidVideo.Status", "video %q has not finished uploading", in.VideoID)
	}
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	jobID := idgen.Hex(16)
	snapshotType := "Normal"
	if strings.EqualFold(in.SnapshotType, "Sprite") {
		snapshotType = "Sprite"
	}
	cfg := map[string]any{}
	var objectKey string
	if snapshotType == "Sprite" {
		objectKey = fmt.Sprintf("video/%s/snapshot/sprite-%s.jpg", v.VideoID, jobID)
		cfg["Type"] = "Sprite"
		cfg["OutputObject"] = objectKey
		sc := in.SpriteSnapshotConfig
		rows, cols := int(number(sc, "Rows")), int(number(sc, "Columns"))
		if rows == 0 {
			rows = int(number(sc, "rows"))
		}
		if cols == 0 {
			cols = int(number(sc, "cols"))
		}
		if rows <= 0 || cols <= 0 {
			return nil, openapi.InvalidParameter("SpriteSnapshotConfig.Rows and Columns are required")
		}
		if rows*cols > 100 {
			return nil, openapi.InvalidParameter("a sprite can contain at most 100 frames")
		}
		cfg["Rows"], cfg["Cols"] = rows, cols
		if w := int(number(sc, "CellWidth")); w > 0 {
			cfg["Width"] = w
		}
		if h := int(number(sc, "CellHeight")); h > 0 {
			cfg["Height"] = h
		}
		if iv := number(sc, "Interval"); iv > 0 {
			cfg["Interval"] = iv
		}
	} else {
		objectKey = fmt.Sprintf("video/%s/snapshot/%s", v.VideoID, jobID)
		cfg["Type"] = "Normal"
		cfg["OutputObject"] = objectKey
		nc := in.NormalSnapshotConfig
		count := in.Count
		if count == 0 {
			count = int(number(nc, "Count"))
		}
		interval := in.Interval
		if interval == 0 {
			interval = number(nc, "Interval")
		}
		switch {
		case count > 0:
			cfg["Count"] = count
		case interval > 0:
			cfg["Interval"] = interval
		case number(nc, "Time") > 0:
			cfg["Time"] = number(nc, "Time")
		default:
			cfg["Count"] = 1
		}
		if count > 1000 {
			return nil, openapi.InvalidParameter("at most 1000 snapshots per job")
		}
		for _, k := range []string{"Time", "StartTime", "EndTime", "Width", "Height"} {
			if v := number(nc, k); v > 0 {
				cfg[k] = v
			}
		}
	}
	userData, _ := json.Marshal(map[string]any{"vod": map[string]string{"kind": "snapshot", "jobId": jobID, "videoId": v.VideoID}})
	mpsJobID, err := s.mps.ForUser(tenantID).SubmitSnapshot(ctx, v.Bucket, v.SourceKey, cfg, st.MPSPipelineID, string(userData))
	if err != nil {
		return nil, err
	}
	record, _ := json.Marshal(map[string]any{"config": cfg, "coverSnapshot": in.CoverSnapshot})
	job := &SnapshotJob{
		JobID: jobID, VideoID: v.VideoID, TenantID: tenantID, SnapshotType: snapshotType, Config: string(record),
		MPSJobID: mpsJobID, Status: TaskSubmitted,
	}
	if err := s.store.CreateSnapshotJob(ctx, job); err != nil {
		return nil, err
	}
	return job, nil
}

func (s *Service) applySnapshotResult(ctx context.Context, tenantID int64, job mpsJob, ud vodUserData) error {
	snap, err := s.store.GetSnapshotJobByMPSJob(ctx, job.JobID)
	if err != nil {
		return err
	}
	if snap == nil && ud.VOD.JobID != "" {
		snap, err = s.store.GetSnapshotJob(ctx, tenantID, ud.VOD.JobID)
		if err != nil && !isNotFoundCode(err, "InvalidSnapshotJobId.NotFound") {
			return err
		}
	}
	if snap == nil {
		s.logger.Warn("vod: received result for unknown snapshot job", "job_id", job.JobID)
		return nil
	}
	if terminalTask(snap.Status) {
		return nil
	}
	var record struct {
		Config        map[string]any `json:"config"`
		CoverSnapshot bool           `json:"coverSnapshot"`
	}
	_ = json.Unmarshal([]byte(snap.Config), &record)

	payload := map[string]any{"VideoId": snap.VideoID, "JobId": snap.JobID, "SnapshotType": snap.SnapshotType}
	switch job.State {
	case "Success":
		snap.Status = TaskSuccess
		result := map[string]any{}
		if len(job.Snapshots) > 0 {
			list := make([]map[string]any, 0, len(job.Snapshots))
			for _, sn := range job.Snapshots {
				list = append(list, map[string]any{
					"Id": sn.ID, "Object": sn.Object, "Time": sn.Time, "Width": sn.Width, "Height": sn.Height,
					"Size": sn.Size, "URL": s.assetURL(ctx, tenantID, sn.Object),
				})
			}
			result["Snapshots"] = list
			if record.CoverSnapshot {
				if err := s.store.SetVideoCover(ctx, tenantID, snap.VideoID, job.Snapshots[0].Object); err != nil {
					s.logger.Warn("vod: failed to set cover", "video_id", snap.VideoID, "error", err)
				}
			}
		}
		if job.Sprite != nil {
			sp := job.Sprite
			result["Sprite"] = map[string]any{
				"Object": sp.Object, "URL": s.assetURL(ctx, tenantID, sp.Object), "Rows": sp.Rows, "Cols": sp.Cols,
				"Count": sp.Count, "Interval": sp.Interval, "CellWidth": sp.CellWidth, "CellHeight": sp.CellHeight,
				"Frames": sp.Frames,
			}
		}
		raw, _ := json.Marshal(result)
		snap.Result = string(raw)
		payload["Result"] = result
	case "Fail", "Canceled":
		snap.Status = TaskFail
		snap.ErrorMessage = job.Code + ": " + job.Message
		payload["ErrorMessage"] = snap.ErrorMessage
	default:
		snap.Status = TaskProcessing
	}
	if err := s.store.UpdateSnapshotJob(ctx, snap); err != nil {
		return err
	}
	if terminalTask(snap.Status) {
		payload["Status"] = strings.ToLower(snap.Status)
		s.emit(ctx, tenantID, EventSnapshotComplete, payload)
	}
	return nil
}

// Reconcile polls MPS for the jobs behind long-running tasks. It is the
// safety net for callbacks that were lost.
func (s *Service) Reconcile(ctx context.Context) error {
	tasks, err := s.store.ListActiveTranscodeTasks(ctx, 20*time.Second, 100)
	if err != nil {
		return err
	}
	byTenant := map[int64][]string{}
	for _, t := range tasks {
		byTenant[t.TenantID] = append(byTenant[t.TenantID], t.MPSJobID)
	}
	snaps, err := s.store.ListActiveSnapshotJobs(ctx, 20*time.Second, 100)
	if err != nil {
		return err
	}
	for _, sn := range snaps {
		byTenant[sn.TenantID] = append(byTenant[sn.TenantID], sn.MPSJobID)
	}
	for tenantID, ids := range byTenant {
		jobs, err := s.mps.ForUser(tenantID).QueryJobs(ctx, ids)
		if err != nil {
			s.logger.Warn("vod: reconciliation query failed", "tenant_id", tenantID, "error", err)
			continue
		}
		for _, job := range jobs {
			if err := s.ApplyMPSJob(ctx, job); err != nil {
				s.logger.Error("vod: failed to apply reconciled job", "job_id", job.JobID, "error", err)
			}
		}
	}
	return nil
}
