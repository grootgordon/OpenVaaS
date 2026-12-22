package mps

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
)

// TestWorkerHTTPMetrics: a dedicated worker process serves its own metrics
// and health (DESIGN-PLATFORM.md 9.4).
func TestWorkerHTTPMetrics(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.Database = testenv.Database(t, filepath.Join(dir, "mps.db"))
	cfg.Storage.Stores["local"] = testStoreConfig(t, dir)
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Worker.Listen = "127.0.0.1:0"
	cfg.Worker.HeartbeatInterval = 100 * time.Millisecond
	cfg.Bootstrap.Disabled = true
	srv, err := New(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv.StartWorkerOnly(ctx)
	defer func() {
		cancel()
		srv.Close()
	}()
	addr := srv.WorkerAddr()
	if addr == "" {
		t.Fatal("the worker http server is not listening")
	}

	resp, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"service":"mps-worker"`) || !strings.Contains(string(body), cfg.Worker.ID) {
		t.Errorf("healthz = %d %s", resp.StatusCode, body)
	}

	// The worker writes its first heartbeat right after it starts; the
	// gauges appear with it.
	var metrics []byte
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err = http.Get("http://" + addr + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		metrics, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.Contains(string(metrics), "openvaas_mps_worker_status") || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, want := range []string{"openvaas_mps_worker_running", "openvaas_mps_worker_concurrency", "openvaas_mps_worker_status"} {
		if !strings.Contains(string(metrics), want) {
			t.Errorf("worker metrics lack %s", want)
		}
	}

	// The worker serves no OpenAPI.
	resp, err = http.PostForm("http://"+addr+"/", map[string][]string{"Action": {"ListBuckets"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("the worker must not serve the OpenAPI: %d", resp.StatusCode)
	}
}

// TestJobPhaseMetrics: a finished job reports its phases, and the
// duration histogram has buckets for long jobs.
func TestJobPhaseMetrics(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")
	e.transcode(t, "input/sample.mp4", mediaTemplate(), "out/metrics.mp4")

	metrics := e.srv.metrics.Render()
	for _, phase := range []string{"download", "probe", "transcode", "upload"} {
		if !strings.Contains(metrics, `openvaas_mps_job_phase_seconds_count{phase="`+phase+`"`) {
			t.Errorf("no %s phase metric", phase)
		}
	}
	if !strings.Contains(metrics, `openvaas_mps_job_duration_seconds_bucket{type="Transcode",le="28800"}`) {
		t.Error("the job duration histogram must have buckets for long jobs")
	}
	if !strings.Contains(metrics, `openvaas_mps_jobs_total{outcome="success",type="Transcode"}`) {
		t.Error("no job outcome counter")
	}
}

// TestFFmpegLogTail: the tail of ffmpeg's output of the latest attempt can
// be fetched per job (DESIGN-PLATFORM.md 9.4).
func TestFFmpegLogTail(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) {
		c.FFmpeg.Binary = fakeFFmpeg(t, `echo "boom from the fake ffmpeg" >&2; exit 1`)
	})
	e.uploadSample(t, "input/sample.mp4")
	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
	})
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input":   map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs": []map[string]any{{"OutputObject": "out/fail.mp4", "TemplateId": tplID}},
	})
	jobID := out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	if job := e.waitTerminal(t, jobID); job["State"] != StateFail {
		t.Fatalf("job = %v", job["State"])
	}

	// Not returned unless asked for.
	if _, ok := e.jobState(t, jobID)["FfmpegLog"]; ok {
		t.Error("the ffmpeg log must not be returned by default")
	}
	withLog := e.do(t, e.client, "QueryJob", map[string]any{"JobId": jobID, "IncludeFfmpegLog": "true"})["Job"].(map[string]any)
	log, _ := withLog["FfmpegLog"].(string)
	if !strings.Contains(log, "boom from the fake ffmpeg") {
		t.Errorf("FfmpegLog = %q", log)
	}
	list := e.do(t, e.client, "QueryJobList", map[string]any{"JobIds": []string{jobID}, "IncludeFfmpegLog": "true"})["JobList"].([]any)
	if l, _ := list[0].(map[string]any)["FfmpegLog"].(string); !strings.Contains(l, "boom") {
		t.Errorf("QueryJobList FfmpegLog = %q", l)
	}
	// The work directory is gone.
	entries, _ := os.ReadDir(e.srv.cfg.FFmpeg.WorkDir)
	for _, entry := range entries {
		if entry.Name() == "worker-1" {
			sub, _ := os.ReadDir(filepath.Join(e.srv.cfg.FFmpeg.WorkDir, "worker-1"))
			if len(sub) != 0 {
				t.Errorf("work dir not cleaned: %v", sub)
			}
		}
	}
}

// TestListWorkers: online workers and their load are visible.
func TestListWorkers(t *testing.T) {
	e := newTestMPS(t)
	out := e.do(t, e.client, "ListWorkers", nil)
	list := out["WorkerList"].([]any)
	if len(list) != 1 {
		t.Fatalf("WorkerList = %v", list)
	}
	w := list[0].(map[string]any)
	if w["WorkerId"] != e.srv.cfg.Worker.ID || w["CapabilityClass"] != DefaultCapabilityClass ||
		w["Status"] != WorkerNormal || w["Concurrency"] != float64(e.srv.cfg.Worker.Concurrency) {
		t.Errorf("worker = %v", w)
	}
	if w["LastHeartbeatAt"] == nil || w["StartedAt"] == nil {
		t.Errorf("worker without timestamps: %v", w)
	}
}
