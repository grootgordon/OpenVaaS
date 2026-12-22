package mps

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/hlsutil"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
	"github.com/grootgordon/OpenVaaS/pkg/webhook"
)

const (
	demoAK = "openvaas-demo"
	demoSK = "openvaas-demo-secret"
	rootAK = "openvaas-root"
	rootSK = "openvaas-root-secret"
)

// testStoreConfig returns the object store used by the integration tests:
// a real S3 endpoint (OPENVAAS_TEST_S3_ENDPOINT), the in-process S3 protocol
// fake (OPENVAAS_TEST_S3=1) or the local filesystem.
func testStoreConfig(t *testing.T, dir string) storage.StoreConfig {
	t.Helper()
	return testenv.StoreConfig(t, filepath.Join(dir, "objects"))
}

func testLogger() *slog.Logger {
	level := slog.LevelError
	if os.Getenv("OPENVAAS_TEST_VERBOSE") != "" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

type testEnv struct {
	srv    *Server
	ts     *httptest.Server
	client *openapi.Client
	root   *openapi.Client
	store  storage.Store
	bucket string
	tenant int64
	// s3 is the S3 compatible backend behind the store, nil for the
	// filesystem backend. Tests that register tenant owned buckets need it.
	s3 *storage.S3Config
	// fakeS3 is true for the in-process S3 protocol fake, which accepts
	// any credentials.
	fakeS3 bool
}

// testMasterKey is a 32 byte key for the secret box used by the tests.
const testMasterKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func newTestMPS(t *testing.T) *testEnv { return newTunedMPS(t, nil) }

// newTunedMPS is newTestMPS with a hook to adjust the configuration
// (rate limits, audit, ...) before the server starts.
func newTunedMPS(t *testing.T, tune func(*Config)) *testEnv {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.Database = testenv.Database(t, filepath.Join(dir, "mps.db"))
	storeCfg := testStoreConfig(t, dir)
	cfg.Storage.Stores["local"] = storeCfg
	cfg.Security.MasterKey = testMasterKey
	env := &testEnv{bucket: "mps-1001", tenant: 1001}
	if storeCfg.Type == "s3" {
		s3 := storeCfg.S3Config
		env.s3 = &s3
		env.fakeS3 = testenv.RealS3Config() == nil
		// Tenants may register own buckets on the test endpoint.
		cfg.Storage.EndpointAllowlist = []EndpointPolicy{{
			Endpoint: s3.Endpoint, Region: s3.Region, UseSSL: s3.UseSSL,
			PathStyle: s3.PathStyle == nil || *s3.PathStyle,
		}}
	}
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Worker.Concurrency = 2
	cfg.Worker.PollInterval = 100 * time.Millisecond
	cfg.Callback.Interval = 100 * time.Millisecond
	if tune != nil {
		tune(&cfg)
	}
	srv, err := New(cfg, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv.StartBackground(context.Background())
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		srv.Close()
	})
	env.srv, env.ts = srv, ts
	env.client = openapi.NewClient(ts.URL, demoAK, demoSK, APIVersion)
	env.root = openapi.NewClient(ts.URL, rootAK, rootSK, APIVersion)
	env.store = srv.stores.Default()
	return env
}

// uploadSample generates a short test video and stores it as input/sample.mp4.
func (e *testEnv) uploadSample(t *testing.T, key string) {
	t.Helper()
	dir := t.TempDir()
	sample := filepath.Join(dir, "sample.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=15:duration=4",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", sample)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate sample: %v: %s", err, out)
	}
	f, err := os.Open(sample)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	if _, err := e.store.Put(context.Background(), e.bucket, key, f, st.Size(), storage.PutOptions{}); err != nil {
		t.Fatalf("upload sample: %v", err)
	}
}

func (e *testEnv) do(t *testing.T, c *openapi.Client, action string, params map[string]any) map[string]any {
	t.Helper()
	out, err := c.Do(context.Background(), action, params)
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return out
}

func (e *testEnv) doErr(t *testing.T, c *openapi.Client, action string, params map[string]any) error {
	t.Helper()
	_, err := c.Do(context.Background(), action, params)
	if err == nil {
		t.Fatalf("%s: expected an error", action)
	}
	return err
}

func (e *testEnv) waitJob(t *testing.T, c *openapi.Client, jobID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		out := e.do(t, c, "QueryJob", map[string]any{"JobId": jobID})
		job := out["Job"].(map[string]any)
		switch job["State"] {
		case StateSuccess:
			return job
		case StateFail, StateCanceled:
			t.Fatalf("job %s ended in %v: %v %v", jobID, job["State"], job["Code"], job["Message"])
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish in time", jobID)
	return nil
}

func (e *testEnv) object(t *testing.T, key string) []byte {
	t.Helper()
	rc, _, err := e.store.Get(context.Background(), e.bucket, key, storage.GetOptions{})
	if err != nil {
		t.Fatalf("get object %s: %v", key, err)
	}
	defer rc.Close()
	b, _ := io.ReadAll(rc)
	return b
}

func (e *testEnv) exists(key string) bool {
	_, err := e.store.Head(context.Background(), e.bucket, key)
	return err == nil
}

func (e *testEnv) addTranscodeTemplate(t *testing.T, name string, tpl ffmpeg.TranscodeTemplate) int64 {
	t.Helper()
	params := map[string]any{"Name": name, "Container": tpl.Container, "Video": tpl.Video, "Audio": tpl.Audio}
	if tpl.TransConfig != nil {
		params["TransConfig"] = tpl.TransConfig
	}
	if tpl.MuxConfig != nil {
		params["MuxConfig"] = tpl.MuxConfig
	}
	if len(tpl.Watermarks) > 0 {
		params["Watermarks"] = tpl.Watermarks
	}
	out := e.do(t, e.client, "AddTranscodeTemplate", params)
	id := out["TranscodeTemplate"].(map[string]any)["TranscodeTemplateId"].(string)
	var v int64
	if _, err := fmtSscan(id, &v); err != nil {
		t.Fatalf("bad template id %q: %v", id, err)
	}
	return v
}

func fmtSscan(s string, v *int64) (int, error) {
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, os.ErrInvalid
		}
		n = n*10 + int64(c-'0')
	}
	*v = n
	return 1, nil
}

func hlsTemplate(w, h int, bitrate string) ffmpeg.TranscodeTemplate {
	return ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "hls"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: w, Height: h, Bitrate: bitrate, Fps: "15", Gop: "15", Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "64", SampleRate: "44100", Channels: "2"},
		MuxConfig: &ffmpeg.MuxConfig{SegmentDuration: "2"},
	}
}

func TestTranscodeMultiVariantHLSAndMP4(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")

	tpl240 := e.addTranscodeTemplate(t, "hls-240p", hlsTemplate(320, 240, "300"))
	tpl144 := e.addTranscodeTemplate(t, "hls-144p", hlsTemplate(160, 120, "150"))
	mp4 := e.addTranscodeTemplate(t, "mp4-240p", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Bitrate: "300", Fps: "15", Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "64"},
	})

	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input":          map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"OutputLocation": "out",
		"Outputs": []map[string]any{
			{"OutputObject": "sample.m3u8", "TemplateId": tpl240},
			{"OutputObject": "sample.m3u8", "TemplateId": tpl144},
			{"OutputObject": "sample.mp4", "TemplateId": mp4, "UserData": `{"def":"SD"}`},
		},
	})
	jobs := out["JobList"].([]any)
	if len(jobs) != 1 {
		t.Fatalf("expected 1 job, got %d", len(jobs))
	}
	jobID := jobs[0].(map[string]any)["JobId"].(string)
	job := e.waitJob(t, e.client, jobID)
	if job["Percent"].(float64) != 100 {
		t.Errorf("Percent = %v", job["Percent"])
	}
	outputs := job["Outputs"].([]any)
	if len(outputs) != 3 {
		t.Fatalf("expected 3 outputs, got %d", len(outputs))
	}
	for i, raw := range outputs {
		o := raw.(map[string]any)
		if o["State"] != StateSuccess {
			t.Errorf("output %d state = %v (%v %v)", i, o["State"], o["Code"], o["Message"])
		}
		if o["Size"].(float64) <= 0 || o["Duration"].(float64) <= 0 || o["Bitrate"].(float64) <= 0 {
			t.Errorf("output %d has no size/duration/bitrate: %v", i, o)
		}
	}

	// Master playlist with two variants.
	master := e.object(t, "out/sample.m3u8")
	variants, err := hlsutil.ParseMaster(master)
	if err != nil || len(variants) != 2 {
		t.Fatalf("master playlist: %v variants=%d\n%s", err, len(variants), master)
	}
	for _, v := range variants {
		if !e.exists("out/" + v.URI) {
			t.Errorf("variant playlist out/%s is missing", v.URI)
		}
		if v.Bandwidth < 100000 {
			t.Errorf("variant %s has an implausible bandwidth %d", v.URI, v.Bandwidth)
		}
	}
	if !e.exists("out/sample_t" + itoa(tpl240) + "/00000.ts") {
		t.Errorf("segment for 240p variant is missing")
	}
	if !e.exists("out/sample.mp4") {
		t.Errorf("mp4 output is missing")
	}
	if outputs[0].(map[string]any)["MasterObject"] != "out/sample.m3u8" {
		t.Errorf("MasterObject = %v", outputs[0].(map[string]any)["MasterObject"])
	}
	if outputs[2].(map[string]any)["UserData"] != `{"def":"SD"}` {
		t.Errorf("UserData not echoed: %v", outputs[2].(map[string]any)["UserData"])
	}
	if w := outputs[0].(map[string]any)["Width"].(float64); w != 320 {
		t.Errorf("240p variant width = %v", w)
	}

	// Output extension validation.
	e.doErr(t, e.client, "SubmitJobs", map[string]any{
		"Input":   map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs": []map[string]any{{"OutputObject": "wrong.mkv", "TemplateId": mp4}},
	})
	// Missing input object.
	err = e.doErr(t, e.client, "SubmitJobs", map[string]any{
		"Input":   map[string]any{"Bucket": e.bucket, "Object": "input/nope.mp4"},
		"Outputs": []map[string]any{{"OutputObject": "x.mp4", "TemplateId": mp4}},
	})
	if !openapi.IsCode(err, "InvalidInput.NotFound") {
		t.Errorf("expected InvalidInput.NotFound, got %v", err)
	}
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b)
}

func TestTranscodeWatermarkAndEncryption(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	tpl := hlsTemplate(320, 240, "300")
	tpl.Watermarks = []ffmpeg.Watermark{{Type: "Text", Content: "OpenVaaS", Position: "TopRight", Opacity: 0.8, FontSize: 20}}
	tplID := e.addTranscodeTemplate(t, "hls-wm-enc", tpl)

	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input": map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs": []map[string]any{{
			"OutputObject": "enc.m3u8", "TemplateId": tplID,
			"Encryption": map[string]any{"Type": "AES128", "Key": key, "KeyFile": "enc.key"},
		}},
	})
	jobID := out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	e.waitJob(t, e.client, jobID)

	playlist := string(e.object(t, "enc.m3u8"))
	if !strings.Contains(playlist, `#EXT-X-KEY:METHOD=AES-128,URI="enc.key"`) {
		t.Fatalf("playlist is not encrypted:\n%s", playlist)
	}
	if got := e.object(t, "enc.key"); string(got) != "0123456789abcdef" {
		t.Errorf("key file = %q", got)
	}
	if !e.exists("enc-00000.ts") {
		t.Errorf("encrypted segment is missing")
	}
}

func TestSnapshotSpriteMediaInfoAnalysis(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")

	// Normal snapshots.
	out := e.do(t, e.client, "SubmitSnapshotJob", map[string]any{
		"Input":          map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"SnapshotConfig": map[string]any{"OutputObject": "snap/cover.jpg", "Count": 3, "Width": 160, "Height": 120},
	})
	job := e.waitJob(t, e.client, out["Job"].(map[string]any)["JobId"].(string))
	snaps := job["Snapshots"].([]any)
	if len(snaps) != 3 {
		t.Fatalf("expected 3 snapshots, got %d", len(snaps))
	}
	for _, raw := range snaps {
		s := raw.(map[string]any)
		if !e.exists(s["Object"].(string)) {
			t.Errorf("snapshot %v missing", s["Object"])
		}
		if s["Width"].(float64) != 160 || s["Height"].(float64) != 120 {
			t.Errorf("snapshot size = %vx%v", s["Width"], s["Height"])
		}
	}

	// Sprite from a template.
	tplOut := e.do(t, e.client, "AddSnapshotTemplate", map[string]any{
		"Name": "sprite-2x2", "SnapshotConfig": map[string]any{"Type": "Sprite", "Rows": 2, "Cols": 2, "Width": 80, "Height": 60},
	})
	tplID := tplOut["SnapshotTemplate"].(map[string]any)["SnapshotTemplateId"].(string)
	out = e.do(t, e.client, "SubmitSnapshotJob", map[string]any{
		"Input":          map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"SnapshotConfig": map[string]any{"OutputObject": "snap/sprite.jpg", "TemplateId": tplID},
	})
	job = e.waitJob(t, e.client, out["Job"].(map[string]any)["JobId"].(string))
	sprite := job["Sprite"].(map[string]any)
	if sprite["Rows"].(float64) != 2 || sprite["Cols"].(float64) != 2 || len(sprite["Frames"].([]any)) != 4 {
		t.Fatalf("unexpected sprite: %v", sprite)
	}
	if !e.exists(sprite["Object"].(string)) {
		t.Errorf("sprite image missing")
	}

	// Media info.
	out = e.do(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
	})
	job = e.waitJob(t, e.client, out["Job"].(map[string]any)["JobId"].(string))
	mi := job["MediaInfo"].(map[string]any)
	format := mi["Format"].(map[string]any)
	if format["Duration"].(string) == "" || format["Duration"].(string) == "0.000" {
		t.Errorf("no duration in media info: %v", format)
	}
	streams := mi["Streams"].(map[string]any)
	if len(streams["VideoStreamList"].([]any)) != 1 || len(streams["AudioStreamList"].([]any)) != 1 {
		t.Errorf("unexpected streams: %v", streams)
	}
	v := streams["VideoStreamList"].([]any)[0].(map[string]any)
	if v["Width"] != "320" || v["Height"] != "240" || v["CodecName"] != "h264" {
		t.Errorf("unexpected video stream: %v", v)
	}

	// Analysis.
	out = e.do(t, e.client, "SubmitAnalysisJob", map[string]any{
		"Input":          map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"AnalysisConfig": map[string]any{"Scenes": true, "Silence": true, "Loudness": true},
	})
	job = e.waitJob(t, e.client, out["Job"].(map[string]any)["JobId"].(string))
	an := job["Analysis"].(map[string]any)
	if an["Duration"].(float64) <= 0 {
		t.Errorf("analysis has no duration: %v", an)
	}
	if loud, ok := an["Loudness"].(map[string]any); !ok || loud["IntegratedLUFS"].(float64) == 0 {
		t.Errorf("analysis has no loudness: %v", an["Loudness"])
	}
}

func TestIdempotencyCancelAndPipelinePause(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")
	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
	})
	params := map[string]any{
		"Input":           map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs":         []map[string]any{{"OutputObject": "idem.mp4", "TemplateId": tplID}},
		"ClientRequestId": "req-1",
	}
	first := e.do(t, e.client, "SubmitJobs", params)
	second := e.do(t, e.client, "SubmitJobs", params)
	id1 := first["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	id2 := second["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	if id1 != id2 {
		t.Fatalf("idempotency broken: %s != %s", id1, id2)
	}
	e.waitJob(t, e.client, id1)

	// Paused pipeline holds jobs; canceling a held job is immediate.
	pl := e.do(t, e.client, "AddPipeline", map[string]any{"Name": "paused", "State": "Paused"})
	pipelineID := pl["Pipeline"].(map[string]any)["PipelineId"].(string)
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input":      map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs":    []map[string]any{{"OutputObject": "held.mp4", "TemplateId": tplID}},
		"PipelineId": pipelineID,
	})
	heldID := out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	time.Sleep(500 * time.Millisecond)
	job := e.do(t, e.client, "QueryJob", map[string]any{"JobId": heldID})["Job"].(map[string]any)
	if job["State"] != StateSubmitted {
		t.Fatalf("job on paused pipeline should stay Submitted, got %v", job["State"])
	}
	canceled := e.do(t, e.client, "CancelJob", map[string]any{"JobId": heldID})
	if canceled["State"] != StateCanceled {
		t.Errorf("cancel state = %v", canceled["State"])
	}
	// A finished job cannot be canceled.
	err := e.doErr(t, e.client, "CancelJob", map[string]any{"JobId": id1})
	if !openapi.IsCode(err, "InvalidJob.State") {
		t.Errorf("expected InvalidJob.State, got %v", err)
	}
}

func TestTenantIsolation(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")
	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
	})
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input":   map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs": []map[string]any{{"OutputObject": "iso.mp4", "TemplateId": tplID}},
	})
	jobID := out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)

	// A second tenant created by root.
	created := e.do(t, e.root, "CreateUser", map[string]any{"UserName": "other"})
	user := created["User"].(map[string]any)
	ak := created["AccessKey"].(map[string]any)
	other := openapi.NewClient(e.ts.URL, ak["AccessKeyId"].(string), ak["AccessKeySecret"].(string), APIVersion)
	if user["UserId"].(float64) < 1002 {
		t.Errorf("unexpected user id %v", user["UserId"])
	}

	// It cannot see the first tenant's job or template.
	if err := e.doErr(t, other, "QueryJob", map[string]any{"JobId": jobID}); !openapi.IsCode(err, "InvalidJobId.NotFound") {
		t.Errorf("expected InvalidJobId.NotFound, got %v", err)
	}
	if err := e.doErr(t, other, "DeleteTranscodeTemplate", map[string]any{"TranscodeTemplateId": tplID}); !openapi.IsCode(err, "InvalidTemplateId.NotFound") {
		t.Errorf("expected InvalidTemplateId.NotFound, got %v", err)
	}
	// It cannot use the first tenant's bucket: the name does not exist in
	// its own namespace, and nothing reveals that it exists elsewhere.
	err := e.doErr(t, other, "SubmitJobs", map[string]any{
		"Input":   map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"Outputs": []map[string]any{{"OutputObject": "steal.mp4", "TemplateId": tplID}},
	})
	if !openapi.IsCode(err, "InvalidBucket.NotFound") {
		t.Errorf("expected InvalidBucket.NotFound, got %v", err)
	}
	// Regular tenants cannot act for another tenant.
	if err := e.doErr(t, other, "QueryJob", map[string]any{"JobId": jobID, "TenantId": 1001}); !openapi.IsCode(err, "InvalidJobId.NotFound") {
		t.Errorf("TenantId must be ignored for regular users, got %v", err)
	}
	// Non-root cannot create users.
	if err := e.doErr(t, other, "CreateUser", map[string]any{"UserName": "x"}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("expected Forbidden for CreateUser, got %v", err)
	}
	// Regular tenants cannot create platform buckets, and no bucket was
	// created for the new tenant automatically.
	if err := e.doErr(t, other, "CreateBucket", map[string]any{"Bucket": "other-bucket"}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("expected Forbidden for CreateBucket, got %v", err)
	}
	if buckets := e.do(t, other, "ListBuckets", nil)["BucketList"].([]any); len(buckets) != 0 {
		t.Errorf("a new tenant must start without buckets: %v", buckets)
	}

	// The service account may act on behalf of a tenant.
	svc := e.newServiceClient(t)
	job := e.do(t, svc, "QueryJob", map[string]any{"JobId": jobID, "TenantId": 1001})["Job"].(map[string]any)
	if job["JobId"] != jobID {
		t.Errorf("service account delegation failed: %v", job)
	}
	if err := e.doErr(t, svc, "QueryJob", map[string]any{"JobId": jobID}); !openapi.IsCode(err, "MissingParameter") {
		t.Errorf("service account without TenantId must fail, got %v", err)
	}
}

func TestWebhookNotification(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")

	var mu sync.Mutex
	var payloads []EventEnvelope
	var sigOK bool
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ok := webhook.Verify("hook-secret", r.Header.Get(webhook.HeaderTimestamp), body, r.Header.Get(webhook.HeaderSignature), time.Now(), 5*time.Minute)
		var env EventEnvelope
		_ = json.Unmarshal(body, &env)
		mu.Lock()
		payloads = append(payloads, env)
		sigOK = ok
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer hook.Close()

	pl := e.do(t, e.client, "AddPipeline", map[string]any{
		"Name":  "with-webhook",
		"State": "Active",
		"NotifyConfig": map[string]any{
			"Type": "Webhook", "URL": hook.URL, "Secret": "hook-secret", "Events": []string{"MediaInfoComplete"},
		},
	})
	pipelineID := pl["Pipeline"].(map[string]any)["PipelineId"].(string)
	if pl["Pipeline"].(map[string]any)["NotifyConfig"].(map[string]any)["Secret"] != "******" {
		t.Errorf("webhook secret must be masked in responses")
	}
	out := e.do(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input":      map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"PipelineId": pipelineID,
	})
	jobID := out["Job"].(map[string]any)["JobId"].(string)
	e.waitJob(t, e.client, jobID)

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(payloads)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(payloads) != 1 {
		t.Fatalf("expected 1 callback, got %d", len(payloads))
	}
	if !sigOK {
		t.Errorf("callback signature verification failed")
	}
	ev := payloads[0].Events[0]
	if ev.EventType != EventMediaInfoComplete || ev.JobID != jobID || ev.State != StateSuccess || ev.MediaInfo == nil {
		t.Errorf("unexpected event: %+v", ev)
	}
}

func TestWorkflowExecution(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")
	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "64"},
	})

	wf := e.do(t, e.client, "AddMediaWorkflow", map[string]any{
		"Name": "transcode-then-inspect",
		"Topology": map[string]any{
			"Activities": map[string]any{
				"transcode": map[string]any{"Type": "Transcode", "Parameters": map[string]any{
					"Outputs": []map[string]any{{"OutputObject": "wf/${InputBaseNameNoExt}.mp4", "TemplateId": tplID}},
				}},
				"snapshot": map[string]any{"Type": "Snapshot", "Parameters": map[string]any{
					"SnapshotConfig": map[string]any{"OutputObject": "wf/${InputBaseNameNoExt}", "Count": 2},
				}},
				"info": map[string]any{"Type": "MediaInfo", "Parameters": map[string]any{}},
			},
			"Dependencies": map[string]any{
				"snapshot": []string{"transcode"},
				"info":     []string{"transcode"},
			},
		},
	})
	wfID := wf["MediaWorkflow"].(map[string]any)["MediaWorkflowId"].(string)
	if wf["MediaWorkflow"].(map[string]any)["State"] != WorkflowInactive {
		t.Errorf("new workflows must start inactive")
	}
	// Inactive workflows cannot run.
	if err := e.doErr(t, e.client, "SubmitMediaWorkflowJob", map[string]any{
		"MediaWorkflowId": wfID, "Input": map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
	}); !openapi.IsCode(err, "InvalidMediaWorkflow.State") {
		t.Errorf("expected InvalidMediaWorkflow.State, got %v", err)
	}
	e.do(t, e.client, "ActivateMediaWorkflow", map[string]any{"MediaWorkflowId": wfID})

	// A cyclic topology is rejected.
	e.doErr(t, e.client, "AddMediaWorkflow", map[string]any{
		"Name": "cyclic",
		"Topology": map[string]any{
			"Activities": map[string]any{
				"a": map[string]any{"Type": "MediaInfo"},
				"b": map[string]any{"Type": "MediaInfo"},
			},
			"Dependencies": map[string]any{"a": []string{"b"}, "b": []string{"a"}},
		},
	})

	out := e.do(t, e.client, "SubmitMediaWorkflowJob", map[string]any{
		"MediaWorkflowId": wfID, "Input": map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
	})
	runID := out["RunId"].(string)
	deadline := time.Now().Add(3 * time.Minute)
	var exec map[string]any
	for time.Now().Before(deadline) {
		res := e.do(t, e.client, "QueryMediaWorkflowJob", map[string]any{"RunIds": runID})
		exec = res["MediaWorkflowExecutionList"].([]any)[0].(map[string]any)
		if exec["State"] == StateSuccess || exec["State"] == StateFail {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if exec["State"] != StateSuccess {
		t.Fatalf("workflow state = %v: %v", exec["State"], exec["Activities"])
	}
	acts := exec["Activities"].(map[string]any)
	for _, id := range []string{"transcode", "snapshot", "info"} {
		if acts[id].(map[string]any)["State"] != StateSuccess {
			t.Errorf("activity %s = %v", id, acts[id])
		}
	}
	if !e.exists("wf/sample.mp4") || !e.exists("wf/sample-00001.jpg") || !e.exists("wf/sample-00002.jpg") {
		t.Errorf("workflow outputs are missing")
	}
}

func TestConsoleJobViews(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")
	otherKey := e.do(t, e.root, "CreateUser", map[string]any{"UserName": "second"})["AccessKey"].(map[string]any)
	other := openapi.NewClient(e.ts.URL, otherKey["AccessKeyId"].(string), otherKey["AccessKeySecret"].(string), APIVersion)
	pipeline := e.do(t, e.client, "AddPipeline", map[string]any{"Name": "pending", "State": "Paused"})["Pipeline"].(map[string]any)
	now := time.Now()
	e.do(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input":      map[string]any{"Bucket": e.bucket, "Object": "input/sample.mp4"},
		"PipelineId": pipeline["PipelineId"],
	})
	for _, tc := range []struct {
		params map[string]any
		want   float64
	}{
		{map[string]any{"PipelineId": pipeline["PipelineId"], "StartTime": now.Add(-time.Minute).Format(time.RFC3339)}, 1},
		{map[string]any{"PipelineId": 999999}, 0},
		{map[string]any{"EndTime": now.Add(-time.Minute).Format(time.RFC3339)}, 0},
		{map[string]any{"StartTime": now.Add(time.Minute).Format(time.RFC3339)}, 0},
	} {
		if got := e.do(t, e.client, "ListJobs", tc.params)["Total"]; got != tc.want {
			t.Errorf("ListJobs(%v): got %v want %v", tc.params, got, tc.want)
		}
	}
	if err := e.doErr(t, e.client, "ListJobs", map[string]any{"StartTime": "invalid"}); err == nil {
		t.Fatal("invalid time accepted")
	}
	for _, action := range []string{"ListAllJobs", "ListStorageEndpoints"} {
		if err := e.doErr(t, other, action, nil); !openapi.IsCode(err, "Forbidden") {
			t.Fatalf("unprivileged %s: %v", action, err)
		}
	}
	if got := e.do(t, e.root, "ListAllJobs", nil)["Total"]; got != float64(1) {
		t.Errorf("global total: %v", got)
	}
	if got := e.do(t, other, "ListJobs", nil)["Total"]; got != float64(0) {
		t.Errorf("unexpected second user jobs: %v", got)
	}
	for _, client := range []*openapi.Client{e.client, other} {
		stats := e.do(t, client, "GetJobStatistics", map[string]any{"TimeZone": "Asia/Shanghai"})
		days := stats["Daily"].([]any)
		want := float64(0)
		if client == e.client {
			want = 1
		}
		if len(days) != 7 || days[6].(map[string]any)["Total"] != want {
			t.Fatalf("daily totals: %v", days)
		}
		count, _ := stats["States"].(map[string]any)["Submitted"].(float64)
		if count != want {
			t.Fatalf("unexpected state counts: %v", stats)
		}
	}
}
