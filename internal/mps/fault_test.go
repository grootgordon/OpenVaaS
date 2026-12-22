//go:build unix

package mps

import (
	"context"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/config"
	"github.com/grootgordon/OpenVaaS/pkg/contract"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// startWorkerProcess starts a real openmps-worker process against the
// control plane's database and queue, in its own process group so that it
// can be killed together with its ffmpeg children.
func startWorkerProcess(t *testing.T, bin string, cfg Config, id, ffmpegBinary string) *exec.Cmd {
	t.Helper()
	wcfg := cfg
	wcfg.Server.Listen = "127.0.0.1:0"
	wcfg.Worker.Enabled = true
	wcfg.Worker.ID = id
	wcfg.Worker.HeartbeatInterval = 500 * time.Millisecond
	wcfg.Worker.Listen = "" // no HTTP port in tests
	wcfg.FFmpeg.Binary = ffmpegBinary
	wcfg.Bootstrap.Disabled = true
	path := filepath.Join(t.TempDir(), "worker.yaml")
	if err := config.Save(path, wcfg); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-config", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	return cmd
}

// TestWorkerKilledMidTranscode (D2): a worker process is killed with
// SIGKILL in the middle of a transcode. The lease expires, the reaper puts
// the job back, the dispatcher queues it again, a second worker finishes
// it and the completion callback goes out.
func TestWorkerKilledMidTranscode(t *testing.T) {
	requireRedis(t)
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	root, err := contract.ModuleRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "openmps-worker")
	build := exec.Command("go", "build", "-o", bin, "./cmd/openmps-worker")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build worker: %v: %s", err, out)
	}

	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.Database = testenv.Database(t, filepath.Join(dir, "mps.db"))
	cfg.Storage.Stores["local"] = storage.StoreConfig{Type: "fs", Root: filepath.Join(dir, "objects")}
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Worker.Enabled = false
	cfg.Worker.LeaseDuration = 2 * time.Second
	cfg.Callback.Interval = 100 * time.Millisecond
	cfg.Dispatch.Mode = DispatchModeQueue
	cfg.Dispatch.Redis.Addr = testenv.RedisAddr()
	cfg.Dispatch.Redis.Password = testenv.RedisPassword()
	cfg.Dispatch.QueuePrefix = "openvaas:test:kill:" + filepath.Base(dir) + ":"
	cfg.Dispatch.Interval = 50 * time.Millisecond
	srv, err := New(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv.StartBackground(ctx)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		cancel()
		ts.Close()
		srv.Close()
	})
	e := &testEnv{
		srv: srv, ts: ts,
		client: openapi.NewClient(ts.URL, demoAK, demoSK, APIVersion),
		store:  srv.stores.Default(), bucket: "mps-1001", tenant: 1001,
	}
	e.uploadSample(t, "input/sample.mp4")
	rec := &callbackRecorder{}
	pipeID := e.notifyPipeline(t, "kill", rec)
	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "64"},
	})

	// Worker 1 runs a slow ffmpeg, so the job is certainly in flight.
	w1 := startWorkerProcess(t, bin, cfg, "w1", fakeFFmpeg(t, "sleep 30\nexec \""+real+"\" \"$@\""))
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input":      map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs":    []map[string]any{{"OutputObject": "out/kill.mp4", "TemplateId": tplID}},
		"PipelineId": pipeID,
	})
	jobID := out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	waitFor(t, "the first worker to start the job", func() bool { return e.jobState(t, jobID)["State"] == StateTranscoding })

	// SIGKILL: no drain, no cleanup, the lease is all that is left.
	if err := syscall.Kill(-w1.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = w1.Wait()

	// A second worker joins; the reaper and the dispatcher hand the job over.
	startWorkerProcess(t, bin, cfg, "w2", real)
	job := e.waitTerminal(t, jobID)
	if job["State"] != StateSuccess {
		t.Fatalf("job = %v %v %v", job["State"], job["Code"], job["Message"])
	}
	if attempts, _ := job["Attempts"].(float64); attempts != 2 {
		t.Errorf("attempts = %v, want 2", job["Attempts"])
	}
	if ev := rec.waitFor(t, jobID); ev["State"] != StateSuccess {
		t.Errorf("callback = %v", ev)
	}
}
