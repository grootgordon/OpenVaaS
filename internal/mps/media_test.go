package mps

import (
	"context"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// The regression set of DESIGN-PLATFORM.md 9.5 / D3: sources that are
// awkward to transcode are generated with ffmpeg, pushed through a real
// MPS job, and the outputs are checked with ffprobe.

// genSource runs ffmpeg to synthesize a source file.
func genSource(t *testing.T, name string, args ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	full := append([]string{"-y", "-hide_banner", "-loglevel", "error"}, args...)
	full = append(full, path)
	if out, err := exec.Command("ffmpeg", full...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v: %s", args, err, out)
	}
	return path
}

func (e *testEnv) uploadFile(t *testing.T, path, key string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	if _, err := e.store.Put(context.Background(), e.bucket, key, f, st.Size(), storage.PutOptions{}); err != nil {
		t.Fatalf("upload %s: %v", key, err)
	}
}

// download copies an object to a local file and returns its path.
func (e *testEnv) download(t *testing.T, key string) string {
	t.Helper()
	rc, _, err := e.store.Get(context.Background(), e.bucket, key, storage.GetOptions{})
	if err != nil {
		t.Fatalf("get %s: %v", key, err)
	}
	defer rc.Close()
	local := filepath.Join(t.TempDir(), filepath.Base(key))
	f, err := os.Create(local)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(f, rc); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return local
}

// probeFile probes a local file with ffprobe.
func (e *testEnv) probeFile(t *testing.T, path string) *ffmpeg.ProbeResult {
	t.Helper()
	pr, err := e.srv.worker.runner.Probe(context.Background(), path)
	if err != nil {
		t.Fatalf("probe %s: %v", path, err)
	}
	return pr
}

// probeObject downloads an object and probes it with ffprobe.
func (e *testEnv) probeObject(t *testing.T, key string) *ffmpeg.ProbeResult {
	t.Helper()
	return e.probeFile(t, e.download(t, key))
}

// combingRatio measures combing in a video: the mean difference between
// adjacent lines divided by the mean difference between lines two apart.
// Combed (interlaced) frames give a ratio above 1; deinterlaced or
// progressive frames give about 1 or less. A few frames spread over the
// file are sampled.
func combingRatio(t *testing.T, path string, width, height int) float64 {
	t.Helper()
	raw, err := exec.Command("ffmpeg", "-v", "error", "-i", path,
		"-vf", "select='not(mod(n,20))'", "-frames:v", "3", "-f", "rawvideo", "-pix_fmt", "gray", "-").Output()
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	size := width * height
	if len(raw) < size || size == 0 {
		t.Fatalf("no frames decoded from %s", path)
	}
	var d1, d2 float64
	for f := 0; f < len(raw)/size; f++ {
		frame := raw[f*size : (f+1)*size]
		for y := 0; y < height-2; y++ {
			a, b, c := frame[y*width:(y+1)*width], frame[(y+1)*width:(y+2)*width], frame[(y+2)*width:(y+3)*width]
			for x := 0; x < width; x++ {
				d1 += math.Abs(float64(a[x]) - float64(b[x]))
				d2 += math.Abs(float64(a[x]) - float64(c[x]))
			}
		}
	}
	if d2 == 0 {
		return 1
	}
	return d1 / d2
}

func (e *testEnv) objectText(t *testing.T, key string) string {
	t.Helper()
	rc, _, err := e.store.Get(context.Background(), e.bucket, key, storage.GetOptions{})
	if err != nil {
		t.Fatalf("get %s: %v", key, err)
	}
	defer rc.Close()
	b, _ := io.ReadAll(rc)
	return string(b)
}

// transcode runs one transcode job to completion and returns its result.
// Each output is the object key, or a map with OutputObject and Variant
// for several renditions of one HLS group.
func (e *testEnv) transcode(t *testing.T, inputKey string, tpl ffmpeg.TranscodeTemplate, outputs ...any) map[string]any {
	t.Helper()
	tplID := e.addTranscodeTemplate(t, "media-"+filepath.Base(inputKey)+"-"+ffmpeg.NewID(), tpl)
	outs := make([]map[string]any, 0, len(outputs))
	for _, o := range outputs {
		m := map[string]any{"TemplateId": tplID}
		switch v := o.(type) {
		case string:
			m["OutputObject"] = v
		case map[string]any:
			for k, val := range v {
				m[k] = val
			}
		}
		outs = append(outs, m)
	}
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input": map[string]any{"Bucket": e.bucket, "Object": inputKey}, "Outputs": outs,
	})
	job := e.waitTerminal(t, out["JobList"].([]any)[0].(map[string]any)["JobId"].(string))
	if job["State"] != StateSuccess {
		t.Fatalf("job failed: %v %v", job["Code"], job["Message"])
	}
	return job
}

func mediaTemplate() ffmpeg.TranscodeTemplate {
	return ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC"},
	}
}

func countStreams(pr *ffmpeg.ProbeResult, kind string) int {
	n := 0
	for _, s := range pr.Streams {
		if s.CodecType == kind {
			n++
		}
	}
	return n
}

func interlaced(pr *ffmpeg.ProbeResult) bool {
	v := pr.Video()
	if v == nil {
		return false
	}
	switch strings.ToLower(v.FieldOrder) {
	case "tt", "bb", "tb", "bt", "interleaved":
		return true
	}
	return false
}

func TestMediaInterlaced(t *testing.T) {
	e := newTestMPS(t)
	// testsrc2 moves, so the two fields of a frame differ and combing is
	// visible.
	e.uploadFile(t, genSource(t, "il.mp4",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=2",
		"-vf", "interlace", "-c:v", "libx264", "-x264-params", "interlaced=1", "-pix_fmt", "yuv420p"), "input/il.mp4")
	src := e.download(t, "input/il.mp4")
	if !interlaced(e.probeFile(t, src)) {
		t.Fatal("the source must be interlaced for this test")
	}
	if r := combingRatio(t, src, 320, 240); r < 1.1 {
		t.Fatalf("the source must show combing for this test (ratio %.2f)", r)
	}

	e.transcode(t, "input/il.mp4", mediaTemplate(), "out/il.mp4")
	out := e.download(t, "out/il.mp4")
	pr := e.probeFile(t, out)
	if interlaced(pr) {
		t.Errorf("the output is still interlaced (field_order %q)", pr.Video().FieldOrder)
	}
	if r := combingRatio(t, out, 320, 240); r > 0.9 {
		t.Errorf("the output still shows combing (ratio %.2f)", r)
	}
}

func TestMediaMultipleAudioTracks(t *testing.T) {
	e := newTestMPS(t)
	e.uploadFile(t, genSource(t, "dual.mp4",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=1",
		"-f", "lavfi", "-i", "sine=f=440:d=1", "-f", "lavfi", "-i", "sine=f=880:d=1",
		"-map", "0:v", "-map", "1:a", "-map", "2:a", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac"), "input/dual.mp4")
	if n := countStreams(e.probeObject(t, "input/dual.mp4"), "audio"); n != 2 {
		t.Fatalf("the source must have two audio tracks, has %d", n)
	}
	// Default: every track is kept.
	e.transcode(t, "input/dual.mp4", mediaTemplate(), "out/dual.mp4")
	if n := countStreams(e.probeObject(t, "out/dual.mp4"), "audio"); n != 2 {
		t.Errorf("output audio tracks = %d, want 2", n)
	}
	// The template can ask for the first track only.
	tpl := mediaTemplate()
	tpl.Audio.Tracks = "first"
	e.transcode(t, "input/dual.mp4", tpl, "out/dual-first.mp4")
	if n := countStreams(e.probeObject(t, "out/dual-first.mp4"), "audio"); n != 1 {
		t.Errorf("output audio tracks with Tracks=first = %d, want 1", n)
	}
}

func TestMediaHDR(t *testing.T) {
	e := newTestMPS(t)
	gen := func(name, transfer string) {
		e.uploadFile(t, genSource(t, name,
			"-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=1",
			"-vf", "format=yuv420p10le", "-c:v", "libx265", "-colorspace", "bt2020nc",
			"-color_primaries", "bt2020", "-color_trc", transfer, "-color_range", "tv"), "input/"+name)
	}
	gen("pq.mp4", "smpte2084")
	gen("hlg.mp4", "arib-std-b67")
	if v := e.probeObject(t, "input/pq.mp4").Video(); v.ColorTransfer != "smpte2084" || v.PixFmt != "yuv420p10le" {
		t.Fatalf("the source must be tagged PQ / 10 bit: %+v", v)
	}

	// SDR template: tone mapped to BT.709, 8 bit.
	e.transcode(t, "input/pq.mp4", mediaTemplate(), "out/pq-sdr.mp4")
	v := e.probeObject(t, "out/pq-sdr.mp4").Video()
	if v.PixFmt != "yuv420p" || v.ColorTransfer == "smpte2084" || v.ColorSpace == "bt2020nc" {
		t.Errorf("SDR output = %s %s %s", v.PixFmt, v.ColorTransfer, v.ColorSpace)
	}

	// HDR templates: the tags survive, 10 bit.
	hdr10 := mediaTemplate()
	hdr10.Video = ffmpeg.Video{Codec: "H.265", Preset: "ultrafast", HDR: "HDR10"}
	e.transcode(t, "input/pq.mp4", hdr10, "out/pq-hdr.mp4")
	v = e.probeObject(t, "out/pq-hdr.mp4").Video()
	if v.PixFmt != "yuv420p10le" || v.ColorTransfer != "smpte2084" || v.ColorSpace != "bt2020nc" || v.ColorPrimaries != "bt2020" {
		t.Errorf("HDR10 output = %s %s %s %s", v.PixFmt, v.ColorTransfer, v.ColorSpace, v.ColorPrimaries)
	}
	hlg := hdr10
	hlg.Video.HDR = "HLG"
	e.transcode(t, "input/hlg.mp4", hlg, "out/hlg-hdr.mp4")
	if v := e.probeObject(t, "out/hlg-hdr.mp4").Video(); v.ColorTransfer != "arib-std-b67" || v.PixFmt != "yuv420p10le" {
		t.Errorf("HLG output = %s %s", v.PixFmt, v.ColorTransfer)
	}
}

func TestMediaMasterPlaylistCodecs(t *testing.T) {
	e := newTestMPS(t)
	e.uploadSample(t, "input/sample.mp4")
	job := e.transcode(t, "input/sample.mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "hls"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC"},
	}, map[string]any{"OutputObject": "out/hls.m3u8", "Variant": "sd"}, map[string]any{"OutputObject": "out/hls.m3u8", "Variant": "hd"})
	outputs := job["Outputs"].([]any)
	if len(outputs) != 2 {
		t.Fatalf("outputs = %v", outputs)
	}
	for _, o := range outputs {
		if o.(map[string]any)["MasterObject"] != "out/hls.m3u8" {
			t.Errorf("output without master: %v", o)
		}
	}
	master := e.objectText(t, "out/hls.m3u8")
	if n := strings.Count(master, "#EXT-X-STREAM-INF"); n != 2 {
		t.Fatalf("master playlist has %d variants:\n%s", n, master)
	}
	if n := strings.Count(master, `CODECS="avc1.`); n != 2 {
		t.Errorf("every variant must carry CODECS:\n%s", master)
	}
	if !strings.Contains(master, "mp4a.40.2") {
		t.Errorf("the audio codec is missing from CODECS:\n%s", master)
	}
}

func TestMediaVariableFrameRate(t *testing.T) {
	e := newTestMPS(t)
	e.uploadFile(t, genSource(t, "vfr.mp4",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=30:duration=1",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=15:duration=1",
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1[v]", "-map", "[v]",
		"-fps_mode", "vfr", "-c:v", "libx264", "-pix_fmt", "yuv420p"), "input/vfr.mp4")
	src := e.probeObject(t, "input/vfr.mp4").Video()
	if src.AvgFrameRate == src.RFrameRate {
		t.Fatalf("the source must have a variable frame rate: %s / %s", src.RFrameRate, src.AvgFrameRate)
	}
	srcFrames := src.NbFrames

	// Without a target rate the timing is preserved: same duration, same
	// number of frames.
	e.transcode(t, "input/vfr.mp4", mediaTemplate(), "out/vfr.mp4")
	out := e.probeObject(t, "out/vfr.mp4")
	if d := out.Duration() - e.probeObject(t, "input/vfr.mp4").Duration(); d > 0.15 || d < -0.15 {
		t.Errorf("duration changed by %.3f seconds", d)
	}
	if v := out.Video(); v.NbFrames != srcFrames {
		t.Errorf("frames = %s, want %s", v.NbFrames, srcFrames)
	}

	// With a target rate the output is constant: duration x rate frames.
	tpl := mediaTemplate()
	tpl.Video.Fps = "25"
	e.transcode(t, "input/vfr.mp4", tpl, "out/cfr.mp4")
	cfr := e.probeObject(t, "out/cfr.mp4")
	if v := cfr.Video(); v.AvgFrameRate != v.RFrameRate {
		t.Errorf("output is not constant rate: %s / %s", v.RFrameRate, v.AvgFrameRate)
	}
	want := int(cfr.Duration()*25 + 0.5)
	if frames := cfr.Video().FPS(); frames < 24.9 || frames > 25.1 {
		t.Errorf("frame rate = %v, want 25 (about %d frames)", frames, want)
	}
}

func TestMediaNonSquarePixels(t *testing.T) {
	e := newTestMPS(t)
	e.uploadFile(t, genSource(t, "sar.mp4",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=1",
		"-vf", "setsar=2", "-c:v", "libx264", "-pix_fmt", "yuv420p"), "input/sar.mp4")
	if v := e.probeObject(t, "input/sar.mp4").Video(); v.SampleAspectRatio != "2:1" {
		t.Fatalf("the source must have SAR 2:1, has %q", v.SampleAspectRatio)
	}
	// Without scaling the sample aspect ratio is kept, so the display
	// shape does not change.
	e.transcode(t, "input/sar.mp4", mediaTemplate(), "out/sar.mp4")
	if v := e.probeObject(t, "out/sar.mp4").Video(); v.SampleAspectRatio != "2:1" || v.DisplayAspectRatio != "8:3" {
		t.Errorf("output SAR/DAR = %s / %s, want 2:1 / 8:3", v.SampleAspectRatio, v.DisplayAspectRatio)
	}
	// Scaling to a fixed size produces square pixels.
	tpl := mediaTemplate()
	tpl.Video.Width, tpl.Video.Height = 640, 360
	e.transcode(t, "input/sar.mp4", tpl, "out/sar-scaled.mp4")
	if v := e.probeObject(t, "out/sar-scaled.mp4").Video(); v.Width != 640 || v.Height != 360 || v.SampleAspectRatio != "1:1" {
		t.Errorf("scaled output = %dx%d SAR %s", v.Width, v.Height, v.SampleAspectRatio)
	}
}

func TestMediaRotation(t *testing.T) {
	e := newTestMPS(t)
	base := genSource(t, "base.mp4",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=1", "-c:v", "libx264", "-pix_fmt", "yuv420p")
	rotated := filepath.Join(filepath.Dir(base), "rot.mp4")
	if out, err := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-i", base, "-c", "copy",
		"-metadata:s:v:0", "rotate=90", rotated).CombinedOutput(); err != nil {
		t.Fatalf("tag rotation: %v: %s", err, out)
	}
	e.uploadFile(t, rotated, "input/rot.mp4")
	e.transcode(t, "input/rot.mp4", mediaTemplate(), "out/rot.mp4")
	if v := e.probeObject(t, "out/rot.mp4").Video(); v.Width != 240 || v.Height != 320 {
		t.Errorf("rotated output = %dx%d, want 240x320", v.Width, v.Height)
	}
}

func TestMediaWithoutAudio(t *testing.T) {
	e := newTestMPS(t)
	e.uploadFile(t, genSource(t, "silent.mp4",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=1", "-c:v", "libx264", "-pix_fmt", "yuv420p"), "input/silent.mp4")
	if n := countStreams(e.probeObject(t, "input/silent.mp4"), "audio"); n != 0 {
		t.Fatalf("the source must have no audio, has %d tracks", n)
	}
	e.transcode(t, "input/silent.mp4", mediaTemplate(), "out/silent.mp4")
	if n := countStreams(e.probeObject(t, "out/silent.mp4"), "audio"); n != 0 {
		t.Errorf("output audio tracks = %d, want 0", n)
	}
}
