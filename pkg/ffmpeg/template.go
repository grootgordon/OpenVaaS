// Package ffmpeg wraps the ffmpeg and ffprobe command line tools: template
// types modelled after Alibaba Cloud MPS, argument construction, process
// execution with progress reporting, and media probing.
package ffmpeg

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// NewID returns a short random identifier (used for unique names).
func NewID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}

// TranscodeTemplate describes a transcode preset. The JSON shape follows the
// Alibaba Cloud MPS transcode template (Container.Format, Video.*, Audio.*,
// TransConfig.*, MuxConfig.*, Watermarks[*]) so that templates are portable.
type TranscodeTemplate struct {
	Container   Container    `json:"Container"`
	Video       Video        `json:"Video,omitempty"`
	Audio       Audio        `json:"Audio,omitempty"`
	TransConfig *TransConfig `json:"TransConfig,omitempty"`
	MuxConfig   *MuxConfig   `json:"MuxConfig,omitempty"`
	Watermarks  []Watermark  `json:"Watermarks,omitempty"`
}

type Container struct {
	// Format: mp4 | hls | flv | mkv | webm | mov | ts | mp3 | m4a | aac | wav
	Format string `json:"Format"`
}

type Video struct {
	// Codec: H.264 | H.265 | VP9 | VP8 | AV1 | MPEG4 | Copy | None
	Codec string `json:"Codec,omitempty"`
	// Profile: baseline | main | high | high10 | ... (encoder specific)
	Profile string `json:"Profile,omitempty"`
	Level   string `json:"Level,omitempty"`
	// Bitrate in kbps, e.g. "800".
	Bitrate string `json:"Bitrate,omitempty"`
	// Crf: constant rate factor (used when Bitrate is empty).
	Crf string `json:"Crf,omitempty"`
	// Width / Height in pixels. 0 keeps the source dimension.
	Width  int `json:"Width,omitempty"`
	Height int `json:"Height,omitempty"`
	// LongMode / ShortMode: auto | long | short. They select which side a
	// single given dimension applies to.
	LongMode  string `json:"LongMode,omitempty"`
	ShortMode string `json:"ShortMode,omitempty"`
	// Fps: frame rate, e.g. "25" or "29.97".
	Fps string `json:"Fps,omitempty"`
	// Gop: keyframe interval in frames.
	Gop string `json:"Gop,omitempty"`
	// Preset: encoder speed preset (x264/x265).
	Preset  string `json:"Preset,omitempty"`
	PixFmt  string `json:"PixFmt,omitempty"`
	Bufsize string `json:"Bufsize,omitempty"`
	Maxrate string `json:"Maxrate,omitempty"`
	Minrate string `json:"Minrate,omitempty"`
	Bframes string `json:"Bframes,omitempty"`
	// Rotate: auto | 90 | 180 | 270
	Rotate string `json:"Rotate,omitempty"`
	// Deinterlace: auto (default; deinterlace when the source is
	// interlaced) | on | off.
	Deinterlace string `json:"Deinterlace,omitempty"`
	// HDR: empty for an SDR output (an HDR source is tone mapped to
	// BT.709) | HDR10 | HLG (keep the source's HDR and its tags; needs a
	// 10-bit capable encoder).
	HDR string `json:"HDR,omitempty"`
	// Remove: drop the video stream (audio only output).
	Remove bool `json:"Remove,omitempty"`
}

type Audio struct {
	// Codec: AAC | MP3 | AC3 | Opus | Copy | None
	Codec string `json:"Codec,omitempty"`
	// Profile: aac_low | aac_he | ...
	Profile    string `json:"Profile,omitempty"`
	Bitrate    string `json:"Bitrate,omitempty"` // kbps
	SampleRate string `json:"SampleRate,omitempty"`
	Channels   string `json:"Channels,omitempty"`
	// Tracks: all (default; every audio track of the source is kept) |
	// first (only the first track).
	Tracks string `json:"Tracks,omitempty"`
	// Remove: drop the audio stream.
	Remove bool `json:"Remove,omitempty"`
}

type TransConfig struct {
	// AdjDarMethod: pad (default) | crop | stretch | none
	AdjDarMethod string `json:"AdjDarMethod,omitempty"`
	// Duration: output duration limit in seconds.
	Duration string `json:"Duration,omitempty"`
	// Start / End: clip range in seconds (or HH:MM:SS).
	Start string `json:"Start,omitempty"`
	End   string `json:"End,omitempty"`
	// Encryption: HLS AES-128 encryption.
	Encryption *Encryption `json:"Encryption,omitempty"`
}

type Encryption struct {
	// Type: AES128 (only supported type)
	Type string `json:"Type"`
	// Key: base64 encoded 16 byte content key.
	Key string `json:"Key"`
	// KeyFile: file name written next to the playlist and referenced by the
	// #EXT-X-KEY URI (relative URI).
	KeyFile string `json:"KeyFile,omitempty"`
	// IV: optional hex initialization vector.
	IV string `json:"IV,omitempty"`
}

type MuxConfig struct {
	// SegmentDuration in seconds (HLS), default 10.
	SegmentDuration string `json:"SegmentDuration,omitempty"`
	// SegmentType: ts (default) | fmp4
	SegmentType string `json:"SegmentType,omitempty"`
	// PlaylistType: vod (default) | event
	PlaylistType string `json:"PlaylistType,omitempty"`
	// HlsFlags: overrides the default "independent_segments".
	HlsFlags []string `json:"HlsFlags,omitempty"`
}

type Watermark struct {
	// TemplateID optionally references a stored watermark template.
	TemplateID openapi.FlexInt64 `json:"TemplateId,omitempty"`
	// Type: Text | Image
	Type string `json:"Type"`
	// Content: the text, or the object key of the image inside the job's bucket.
	Content   string  `json:"Content"`
	Position  string  `json:"Position,omitempty"` // TopLeft | TopRight | BottomLeft | BottomRight | Center
	OffsetX   int     `json:"OffsetX,omitempty"`
	OffsetY   int     `json:"OffsetY,omitempty"`
	Opacity   float64 `json:"Opacity,omitempty"` // 0..1, default 1
	Width     int     `json:"Width,omitempty"`   // image width
	Height    int     `json:"Height,omitempty"`  // image height
	FontSize  int     `json:"FontSize,omitempty"`
	FontColor string  `json:"FontColor,omitempty"`
	FontFile  string  `json:"FontFile,omitempty"`
	// StartTime / Duration in seconds; 0 means the whole video.
	StartTime float64 `json:"StartTime,omitempty"`
	Duration  float64 `json:"Duration,omitempty"`
}

// ParseTranscodeTemplate decodes a template from JSON and validates it.
func ParseTranscodeTemplate(raw string) (TranscodeTemplate, error) {
	var t TranscodeTemplate
	if err := json.Unmarshal([]byte(raw), &t); err != nil {
		return t, fmt.Errorf("invalid transcode template JSON: %w", err)
	}
	if err := t.Validate(); err != nil {
		return t, err
	}
	return t, nil
}

var containerFormats = map[string]string{
	"mp4": "mp4", "hls": "hls", "m3u8": "hls", "flv": "flv", "mkv": "matroska",
	"webm": "webm", "mov": "mov", "ts": "mpegts", "mp3": "mp3", "m4a": "ipod",
	"aac": "adts", "wav": "wav",
}

var audioOnlyFormats = map[string]bool{"mp3": true, "m4a": true, "aac": true, "wav": true}

// NormalizeFormat lowercases and canonicalizes a container format name.
func NormalizeFormat(f string) string {
	f = strings.ToLower(strings.TrimSpace(f))
	if f == "m3u8" {
		return "hls"
	}
	return f
}

// Validate checks the template for consistency.
func (t TranscodeTemplate) Validate() error {
	f := NormalizeFormat(t.Container.Format)
	if f == "" {
		return fmt.Errorf("Container.Format is required")
	}
	if _, ok := containerFormats[f]; !ok {
		return fmt.Errorf("Container.Format %q is not supported (supported: mp4, hls, flv, mkv, webm, mov, ts, mp3, m4a, aac, wav)", t.Container.Format)
	}
	if t.Video.Width < 0 || t.Video.Height < 0 {
		return fmt.Errorf("Video.Width/Height must not be negative")
	}
	if t.Video.Width%2 == 1 || t.Video.Height%2 == 1 {
		return fmt.Errorf("Video.Width/Height must be even numbers")
	}
	for name, v := range map[string]string{
		"Video.Bitrate": t.Video.Bitrate, "Video.Crf": t.Video.Crf, "Video.Gop": t.Video.Gop,
		"Video.Bufsize": t.Video.Bufsize, "Video.Maxrate": t.Video.Maxrate, "Video.Minrate": t.Video.Minrate,
		"Video.Bframes": t.Video.Bframes, "Audio.Bitrate": t.Audio.Bitrate, "Audio.SampleRate": t.Audio.SampleRate,
		"Audio.Channels": t.Audio.Channels,
	} {
		if v == "" {
			continue
		}
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return fmt.Errorf("%s %q is not a number", name, v)
		}
	}
	if t.Video.Fps != "" && !isRate(t.Video.Fps) {
		return fmt.Errorf("Video.Fps %q is not a valid frame rate", t.Video.Fps)
	}
	switch strings.ToLower(strings.TrimSpace(t.Video.Deinterlace)) {
	case "", "auto", "on", "off":
	default:
		return fmt.Errorf("Video.Deinterlace %q must be auto, on or off", t.Video.Deinterlace)
	}
	switch strings.ToUpper(strings.TrimSpace(t.Video.HDR)) {
	case "", "SDR", "HDR10", "HLG":
	default:
		return fmt.Errorf("Video.HDR %q must be HDR10 or HLG", t.Video.HDR)
	}
	switch strings.ToLower(strings.TrimSpace(t.Audio.Tracks)) {
	case "", "all", "first":
	default:
		return fmt.Errorf("Audio.Tracks %q must be all or first", t.Audio.Tracks)
	}
	if t.MuxConfig != nil {
		if d := t.MuxConfig.SegmentDuration; d != "" {
			if v, err := strconv.ParseFloat(d, 64); err != nil || v <= 0 {
				return fmt.Errorf("MuxConfig.SegmentDuration %q is not a positive number", d)
			}
		}
	}
	if t.TransConfig != nil && t.TransConfig.Encryption != nil {
		e := t.TransConfig.Encryption
		if !strings.EqualFold(e.Type, "AES128") {
			return fmt.Errorf("TransConfig.Encryption.Type %q is not supported (AES128 only)", e.Type)
		}
		if f != "hls" {
			return fmt.Errorf("encryption is only supported for HLS output")
		}
		if e.Key == "" {
			return fmt.Errorf("TransConfig.Encryption.Key is required")
		}
	}
	for i, w := range t.Watermarks {
		if w.TemplateID.Int64() != 0 && w.Type == "" {
			continue // resolved from a watermark template by the service
		}
		switch strings.ToLower(w.Type) {
		case "text":
			if w.Content == "" {
				return fmt.Errorf("Watermarks.%d.Content is required for text watermarks", i+1)
			}
		case "image":
			if w.Content == "" {
				return fmt.Errorf("Watermarks.%d.Content (image object key) is required for image watermarks", i+1)
			}
		default:
			return fmt.Errorf("Watermarks.%d.Type must be Text or Image", i+1)
		}
		if w.Opacity < 0 || w.Opacity > 1 {
			return fmt.Errorf("Watermarks.%d.Opacity must be between 0 and 1", i+1)
		}
	}
	return nil
}

func isRate(s string) bool {
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return true
	}
	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return false
	}
	a, err1 := strconv.ParseFloat(parts[0], 64)
	b, err2 := strconv.ParseFloat(parts[1], 64)
	return err1 == nil && err2 == nil && b > 0 && a > 0
}

// HasVideo reports whether the output contains a video stream.
func (t TranscodeTemplate) HasVideo() bool {
	if audioOnlyFormats[NormalizeFormat(t.Container.Format)] {
		return false
	}
	return !t.Video.Remove && !strings.EqualFold(t.Video.Codec, "None")
}

// HasAudio reports whether the output contains an audio stream.
func (t TranscodeTemplate) HasAudio() bool {
	return !t.Audio.Remove && !strings.EqualFold(t.Audio.Codec, "None")
}

// OutputExtension returns the file extension for the container format.
func (t TranscodeTemplate) OutputExtension() string {
	switch NormalizeFormat(t.Container.Format) {
	case "hls":
		return ".m3u8"
	case "mkv":
		return ".mkv"
	case "mov":
		return ".mov"
	case "ts":
		return ".ts"
	case "m4a":
		return ".m4a"
	default:
		return "." + NormalizeFormat(t.Container.Format)
	}
}

// SnapshotTemplate describes a snapshot or sprite preset (Alibaba Cloud MPS
// SnapshotConfig shape).
type SnapshotTemplate struct {
	// Type: Normal | Sprite
	Type string `json:"Type,omitempty"`
	// Count: number of snapshots (Normal). 0 means use Interval.
	Count int `json:"Count,omitempty"`
	// Interval: seconds between snapshots (Normal and Sprite).
	Interval float64 `json:"Interval,omitempty"`
	// Times: explicit snapshot times in seconds (Normal).
	Times []float64 `json:"Times,omitempty"`
	// StartTime / EndTime limit the snapshot range.
	StartTime float64 `json:"StartTime,omitempty"`
	EndTime   float64 `json:"EndTime,omitempty"`
	// Width / Height: 0 keeps the source size.
	Width  int `json:"Width,omitempty"`
	Height int `json:"Height,omitempty"`
	// Format: jpg (default) | png
	Format string `json:"Format,omitempty"`
	// Sprite layout.
	Rows int `json:"Rows,omitempty"`
	Cols int `json:"Cols,omitempty"`
	// ScaleType: keep (default) | stretch
	ScaleType string `json:"ScaleType,omitempty"`
}

func (s SnapshotTemplate) Normalize() SnapshotTemplate {
	if s.Type == "" {
		s.Type = "Normal"
	}
	if s.Format == "" {
		s.Format = "jpg"
	}
	if s.Interval <= 0 {
		s.Interval = 1
	}
	return s
}

func (s SnapshotTemplate) Validate() error {
	switch strings.ToLower(s.Type) {
	case "normal", "sprite":
	default:
		return fmt.Errorf("snapshot Type %q must be Normal or Sprite", s.Type)
	}
	switch strings.ToLower(s.Format) {
	case "jpg", "jpeg", "png":
	default:
		return fmt.Errorf("snapshot Format %q must be jpg or png", s.Format)
	}
	if s.Count < 0 || s.Rows < 0 || s.Cols < 0 {
		return fmt.Errorf("snapshot Count/Rows/Cols must not be negative")
	}
	if s.Width < 0 || s.Height < 0 || s.Width%2 == 1 || s.Height%2 == 1 {
		return fmt.Errorf("snapshot Width/Height must be non-negative even numbers")
	}
	return nil
}
