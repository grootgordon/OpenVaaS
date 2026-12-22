package mps

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/webhook"
)

// fakeFFmpeg writes an executable that stands in for ffmpeg.
func fakeFFmpeg(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// jobState returns the current API view of a job.
func (e *testEnv) jobState(t *testing.T, id string) map[string]any {
	t.Helper()
	out := e.do(t, e.client, "QueryJob", map[string]any{"JobId": id})
	return out["Job"].(map[string]any)
}

// waitTerminal polls QueryJob until the job reaches a terminal state.
func (e *testEnv) waitTerminal(t *testing.T, jobID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		job := e.jobState(t, jobID)
		switch job["State"] {
		case StateSuccess, StateFail, StateCanceled:
			return job
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish in time", jobID)
	return nil
}

// TestJobTimeout: a hung ffmpeg is stopped, the job fails with JobTimeout,
// the completion callback goes out and the worker's slot is free again
// (DESIGN-PLATFORM.md 9.1).
func TestJobTimeout(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) {
		c.Worker.Concurrency = 1
		c.Worker.JobTimeout = 1500 * time.Millisecond
		c.FFmpeg.Binary = fakeFFmpeg(t, "exec sleep 30")
	})
	e.uploadSample(t, "input/sample.mp4")

	// A pipeline that notifies a local receiver.
	var mu sync.Mutex
	var payloads []map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		payloads = append(payloads, payload)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer hook.Close()
	pipe := e.do(t, e.client, "AddPipeline", map[string]any{
		"Name":         "timeout",
		"NotifyConfig": map[string]any{"Type": "Webhook", "URL": hook.URL, "Secret": "s", "Events": []string{"TranscodeComplete"}},
	})["Pipeline"].(map[string]any)

	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "64"},
	})
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input":      map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs":    []map[string]any{{"OutputObject": "out/hung.mp4", "TemplateId": tplID}},
		"PipelineId": pipe["PipelineId"],
	})
	jobID := out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)

	// The only slot is taken by the hung job: a second job can only run
	// once the first one has timed out.
	second := e.do(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
	})["Job"].(map[string]any)["JobId"].(string)

	start := time.Now()
	job := e.waitTerminal(t, jobID)
	if job["State"] != StateFail || job["Code"] != "JobTimeout" {
		t.Fatalf("job = state %v, code %v; want Fail / JobTimeout", job["State"], job["Code"])
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("the timeout took %s", elapsed)
	}
	if secondJob := e.waitTerminal(t, second); secondJob["State"] != StateSuccess {
		t.Errorf("the slot was not released: second job %v", secondJob["State"])
	}

	// The callback went out with the terminal state.
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		n := len(payloads)
		var event map[string]any
		if n > 0 {
			event = payloads[0]["Events"].([]any)[0].(map[string]any)
		}
		mu.Unlock()
		if n > 0 {
			if event["JobId"] != jobID || event["State"] != StateFail {
				t.Errorf("callback event = %v", event)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no completion callback for the timed out job")
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = webhook.HeaderEvent // the receiver above does not verify the signature here
}

// TestPerOutputState: every output has its own state and progress, and a
// failure in the third output keeps the first two (DESIGN-PLATFORM.md 9.1).
func TestPerOutputState(t *testing.T) {
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	e := newTunedMPS(t, func(c *Config) {
		// The wrapper fails the output whose path contains "fail" and
		// hands everything else to the real ffmpeg.
		c.FFmpeg.Binary = fakeFFmpeg(t, `for a in "$@"; do case "$a" in *fail*) exit 1;; esac; done
exec "`+real+`" "$@"`)
	})
	e.uploadSample(t, "input/sample.mp4")
	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "64"},
	})
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input": map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs": []map[string]any{
			{"OutputObject": "out/a.mp4", "TemplateId": tplID},
			{"OutputObject": "out/b.mp4", "TemplateId": tplID},
			{"OutputObject": "out/fail.mp4", "TemplateId": tplID},
		},
	})
	jobID := out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	job := e.waitTerminal(t, jobID)

	if job["State"] != StateFail || job["Code"] != "TranscodeFail" {
		t.Fatalf("job = state %v, code %v; want Fail / TranscodeFail", job["State"], job["Code"])
	}
	outputs, _ := job["Outputs"].([]any)
	if len(outputs) != 3 {
		t.Fatalf("outputs = %v", job["Outputs"])
	}
	want := []string{StateSuccess, StateSuccess, StateFail}
	for i, o := range outputs {
		m := o.(map[string]any)
		if m["State"] != want[i] {
			t.Errorf("output %d state = %v, want %s", i, m["State"], want[i])
		}
		switch want[i] {
		case StateSuccess:
			if m["Percent"] != float64(100) {
				t.Errorf("output %d percent = %v", i, m["Percent"])
			}
			if size, _ := m["Size"].(float64); size <= 0 {
				t.Errorf("output %d size = %v", i, m["Size"])
			}
			if m["VariantObject"] == nil {
				t.Errorf("output %d has no VariantObject", i)
			}
		case StateFail:
			if size, _ := m["Size"].(float64); size != 0 {
				t.Errorf("a failed output must not report a size: %v", m["Size"])
			}
		}
	}
	// The finished outputs are really there.
	if !e.exists("out/a.mp4") || !e.exists("out/b.mp4") {
		t.Error("the completed outputs are missing from the bucket")
	}
	if e.exists("out/fail.mp4") {
		t.Error("the failed output must not exist")
	}
}
