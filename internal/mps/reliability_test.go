package mps

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// TestWorkerDrainsOnShutdown: canceling the worker stops it from claiming
// new jobs and lets the ones in flight finish (DESIGN-PLATFORM.md 7.6).
func TestWorkerDrainsOnShutdown(t *testing.T) {
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	e := newTunedMPS(t, func(c *Config) {
		c.Worker.Concurrency = 1
		c.Worker.LeaseDuration = 500 * time.Millisecond
		c.FFmpeg.Binary = fakeFFmpeg(t, "sleep 2\nexec \""+real+"\" \"$@\"")
	})
	e.uploadSample(t, "input/sample.mp4")
	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "64"},
	})
	submit := func(name string) string {
		out := e.do(t, e.client, "SubmitJobs", map[string]any{
			"Input":   map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
			"Outputs": []map[string]any{{"OutputObject": name, "TemplateId": tplID}},
		})
		return out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	}
	first, second := submit("out/first.mp4"), submit("out/second.mp4")
	waitFor(t, "the first job to start", func() bool { return e.jobState(t, first)["State"] == StateTranscoding })

	// Drain: this returns only when the job in flight has finished.
	e.srv.StopBackground()

	if s := e.jobState(t, first)["State"]; s != StateSuccess {
		t.Errorf("the job in flight ended in %v, want Success", s)
	}
	if s := e.jobState(t, second)["State"]; s != StateSubmitted {
		t.Errorf("a draining worker claimed a new job: %v", s)
	}
	workers, err := e.srv.store.OnlineWorkers(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 1 || workers[0].Status != WorkerDrained {
		t.Errorf("registry after the drain = %+v", workers)
	}
}

// TestWorkerAbort: Abort stops the jobs in flight and hands them back.
func TestWorkerAbort(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) {
		c.Worker.Concurrency = 1
		c.FFmpeg.Binary = fakeFFmpeg(t, "exec sleep 30")
	})
	e.uploadSample(t, "input/sample.mp4")
	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
	})
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input":   map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs": []map[string]any{{"OutputObject": "out/abort.mp4", "TemplateId": tplID}},
	})
	jobID := out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	waitFor(t, "the job to start", func() bool { return e.jobState(t, jobID)["State"] == StateTranscoding })

	e.srv.Worker().Abort()
	e.srv.StopBackground()
	if s := e.jobState(t, jobID)["State"]; s != StateSubmitted {
		t.Errorf("aborted job state = %v, want Submitted", s)
	}
}

// flakyStore fails the first downloads and uploads.
type flakyStore struct {
	storage.Store
	getFailures atomic.Int32
	putFailures atomic.Int32
}

func (f *flakyStore) Get(ctx context.Context, bucket, key string, opts storage.GetOptions) (io.ReadCloser, storage.ObjectInfo, error) {
	if f.getFailures.Add(-1) >= 0 {
		return nil, storage.ObjectInfo{}, errors.New("connection reset by peer")
	}
	return f.Store.Get(ctx, bucket, key, opts)
}

func (f *flakyStore) Put(ctx context.Context, bucket, key string, r io.Reader, size int64, opts storage.PutOptions) (storage.ObjectInfo, error) {
	if f.putFailures.Add(-1) >= 0 {
		return storage.ObjectInfo{}, errors.New("connection reset by peer")
	}
	return f.Store.Put(ctx, bucket, key, r, size, opts)
}

// TestDownloadAndUploadRetry: transient storage errors are retried
// (DESIGN-PLATFORM.md 9.1).
func TestDownloadAndUploadRetry(t *testing.T) {
	// No job level retry: only the retries around each transfer can save
	// the job.
	e := newTunedMPS(t, func(c *Config) { c.Worker.MaxAttempts = 1 })
	flaky := &flakyStore{Store: e.srv.stores.Default()}
	flaky.getFailures.Store(2)
	flaky.putFailures.Store(1)
	reg, err := storage.NewRegistry(map[string]storage.Store{"local": flaky}, "local")
	if err != nil {
		t.Fatal(err)
	}
	e.srv.svc.stores = reg
	e.srv.worker.stores = reg

	e.uploadSample(t, "input/sample.mp4")
	// Media information: two failed downloads, then success.
	info := e.submitMediaInfo(t, "input/sample.mp4", nil)
	e.waitJob(t, e.client, info)

	// Transcode: one more failed download and a failed upload.
	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "64"},
	})
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input":   map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs": []map[string]any{{"OutputObject": "out/retry.mp4", "TemplateId": tplID}},
	})
	e.waitJob(t, e.client, out["JobList"].([]any)[0].(map[string]any)["JobId"].(string))
	if !e.exists("out/retry.mp4") {
		t.Error("the output was not uploaded")
	}
}

func TestDiskSpaceCheck(t *testing.T) {
	dir := t.TempDir()
	if err := checkDiskSpace(dir, 1<<20); err != nil {
		t.Errorf("a small object must fit: %v", err)
	}
	if err := checkDiskSpace(dir, 0); err != nil {
		t.Errorf("an object of unknown size is not checked: %v", err)
	}
	err := checkDiskSpace(dir, 1<<60)
	if !errors.Is(err, errInsufficientStorage) {
		t.Fatalf("a huge object = %v, want insufficient storage", err)
	}
	if code := failureCode(JobTypeTranscode, err); code != "InsufficientStorage" {
		t.Errorf("failure code = %s", code)
	}
}

// TestStaleWorkDirIsRemoved: what a crashed worker left behind is gone
// when it starts again.
func TestStaleWorkDirIsRemoved(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "worker-1", "old-job", "in")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "source.mp4"), []byte("half a file"), 0o644); err != nil {
		t.Fatal(err)
	}
	newTunedMPS(t, func(c *Config) { c.FFmpeg.WorkDir = dir })
	waitFor(t, "the stale work dir to be removed", func() bool {
		_, err := os.Stat(filepath.Join(dir, "worker-1", "old-job"))
		return os.IsNotExist(err)
	})
}

// TestBadSourceIsNotRetried: a broken source fails on the first attempt
// with InvalidInput instead of being retried (DESIGN-PLATFORM.md 9.1).
func TestBadSourceIsNotRetried(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) { c.Worker.MaxAttempts = 3 })
	e.putObject(t, e.bucket, "input/broken.mp4", "this is not a video")

	for _, action := range []string{"SubmitAnalysisJob", "SubmitMediaInfoJob"} {
		out := e.do(t, e.client, action, map[string]any{
			"Input": map[string]any{"Bucket": e.bucket, "Object": "input/broken.mp4"},
		})
		jobID := out["Job"].(map[string]any)["JobId"].(string)
		job := e.waitTerminal(t, jobID)
		if job["State"] != StateFail || job["Code"] != "InvalidInput" {
			t.Errorf("%s: state %v, code %v; want Fail / InvalidInput", action, job["State"], job["Code"])
		}
		if attempts, _ := job["Attempts"].(float64); attempts != 1 {
			t.Errorf("%s: attempts = %v, want 1", action, job["Attempts"])
		}
	}
}
