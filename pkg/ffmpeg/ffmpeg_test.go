package ffmpeg

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// argsContain reports whether the argv contains the given consecutive items.
func argsContain(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		ok := true
		for j, want := range seq {
			if args[i+j] != want {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func valueOf(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func baseHLSTemplate() TranscodeTemplate {
	return TranscodeTemplate{
		Container: Container{Format: "hls"},
		Video:     Video{Codec: "H.264", Profile: "high", Width: 1280, Height: 720, Bitrate: "800", Fps: "25", Gop: "50", Preset: "fast"},
		Audio:     Audio{Codec: "AAC", Bitrate: "64", SampleRate: "44100", Channels: "2"},
		MuxConfig: &MuxConfig{SegmentDuration: "6"},
	}
}

func TestBuildTranscodeArgsHLS(t *testing.T) {
	args, err := BuildTranscodeArgs(baseHLSTemplate(), BuildOptions{
		Input: "/in/a.mp4", Output: "/out/a.m3u8", SegmentPattern: "/out/a-%05d.ts", Progress: true,
	})
	if err != nil {
		t.Fatalf("BuildTranscodeArgs: %v", err)
	}
	if args[0] != "-y" || args[len(args)-1] != "/out/a.m3u8" {
		t.Errorf("unexpected head/tail: %v ... %v", args[:2], args[len(args)-2:])
	}
	for _, seq := range [][]string{
		{"-progress", "pipe:1"}, {"-i", "/in/a.mp4"}, {"-map", "0:v:0"}, {"-map", "0:a?"},
		{"-c:v", "libx264"}, {"-profile:v", "high"}, {"-preset", "fast"}, {"-b:v", "800k"},
		{"-g", "50"}, {"-keyint_min", "50"}, {"-sc_threshold", "0"}, {"-r", "25"}, {"-pix_fmt", "yuv420p"},
		{"-c:a", "aac"}, {"-b:a", "64k"}, {"-ar", "44100"}, {"-ac", "2"},
		{"-f", "hls"}, {"-hls_time", "6"}, {"-hls_playlist_type", "vod"}, {"-hls_flags", "independent_segments"},
		{"-hls_segment_filename", "/out/a-%05d.ts"},
	} {
		if !argsContain(args, seq...) {
			t.Errorf("missing %v in %v", seq, args)
		}
	}
	vf := valueOf(args, "-vf")
	if !strings.Contains(vf, "scale=w='min(1280,iw)':h='min(720,ih)'") || !strings.Contains(vf, "pad=1280:720") || !strings.HasSuffix(vf, "setsar=1") {
		t.Errorf("unexpected scale filter: %q", vf)
	}
	if valueOf(args, "-crf") != "" {
		t.Errorf("CRF must not be set when a bitrate is given")
	}
}

func TestBuildTranscodeArgsMP4AndDefaults(t *testing.T) {
	tpl := TranscodeTemplate{
		Container: Container{Format: "mp4"},
		Video:     Video{Codec: "H.264", Width: 640},
		Audio:     Audio{Codec: "AAC"},
	}
	args, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "/in/a.mp4", Output: "/out/a.mp4"})
	if err != nil {
		t.Fatal(err)
	}
	if !argsContain(args, "-movflags", "+faststart", "-f", "mp4") {
		t.Errorf("mp4 muxer flags missing: %v", args)
	}
	if valueOf(args, "-crf") != "23" || valueOf(args, "-b:a") != "128k" || valueOf(args, "-preset") != "medium" {
		t.Errorf("defaults missing: crf=%q audio=%q preset=%q", valueOf(args, "-crf"), valueOf(args, "-b:a"), valueOf(args, "-preset"))
	}
	// A single dimension keeps the aspect ratio with even rounding.
	if vf := valueOf(args, "-vf"); !strings.Contains(vf, "scale=640:-2") || !strings.Contains(vf, "trunc(iw/2)*2") {
		t.Errorf("unexpected single-dimension scale: %q", vf)
	}
}

func TestBuildTranscodeArgsCodecVariants(t *testing.T) {
	cases := []struct {
		name    string
		tpl     TranscodeTemplate
		want    []string
		notWant []string
	}{
		{"hevc", TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "H.265", Bitrate: "1000"}},
			[]string{"-c:v", "libx265", "-tag:v", "hvc1"}, nil},
		{"vp9-webm", TranscodeTemplate{Container: Container{Format: "webm"}, Video: Video{Codec: "VP9"}, Audio: Audio{Codec: "Opus"}},
			[]string{"-c:v", "libvpx-vp9", "-c:a", "libopus"}, nil},
		{"copy", TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "Copy"}, Audio: Audio{Codec: "Copy"}},
			[]string{"-c:v", "copy", "-c:a", "copy"}, []string{"-vf"}},
		{"audio-only", TranscodeTemplate{Container: Container{Format: "mp3"}, Audio: Audio{Codec: "MP3", Bitrate: "192"}},
			[]string{"-vn", "-c:a", "libmp3lame", "-b:a", "192k"}, []string{"-c:v"}},
		{"video-only", TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "H.264"}, Audio: Audio{Remove: true}},
			[]string{"-an"}, []string{"-c:a"}},
		{"rate-control", TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "H.264", Bitrate: "2000", Maxrate: "3000", Bufsize: "4000", Bframes: "2"}},
			[]string{"-b:v", "2000k", "-maxrate", "3000k", "-bufsize", "4000k", "-bf", "2"}, []string{"-crf"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args, err := BuildTranscodeArgs(tc.tpl, BuildOptions{Input: "/in/a", Output: "/out/a"})
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !argsContain(args, want) {
					t.Errorf("missing %v in %v", want, args)
				}
			}
			for _, not := range tc.notWant {
				if argsContain(args, not) {
					t.Errorf("unexpected %v in %v", not, args)
				}
			}
		})
	}
}

func TestBuildTranscodeArgsAdjustments(t *testing.T) {
	base := func(method string) TranscodeTemplate {
		tpl := TranscodeTemplate{
			Container:   Container{Format: "mp4"},
			Video:       Video{Codec: "H.264", Width: 1280, Height: 720, Rotate: "90"},
			TransConfig: &TransConfig{AdjDarMethod: method, Start: "00:00:05", End: "12.5"},
		}
		return tpl
	}
	for method, want := range map[string]string{
		"pad":     "pad=1280:720",
		"crop":    "crop=1280:720",
		"stretch": "scale=1280:720",
		"none":    "force_original_aspect_ratio=decrease",
	} {
		args, err := BuildTranscodeArgs(base(method), BuildOptions{Input: "/in/a", Output: "/out/a"})
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		vf := valueOf(args, "-vf")
		if !strings.Contains(vf, want) {
			t.Errorf("%s: filter %q does not contain %q", method, vf, want)
		}
		if !strings.HasPrefix(vf, "transpose=1") {
			t.Errorf("%s: rotation must be applied before scaling: %q", method, vf)
		}
		if !argsContain(args, "-ss", "00:00:05", "-t", "7.5") {
			t.Errorf("%s: clip options missing: %v", method, args)
		}
	}
}

func TestBuildTranscodeArgsWatermarks(t *testing.T) {
	tpl := baseHLSTemplate()
	tpl.Watermarks = []Watermark{
		{Type: "Text", Content: "Hello: it's 100%", Position: "BottomRight", Opacity: 0.5, FontSize: 30, StartTime: 2, Duration: 5},
	}
	args, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "/in/a", Output: "/out/a.m3u8", SegmentPattern: "/out/a-%05d.ts"})
	if err != nil {
		t.Fatal(err)
	}
	vf := valueOf(args, "-vf")
	if !strings.Contains(vf, `drawtext=text='Hello\: it\'s 100%'`) || !strings.Contains(vf, "expansion=none") ||
		!strings.Contains(vf, "fontcolor=white@0.5") || !strings.Contains(vf, "fontsize=30") ||
		!strings.Contains(vf, "x=w-tw-10-0:y=h-th-10-0") || !strings.Contains(vf, `enable='between(t,2,7)'`) {
		t.Errorf("unexpected drawtext filter: %q", vf)
	}

	// Image watermark: a second input and a filter_complex graph.
	tpl.Watermarks = []Watermark{
		{Type: "Image", Content: "logo.png", Position: "TopLeft", OffsetX: 5, OffsetY: 6, Opacity: 0.8, Width: 120},
	}
	args, err = BuildTranscodeArgs(tpl, BuildOptions{
		Input: "/in/a", Output: "/out/a.m3u8", SegmentPattern: "/out/a-%05d.ts",
		WatermarkFiles: map[string]string{"logo.png": "/tmp/logo.png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !argsContain(args, "-loop", "1", "-framerate", "25", "-i", "/tmp/logo.png") {
		t.Errorf("image input missing: %v", args)
	}
	fc := valueOf(args, "-filter_complex")
	if !strings.Contains(fc, "[0:v]") || !strings.Contains(fc, "colorchannelmixer=aa=0.8") ||
		!strings.Contains(fc, "scale=120:-2") || !strings.Contains(fc, "overlay=x=10+5:y=10+6:shortest=1") {
		t.Errorf("unexpected filter_complex: %q", fc)
	}
	if !argsContain(args, "-map", "[v1]") {
		t.Errorf("final video label is not mapped: %v", args)
	}

	// An image that was not staged is an error.
	if _, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "/in/a", Output: "/out/a.m3u8", SegmentPattern: "/out/a-%05d.ts"}); err == nil {
		t.Errorf("missing watermark file must fail")
	}
}

func TestBuildTranscodeArgsEncryption(t *testing.T) {
	tpl := baseHLSTemplate()
	tpl.TransConfig = &TransConfig{Encryption: &Encryption{Type: "AES128", Key: "AAAAAAAAAAAAAAAAAAAAAA=="}}
	args, err := BuildTranscodeArgs(tpl, BuildOptions{
		Input: "/in/a", Output: "/out/a.m3u8", SegmentPattern: "/out/a-%05d.ts", KeyInfoFile: "/work/keyinfo.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !argsContain(args, "-hls_key_info_file", "/work/keyinfo.txt") {
		t.Errorf("key info file missing: %v", args)
	}
	// Encryption is only valid for HLS.
	tpl.Container.Format = "mp4"
	if _, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "/in/a", Output: "/out/a.mp4"}); err == nil {
		t.Errorf("encryption on mp4 must fail")
	}
}

func TestBuildTranscodeArgsColorMatrix(t *testing.T) {
	tpl := TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "H.264", Width: 1920, Height: 1080}}
	src := &ProbeResult{Streams: []ProbeStream{{CodecType: "video", Width: 640, Height: 480, ColorSpace: "smpte170m"}}}
	args, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "/in/a", Output: "/out/a.mp4", Source: src})
	if err != nil {
		t.Fatal(err)
	}
	vf := valueOf(args, "-vf")
	if !strings.Contains(vf, "in_color_matrix=smpte170m") || !strings.Contains(vf, "out_color_matrix=bt709") {
		t.Errorf("SD source upscaled to HD must be converted to BT.709: %q", vf)
	}
	if !argsContain(args, "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709") {
		t.Errorf("output is not tagged BT.709: %v", args)
	}
	// An SD output keeps the source matrix.
	tpl.Video.Width, tpl.Video.Height = 640, 360
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "/in/a", Output: "/out/a.mp4", Source: src})
	if vf := valueOf(args, "-vf"); !strings.Contains(vf, "out_color_matrix=smpte170m") {
		t.Errorf("SD output must keep the source matrix: %q", vf)
	}
}

func TestBuildTranscodeArgsErrors(t *testing.T) {
	cases := map[string]struct {
		tpl TranscodeTemplate
		opt BuildOptions
	}{
		"unknown container":   {TranscodeTemplate{Container: Container{Format: "avi"}}, BuildOptions{Input: "a", Output: "b"}},
		"empty container":     {TranscodeTemplate{}, BuildOptions{Input: "a", Output: "b"}},
		"odd width":           {TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Width: 641}}, BuildOptions{Input: "a", Output: "b"}},
		"bad bitrate":         {TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Bitrate: "fast"}}, BuildOptions{Input: "a", Output: "b"}},
		"bad fps":             {TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Fps: "often"}}, BuildOptions{Input: "a", Output: "b"}},
		"bad clip":            {TranscodeTemplate{Container: Container{Format: "mp4"}, TransConfig: &TransConfig{Start: "5", End: "2"}}, BuildOptions{Input: "a", Output: "b"}},
		"hls without pattern": {baseHLSTemplate(), BuildOptions{Input: "a", Output: "b.m3u8"}},
		"missing input":       {baseHLSTemplate(), BuildOptions{Output: "b.m3u8", SegmentPattern: "s"}},
		"copy with filter":    {TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "copy", Width: 640}}, BuildOptions{Input: "a", Output: "b"}},
		"bad watermark type":  {TranscodeTemplate{Container: Container{Format: "mp4"}, Watermarks: []Watermark{{Type: "Video", Content: "x"}}}, BuildOptions{Input: "a", Output: "b"}},
	}
	for name, tc := range cases {
		if _, err := BuildTranscodeArgs(tc.tpl, tc.opt); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestParseTimeAndUnits(t *testing.T) {
	for in, want := range map[string]float64{"10": 10, "10.5": 10.5, "00:01:02.5": 62.5, "1:30": 90} {
		got, ok, err := parseTime(in)
		if err != nil || !ok || got != want {
			t.Errorf("parseTime(%q) = %v, %v, %v", in, got, ok, err)
		}
	}
	if _, ok, err := parseTime(""); ok || err != nil {
		t.Errorf("parseTime(\"\") = %v, %v", ok, err)
	}
	if _, _, err := parseTime("later"); err == nil {
		t.Errorf("parseTime must reject garbage")
	}
	if kbps("800") != "800k" || kbps("1.5m") != "1.5m" {
		t.Errorf("kbps conversion is wrong")
	}
}

// ---------------------------------------------------------------- real ffmpeg

func sampleVideo(t *testing.T, dir string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	out := filepath.Join(dir, "sample.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=15:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate sample: %v: %s", err, b)
	}
	return out
}

func TestRunnerTranscodesAndProbes(t *testing.T) {
	dir := t.TempDir()
	input := sampleVideo(t, dir)
	r := NewRunner("ffmpeg", "ffprobe", dir)
	if err := r.Available(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	src, err := r.Probe(ctx, input)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if d := src.Duration(); d < 2.9 || d > 3.2 {
		t.Errorf("duration = %v", d)
	}
	if v := src.Video(); v == nil || v.Width != 320 || v.Height != 240 || v.CodecName != "h264" || v.FPS() < 14.9 {
		t.Errorf("video stream = %+v", v)
	}
	if a := src.Audio(); a == nil || a.CodecName != "aac" || a.Channels != 1 {
		t.Errorf("audio stream = %+v", a)
	}
	mi := src.ToMediaInfo()
	if len(mi.Streams.VideoStreamList) != 1 || len(mi.Streams.AudioStreamList) != 1 || mi.DurationSeconds() < 2.9 {
		t.Errorf("media info = %+v", mi)
	}

	// HLS with a text watermark and progress reporting.
	tpl := TranscodeTemplate{
		Container:  Container{Format: "hls"},
		Video:      Video{Codec: "H.264", Width: 160, Height: 120, Bitrate: "150", Fps: "15", Gop: "15", Preset: "ultrafast"},
		Audio:      Audio{Codec: "AAC", Bitrate: "48"},
		MuxConfig:  &MuxConfig{SegmentDuration: "1"},
		Watermarks: []Watermark{{Type: "Text", Content: "OV", Position: "TopLeft", FontSize: 16}},
	}
	out := filepath.Join(dir, "out", "a.m3u8")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	args, err := BuildTranscodeArgs(tpl, BuildOptions{Input: input, Output: out, SegmentPattern: filepath.Join(dir, "out", "a-%05d.ts"), Source: src, Progress: true})
	if err != nil {
		t.Fatal(err)
	}
	var lastProgress float64
	if err := r.Run(ctx, args, nil, func(secs float64) { lastProgress = secs }); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if lastProgress < 1 {
		t.Errorf("progress callback never advanced: %v", lastProgress)
	}
	for _, name := range []string{"a.m3u8", "a-00000.ts", "a-00001.ts"} {
		if st, err := os.Stat(filepath.Join(dir, "out", name)); err != nil || st.Size() == 0 {
			t.Errorf("missing output %s: %v", name, err)
		}
	}

	// A failing invocation reports the exit code and ffmpeg's stderr.
	err = r.Run(ctx, []string{"-y", "-hide_banner", "-i", filepath.Join(dir, "missing.mp4"), "-f", "null", "-"}, nil, nil)
	var ee *ExecError
	if !asExecError(err, &ee) || ee.ExitCode == 0 || !strings.Contains(ee.Stderr, "No such file") {
		t.Errorf("expected an ExecError with stderr, got %v", err)
	}
}

func asExecError(err error, target **ExecError) bool {
	e, ok := err.(*ExecError)
	if ok {
		*target = e
	}
	return ok
}

func TestRunnerAnalyze(t *testing.T) {
	dir := t.TempDir()
	input := sampleVideo(t, dir)
	r := NewRunner("ffmpeg", "ffprobe", dir)
	res, err := r.Analyze(context.Background(), input, AnalysisConfig{Scenes: true, Black: true, Silence: true, Loudness: true})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if res.Duration < 2.9 {
		t.Errorf("duration = %v", res.Duration)
	}
	if res.Loudness == nil || res.Loudness.IntegratedLUFS > 0 {
		t.Errorf("loudness = %+v", res.Loudness)
	}
	if res.Scenes == nil || res.BlackSegments == nil || res.SilenceSegments == nil {
		t.Errorf("result lists must be non-nil: %+v", res)
	}
}

func TestSnapshotTemplateValidation(t *testing.T) {
	tpl := SnapshotTemplate{}.Normalize()
	if tpl.Type != "Normal" || tpl.Format != "jpg" || tpl.Interval != 1 {
		t.Errorf("defaults = %+v", tpl)
	}
	if err := tpl.Validate(); err != nil {
		t.Errorf("default template must be valid: %v", err)
	}
	for name, bad := range map[string]SnapshotTemplate{
		"type":   {Type: "Video"},
		"format": {Type: "Normal", Format: "bmp"},
		"size":   {Type: "Normal", Width: 101},
		"count":  {Type: "Normal", Count: -1},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// source builds a probe result for the argument builder.
func source(v ProbeStream) *ProbeResult {
	v.CodecType = "video"
	if v.CodecName == "" {
		v.CodecName = "h264"
	}
	return &ProbeResult{Streams: []ProbeStream{v}}
}

func hasSeq(args []string, seq ...string) bool { return argsContain(args, seq...) }

func TestDeinterlaceAndRotation(t *testing.T) {
	tpl := TranscodeTemplate{
		Container: Container{Format: "mp4"},
		Video:     Video{Codec: "H.264", Width: 640, Height: 360},
		Audio:     Audio{Remove: true},
	}
	interlaced := source(ProbeStream{Width: 1920, Height: 1080, FieldOrder: "tt", RFrameRate: "25/1", AvgFrameRate: "25/1"})
	progressive := source(ProbeStream{Width: 1920, Height: 1080, FieldOrder: "progressive", RFrameRate: "25/1", AvgFrameRate: "25/1"})

	// auto: only an interlaced source is deinterlaced.
	args, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: interlaced})
	if err != nil {
		t.Fatal(err)
	}
	if vf := valueOf(args, "-vf"); !strings.HasPrefix(vf, "yadif,") {
		t.Errorf("interlaced source: %q", vf)
	}
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: progressive})
	if vf := valueOf(args, "-vf"); strings.Contains(vf, "yadif") {
		t.Errorf("progressive source must not be deinterlaced: %q", vf)
	}
	// on / off override the detection.
	tpl.Video.Deinterlace = "on"
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: progressive})
	if vf := valueOf(args, "-vf"); !strings.HasPrefix(vf, "yadif,") {
		t.Errorf("Deinterlace=on: %q", vf)
	}
	tpl.Video.Deinterlace = "off"
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: interlaced})
	if vf := valueOf(args, "-vf"); strings.Contains(vf, "yadif") {
		t.Errorf("Deinterlace=off: %q", vf)
	}
	// Rotation still comes before scaling, after deinterlacing.
	tpl.Video.Deinterlace, tpl.Video.Rotate = "auto", "90"
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: interlaced})
	if vf := valueOf(args, "-vf"); !strings.HasPrefix(vf, "yadif,transpose=1,scale=") {
		t.Errorf("order of filters: %q", vf)
	}
	// Copy cannot filter: the stream is passed through untouched, even
	// when the source is interlaced.
	tpl = TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "Copy"}, Audio: Audio{Remove: true}}
	args, err = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: interlaced})
	if err != nil {
		t.Fatal(err)
	}
	if hasSeq(args, "-vf") || !hasSeq(args, "-c:v", "copy") {
		t.Errorf("copy must not filter: %v", args)
	}
	// Scaling together with Copy is refused rather than silently dropped.
	tpl.Video.Width = 640
	if _, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: interlaced}); err == nil {
		t.Error("Copy with a scale filter must be refused")
	}
}

func TestAudioTracks(t *testing.T) {
	tpl := TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "H.264"}, Audio: Audio{Codec: "AAC"}}
	args, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out"})
	if err != nil {
		t.Fatal(err)
	}
	if !hasSeq(args, "-map", "0:a?") || hasSeq(args, "-map", "0:a:0?") {
		t.Errorf("default keeps every audio track: %v", args)
	}
	tpl.Audio.Tracks = "first"
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out"})
	if !hasSeq(args, "-map", "0:a:0?") || hasSeq(args, "-map", "0:a?") {
		t.Errorf("Tracks=first: %v", args)
	}
	if _, err := BuildTranscodeArgs(TranscodeTemplate{Container: Container{Format: "mp4"}, Audio: Audio{Tracks: "second"}}, BuildOptions{Input: "in", Output: "out"}); err == nil {
		t.Error("an unknown Tracks value must be rejected")
	}
}

func TestHDR(t *testing.T) {
	pq := source(ProbeStream{Width: 3840, Height: 2160, ColorSpace: "bt2020nc", ColorTransfer: "smpte2084", ColorPrimaries: "bt2020", PixFmt: "yuv420p10le"})
	hlg := source(ProbeStream{Width: 3840, Height: 2160, ColorSpace: "bt2020nc", ColorTransfer: "arib-std-b67", ColorPrimaries: "bt2020", PixFmt: "yuv420p10le"})
	sdr := source(ProbeStream{Width: 1920, Height: 1080, ColorSpace: "bt709", ColorTransfer: "bt709", ColorPrimaries: "bt709", PixFmt: "yuv420p"})
	tpl := TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "H.265", Width: 1920, Height: 1080}, Audio: Audio{Remove: true}}

	// HDR source, SDR template: tone map and tag BT.709.
	args, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: pq})
	if err != nil {
		t.Fatal(err)
	}
	vf := valueOf(args, "-vf")
	for _, want := range []string{"zscale=t=linear", "tonemap=", "format=yuv420p"} {
		if !strings.Contains(vf, want) {
			t.Errorf("tone mapping chain lacks %q: %q", want, vf)
		}
	}
	if strings.Contains(vf, "in_color_matrix") {
		t.Errorf("the scale must not convert the matrix again: %q", vf)
	}
	if !hasSeq(args, "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709") {
		t.Errorf("SDR tags: %v", args)
	}
	if hasSeq(args, "-pix_fmt", "yuv420p10le") {
		t.Error("an SDR output must not be 10 bit")
	}

	// HDR source, HDR template: keep the tags, 10 bit.
	tpl.Video.HDR = "HDR10"
	args, err = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: pq})
	if err != nil {
		t.Fatal(err)
	}
	if vf := valueOf(args, "-vf"); strings.Contains(vf, "tonemap") || strings.Contains(vf, "zscale") {
		t.Errorf("HDR to HDR must not convert: %q", vf)
	}
	if !hasSeq(args, "-pix_fmt", "yuv420p10le") || !hasSeq(args, "-colorspace", "bt2020nc") ||
		!hasSeq(args, "-color_primaries", "bt2020") || !hasSeq(args, "-color_trc", "smpte2084") {
		t.Errorf("HDR10 tags: %v", args)
	}
	tpl.Video.HDR = "HLG"
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: hlg})
	if !hasSeq(args, "-color_trc", "arib-std-b67") {
		t.Errorf("HLG tags: %v", args)
	}

	// An SDR source cannot become HDR.
	if _, err := BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: sdr}); err == nil {
		t.Error("HDR output from an SDR source must be refused")
	}
	// An SDR source with an SDR template is untouched by all of this.
	tpl.Video.HDR = ""
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: sdr})
	if vf := valueOf(args, "-vf"); strings.Contains(vf, "zscale") || strings.Contains(vf, "tonemap") {
		t.Errorf("SDR to SDR: %q", vf)
	}
}

func TestVariableFrameRate(t *testing.T) {
	tpl := TranscodeTemplate{Container: Container{Format: "mp4"}, Video: Video{Codec: "H.264"}, Audio: Audio{Remove: true}}
	vfr := source(ProbeStream{RFrameRate: "30/1", AvgFrameRate: "24/1"})
	cfr := source(ProbeStream{RFrameRate: "25/1", AvgFrameRate: "25/1"})

	args, _ := BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: vfr})
	if !hasSeq(args, "-fps_mode", "vfr") {
		t.Errorf("a VFR source without a target rate keeps its timing: %v", args)
	}
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: cfr})
	if hasSeq(args, "-fps_mode") {
		t.Errorf("a constant rate source needs no fps_mode: %v", args)
	}
	tpl.Video.Fps = "25"
	args, _ = BuildTranscodeArgs(tpl, BuildOptions{Input: "in", Output: "out", Source: vfr})
	if !hasSeq(args, "-r", "25") || hasSeq(args, "-fps_mode") {
		t.Errorf("an explicit rate wins: %v", args)
	}
}

func TestCodecsAttribute(t *testing.T) {
	pr := &ProbeResult{Streams: []ProbeStream{
		{CodecType: "video", CodecName: "h264", Profile: "High", Level: 31},
		{CodecType: "audio", CodecName: "aac", Profile: "LC"},
		{CodecType: "audio", CodecName: "ac3"},
	}}
	if got := CodecsAttribute(pr); got != "avc1.64001f,mp4a.40.2,ac-3" {
		t.Errorf("CodecsAttribute = %q", got)
	}
	pr.Streams[0] = ProbeStream{CodecType: "video", CodecName: "hevc", Level: 120}
	if got := CodecsAttribute(pr); got != "hvc1.1.6.L120.B0,mp4a.40.2,ac-3" {
		t.Errorf("HEVC CodecsAttribute = %q", got)
	}
	if got := CodecsAttribute(nil); got != "" {
		t.Errorf("nil probe = %q", got)
	}
}
