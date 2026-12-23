package vod

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
)

// MPS accepts the jobs, but the response never reaches VOD. Replay through
// the signed API must recover both IDs without creating more jobs.
func TestRecoverPostUploadRequests(t *testing.T) {
	e := newTestVOD(t)
	e.srv.StopBackground()
	ctx := context.Background()
	svc := e.srv.svc
	g := e.do(t, e.client, "CreateTranscodeTemplateGroup", map[string]any{"Name": "retry", "TranscodeTemplateList": fastGroupTemplates()})
	ticket := e.do(t, e.client, "CreateUploadVideo", map[string]any{"FileName": "lost.mp4", "TemplateGroupId": g["TranscodeTemplateGroupId"]})
	id := str(ticket["VideoId"])
	endpoint := svc.mps.api.Endpoint
	accepted := make(chan string, 2)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp, err := http.Post(endpoint+"/", r.Header.Get("Content-Type"), r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(503)
			return
		}
		defer resp.Body.Close()
		var result struct {
			Job     mpsJob   `json:"Job"`
			JobList []mpsJob `json:"JobList"`
		}
		if err = json.NewDecoder(resp.Body).Decode(&result); err != nil || resp.StatusCode != 200 {
			t.Errorf("forward: %d %v", resp.StatusCode, err)
		}
		if len(result.JobList) > 0 {
			result.Job = result.JobList[0]
		}
		if result.Job.JobID == "" {
			t.Error("missing job ID")
		}
		select {
		case accepted <- result.Job.JobID:
		default:
			t.Error("unexpected extra MPS submission")
		}
		w.WriteHeader(503)
		_, _ = io.WriteString(w, `{"Code":"Unavailable"}`)
	}))
	defer proxy.Close()
	svc.mps.api.Endpoint = proxy.URL
	e.uploadFile(t, "video", ticket, e.sample(t))
	svc.mps.api.Endpoint = endpoint
	if len(accepted) != 2 {
		t.Fatal("expected automatic probe and transcode")
	}
	probeID, taskID := <-accepted, <-accepted
	res, err := e.srv.db.ExecContext(ctx, `UPDATE vod_ingest_jobs SET next_attempt_at=0 WHERE video_id=? AND status='Pending' AND attempts=1`, id)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 2 {
		t.Fatalf("pending submissions: %d", n)
	}

	for range 2 {
		if err := svc.dispatchIngest(ctx, ""); err != nil {
			t.Fatal(err)
		}
	}
	tasks, count, err := e.srv.store.ListTranscodeTasks(ctx, 1001, id, 1, 5)
	if err != nil || count != 1 || tasks[0].MPSJobID != taskID {
		t.Fatal("replayed transcode changed job ID or duplicated the task", err)
	}
	var saved string
	if err := e.srv.db.QueryRowContext(ctx, `SELECT mps_job_id FROM vod_ingest_jobs WHERE video_id=? AND kind='mediainfo'`, id).Scan(&saved); err != nil || saved != probeID {
		t.Fatal("replayed probe changed job ID", err)
	}
	e.wait(t, "MPS processing", time.Minute, func() bool {
		jobs, err := svc.mps.ForUser(1001).QueryJobs(ctx, []string{probeID, taskID})
		return err == nil && len(jobs) == 2 && jobs[0].State == "Success" && jobs[1].State == "Success"
	})
	// Simulate loss of both callbacks and attempt two unrelated probe deliveries.
	for _, query := range []string{
		`UPDATE vod_ingest_jobs SET status='Submitted',updated_at=0 WHERE kind='mediainfo' AND video_id=?`,
		`UPDATE vod_transcode_tasks SET updated_at=0 WHERE video_id=?`,
		`UPDATE vod_videos SET media_info='',duration=0 WHERE video_id=?`,
	} {
		if _, err := e.srv.db.ExecContext(ctx, query, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, job := range []mpsJob{
		{UserID: 1001, JobID: "unrelated", State: "Success", MediaInfo: &ffmpeg.MediaInfo{}},
		{UserID: 2002, JobID: probeID, State: "Success", MediaInfo: &ffmpeg.MediaInfo{}},
	} {
		if err := svc.store.applyProbe(ctx, id, job); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := svc.GetVideo(ctx, 1001, id)
	if err != nil || v.Duration <= 0 || v.MediaInfo == nil {
		t.Fatal("signed reconciliation did not restore media info", err)
	}
	task, err := svc.store.GetTranscodeTask(ctx, 1001, tasks[0].TaskID)
	if err != nil || task.Status != TaskSuccess {
		t.Fatal("missing transcode result", err)
	}
}
