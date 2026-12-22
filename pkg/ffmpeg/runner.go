package ffmpeg

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Runner executes ffmpeg and ffprobe.
type Runner struct {
	FFmpeg  string
	FFprobe string
	WorkDir string
	Logger  *slog.Logger
}

func NewRunner(ffmpeg, ffprobe, workDir string) *Runner {
	return &Runner{FFmpeg: ffmpeg, FFprobe: ffprobe, WorkDir: workDir, Logger: slog.Default()}
}

// ExecError describes a failed ffmpeg/ffprobe invocation.
type ExecError struct {
	Tool     string
	Args     []string
	ExitCode int
	Stderr   string
	Err      error
}

func (e *ExecError) Error() string {
	msg := fmt.Sprintf("%s exited with code %d", e.Tool, e.ExitCode)
	if e.Err != nil {
		msg = fmt.Sprintf("%s failed: %v", e.Tool, e.Err)
	}
	if tail := tailString(e.Stderr, 2000); tail != "" {
		msg += ": " + tail
	}
	return msg
}

func (e *ExecError) Unwrap() error { return e.Err }

func tailString(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// ringBuffer keeps the last n bytes written to it.
type ringBuffer struct {
	mu  sync.Mutex
	buf []byte
	n   int
}

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > r.n {
		r.buf = append([]byte(nil), r.buf[len(r.buf)-r.n:]...)
	}
	return len(p), nil
}

func (r *ringBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.buf)
}

// Run executes ffmpeg with the given argv. onProgress, when non-nil, is
// called with the output timestamp in seconds as the encode advances (the
// arguments must include "-progress pipe:1"). stderr is copied to the
// optional stderr writer in addition to being captured for error reporting.
func (r *Runner) Run(ctx context.Context, args []string, stderr io.Writer, onProgress func(outSeconds float64)) error {
	cmd := exec.CommandContext(ctx, r.FFmpeg, args...)
	cmd.WaitDelay = 5 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	ring := &ringBuffer{n: 64 << 10}
	if stderr != nil {
		cmd.Stderr = io.MultiWriter(ring, stderr)
	} else {
		cmd.Stderr = ring
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return &ExecError{Tool: "ffmpeg", Args: args, ExitCode: -1, Err: err}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if onProgress == nil {
				continue
			}
			if v, ok := strings.CutPrefix(line, "out_time_us="); ok {
				if us, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					onProgress(us / 1e6)
				}
			} else if v, ok := strings.CutPrefix(line, "out_time="); ok {
				if secs, _, err := parseTime(strings.TrimSpace(v)); err == nil && secs > 0 {
					onProgress(secs)
				}
			}
		}
	}()
	waitErr := cmd.Wait()
	<-done
	if waitErr != nil {
		exitCode := -1
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			exitCode = ee.ExitCode()
		}
		return &ExecError{Tool: "ffmpeg", Args: args, ExitCode: exitCode, Stderr: ring.String(), Err: waitErr}
	}
	if r.Logger != nil {
		r.Logger.Debug("ffmpeg finished", "duration_ms", time.Since(start).Milliseconds())
	}
	return nil
}

// ProbeResult is the raw ffprobe output.
type ProbeResult struct {
	Format  ProbeFormat   `json:"format"`
	Streams []ProbeStream `json:"streams"`
}

type ProbeFormat struct {
	FormatName     string            `json:"format_name"`
	FormatLongName string            `json:"format_long_name"`
	Duration       string            `json:"duration"`
	Size           string            `json:"size"`
	BitRate        string            `json:"bit_rate"`
	NbStreams      int               `json:"nb_streams"`
	Tags           map[string]string `json:"tags"`
}

type ProbeStream struct {
	Index              int               `json:"index"`
	CodecType          string            `json:"codec_type"`
	CodecName          string            `json:"codec_name"`
	CodecLongName      string            `json:"codec_long_name"`
	Profile            string            `json:"profile"`
	Level              int               `json:"level"`
	Width              int               `json:"width"`
	Height             int               `json:"height"`
	PixFmt             string            `json:"pix_fmt"`
	RFrameRate         string            `json:"r_frame_rate"`
	AvgFrameRate       string            `json:"avg_frame_rate"`
	BitRate            string            `json:"bit_rate"`
	SampleRate         string            `json:"sample_rate"`
	Channels           int               `json:"channels"`
	ChannelLayout      string            `json:"channel_layout"`
	Duration           string            `json:"duration"`
	ColorSpace         string            `json:"color_space"`
	ColorRange         string            `json:"color_range"`
	ColorTransfer      string            `json:"color_transfer"`
	ColorPrimaries     string            `json:"color_primaries"`
	SampleAspectRatio  string            `json:"sample_aspect_ratio"`
	DisplayAspectRatio string            `json:"display_aspect_ratio"`
	FieldOrder         string            `json:"field_order"`
	HasBFrames         int               `json:"has_b_frames"`
	NbFrames           string            `json:"nb_frames"`
	Tags               map[string]string `json:"tags"`
}

func parseFloat(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

// Duration returns the container duration in seconds.
func (p *ProbeResult) Duration() float64 {
	if p == nil {
		return 0
	}
	if d := parseFloat(p.Format.Duration); d > 0 {
		return d
	}
	var best float64
	for i := range p.Streams {
		if d := parseFloat(p.Streams[i].Duration); d > best {
			best = d
		}
	}
	return best
}

// Video returns the first video stream, or nil.
func (p *ProbeResult) Video() *ProbeStream {
	if p == nil {
		return nil
	}
	for i := range p.Streams {
		if p.Streams[i].CodecType == "video" {
			return &p.Streams[i]
		}
	}
	return nil
}

// Audio returns the first audio stream, or nil.
func (p *ProbeResult) Audio() *ProbeStream {
	if p == nil {
		return nil
	}
	for i := range p.Streams {
		if p.Streams[i].CodecType == "audio" {
			return &p.Streams[i]
		}
	}
	return nil
}

// FPS returns the average frame rate of a video stream.
func (s *ProbeStream) FPS() float64 {
	if s == nil {
		return 0
	}
	for _, rate := range []string{s.AvgFrameRate, s.RFrameRate} {
		if rate == "" || rate == "0/0" {
			continue
		}
		if parts := strings.Split(rate, "/"); len(parts) == 2 {
			num, den := parseFloat(parts[0]), parseFloat(parts[1])
			if den > 0 {
				return num / den
			}
		} else if f := parseFloat(rate); f > 0 {
			return f
		}
	}
	return 0
}

// Probe runs ffprobe on a local path or URL.
func (r *Runner) Probe(ctx context.Context, path string) (*ProbeResult, error) {
	args := []string{"-v", "error", "-print_format", "json", "-show_format", "-show_streams", "-i", path}
	cmd := exec.CommandContext(ctx, r.FFprobe, args...)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		exitCode := -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		}
		return nil, &ExecError{Tool: "ffprobe", Args: args, ExitCode: exitCode, Stderr: errBuf.String(), Err: err}
	}
	var res ProbeResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		return nil, fmt.Errorf("ffprobe: invalid JSON output: %w", err)
	}
	return &res, nil
}

// Available reports whether both tools can be executed.
func (r *Runner) Available() error {
	for _, tool := range []string{r.FFmpeg, r.FFprobe} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("ffmpeg: %q not found: %w", tool, err)
		}
	}
	return nil
}

// ---------------------------------------------------------------- media info

// MediaInfo is the Alibaba Cloud MPS style media information structure.
type MediaInfo struct {
	Format  FormatInfo  `json:"Format"`
	Streams StreamsInfo `json:"Streams"`
}

type FormatInfo struct {
	FormatName     string `json:"FormatName"`
	FormatLongName string `json:"FormatLongName"`
	Duration       string `json:"Duration"`
	Size           string `json:"Size"`
	Bitrate        string `json:"Bitrate"`
	NumStreams     string `json:"NumStreams"`
}

type StreamsInfo struct {
	VideoStreamList    []VideoStream    `json:"VideoStreamList"`
	AudioStreamList    []AudioStream    `json:"AudioStreamList"`
	SubtitleStreamList []SubtitleStream `json:"SubtitleStreamList"`
}

type VideoStream struct {
	Index          string `json:"Index"`
	CodecName      string `json:"CodecName"`
	CodecLongName  string `json:"CodecLongName"`
	Profile        string `json:"Profile"`
	Level          string `json:"Level"`
	Duration       string `json:"Duration"`
	Bitrate        string `json:"Bitrate"`
	Width          string `json:"Width"`
	Height         string `json:"Height"`
	Fps            string `json:"Fps"`
	NumFrames      string `json:"NumFrames"`
	PixFmt         string `json:"PixFmt"`
	ColorSpace     string `json:"ColorSpace"`
	ColorRange     string `json:"ColorRange"`
	ColorTransfer  string `json:"ColorTransfer"`
	ColorPrimaries string `json:"ColorPrimaries"`
	Sar            string `json:"Sar"`
	Dar            string `json:"Dar"`
	HasBFrames     string `json:"HasBFrames"`
	FieldOrder     string `json:"FieldOrder"`
	Rotate         string `json:"Rotate"`
	Language       string `json:"Language"`
}

type AudioStream struct {
	Index         string `json:"Index"`
	CodecName     string `json:"CodecName"`
	CodecLongName string `json:"CodecLongName"`
	Profile       string `json:"Profile"`
	Duration      string `json:"Duration"`
	Bitrate       string `json:"Bitrate"`
	SampleRate    string `json:"SampleRate"`
	Channels      string `json:"Channels"`
	ChannelLayout string `json:"ChannelLayout"`
	Language      string `json:"Language"`
}

type SubtitleStream struct {
	Index         string `json:"Index"`
	CodecName     string `json:"CodecName"`
	CodecLongName string `json:"CodecLongName"`
	Language      string `json:"Language"`
}

func round(f float64, digits int) string {
	return strconv.FormatFloat(f, 'f', digits, 64)
}

// ToMediaInfo converts a probe result to the MediaInfo structure.
func (p *ProbeResult) ToMediaInfo() *MediaInfo {
	mi := &MediaInfo{
		Format: FormatInfo{
			FormatName:     p.Format.FormatName,
			FormatLongName: p.Format.FormatLongName,
			Duration:       round(p.Duration(), 3),
			Size:           p.Format.Size,
			Bitrate:        p.Format.BitRate,
			NumStreams:     strconv.Itoa(p.Format.NbStreams),
		},
		Streams: StreamsInfo{
			VideoStreamList:    []VideoStream{},
			AudioStreamList:    []AudioStream{},
			SubtitleStreamList: []SubtitleStream{},
		},
	}
	for i := range p.Streams {
		s := &p.Streams[i]
		lang := s.Tags["language"]
		switch s.CodecType {
		case "video":
			level := ""
			if s.Level > 0 {
				level = strconv.Itoa(s.Level)
			}
			mi.Streams.VideoStreamList = append(mi.Streams.VideoStreamList, VideoStream{
				Index: strconv.Itoa(s.Index), CodecName: s.CodecName, CodecLongName: s.CodecLongName,
				Profile: s.Profile, Level: level, Duration: s.Duration, Bitrate: s.BitRate,
				Width: strconv.Itoa(s.Width), Height: strconv.Itoa(s.Height),
				Fps: round(s.FPS(), 3), NumFrames: s.NbFrames, PixFmt: s.PixFmt,
				ColorSpace: s.ColorSpace, ColorRange: s.ColorRange, ColorTransfer: s.ColorTransfer,
				ColorPrimaries: s.ColorPrimaries, Sar: s.SampleAspectRatio, Dar: s.DisplayAspectRatio,
				HasBFrames: strconv.Itoa(s.HasBFrames), FieldOrder: s.FieldOrder, Rotate: s.Tags["rotate"], Language: lang,
			})
		case "audio":
			mi.Streams.AudioStreamList = append(mi.Streams.AudioStreamList, AudioStream{
				Index: strconv.Itoa(s.Index), CodecName: s.CodecName, CodecLongName: s.CodecLongName,
				Profile: s.Profile, Duration: s.Duration, Bitrate: s.BitRate, SampleRate: s.SampleRate,
				Channels: strconv.Itoa(s.Channels), ChannelLayout: s.ChannelLayout, Language: lang,
			})
		case "subtitle":
			mi.Streams.SubtitleStreamList = append(mi.Streams.SubtitleStreamList, SubtitleStream{
				Index: strconv.Itoa(s.Index), CodecName: s.CodecName, CodecLongName: s.CodecLongName, Language: lang,
			})
		}
	}
	return mi
}

// DurationSeconds returns the container duration as a number.
func (m *MediaInfo) DurationSeconds() float64 {
	if m == nil {
		return 0
	}
	return parseFloat(m.Format.Duration)
}

// FirstVideo returns the first video stream or nil.
func (m *MediaInfo) FirstVideo() *VideoStream {
	if m == nil || len(m.Streams.VideoStreamList) == 0 {
		return nil
	}
	return &m.Streams.VideoStreamList[0]
}

// FirstAudio returns the first audio stream or nil.
func (m *MediaInfo) FirstAudio() *AudioStream {
	if m == nil || len(m.Streams.AudioStreamList) == 0 {
		return nil
	}
	return &m.Streams.AudioStreamList[0]
}
