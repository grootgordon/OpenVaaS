package ffmpeg

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// BuildOptions are the runtime inputs of a transcode.
type BuildOptions struct {
	// Input is the local path of the source file.
	Input string
	// Output is the local path of the output file (the playlist for HLS).
	Output string
	// SegmentPattern is the local path pattern for HLS segments (with %05d).
	SegmentPattern string
	// KeyInfoFile enables HLS AES-128 encryption.
	KeyInfoFile string
	// WatermarkFiles maps a watermark Content (object key) to a local file.
	WatermarkFiles map[string]string
	// Source is the probe result of the input, used for color space and
	// orientation aware scaling. Optional.
	Source *ProbeResult
	// Progress enables machine readable progress on stdout.
	Progress bool
}

// BuildTranscodeArgs renders a transcode template into an ffmpeg argv.
// Arguments are always passed as an argv slice, never through a shell.
func BuildTranscodeArgs(t TranscodeTemplate, o BuildOptions) ([]string, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if o.Input == "" || o.Output == "" {
		return nil, fmt.Errorf("input and output paths are required")
	}
	format := NormalizeFormat(t.Container.Format)
	hasVideo, hasAudio := t.HasVideo(), t.HasAudio()

	args := []string{"-y", "-hide_banner", "-nostdin", "-loglevel", "warning"}
	if o.Progress {
		args = append(args, "-progress", "pipe:1", "-nostats")
	}

	// Input side clipping.
	if tc := t.TransConfig; tc != nil {
		start, hasStart, err := parseTime(tc.Start)
		if err != nil {
			return nil, fmt.Errorf("TransConfig.Start: %w", err)
		}
		end, hasEnd, err := parseTime(tc.End)
		if err != nil {
			return nil, fmt.Errorf("TransConfig.End: %w", err)
		}
		if hasStart {
			args = append(args, "-ss", tc.Start)
		}
		switch {
		case hasStart && hasEnd:
			if end <= start {
				return nil, fmt.Errorf("TransConfig.End must be greater than Start")
			}
			args = append(args, "-t", formatFloat(end-start))
		case hasEnd:
			args = append(args, "-to", tc.End)
		}
	}
	args = append(args, "-i", o.Input)

	var imageWatermarks []Watermark
	for _, w := range t.Watermarks {
		if strings.EqualFold(w.Type, "image") {
			imageWatermarks = append(imageWatermarks, w)
		}
	}
	for _, w := range imageWatermarks {
		path, ok := o.WatermarkFiles[w.Content]
		if !ok {
			return nil, fmt.Errorf("watermark image %q was not staged", w.Content)
		}
		args = append(args, "-loop", "1", "-framerate", firstNonEmpty(t.Video.Fps, "25"), "-i", path)
	}

	videoCopy := hasVideo && isCopyCodec(t.Video.Codec)
	hdrOut := normalizeHDR(t.Video.HDR)
	var maps []string
	if hasVideo {
		chain, colorArgs, err := buildVideoChain(t, o.Source, videoCopy)
		if err != nil {
			return nil, err
		}
		if videoCopy && (chain != "" || len(imageWatermarks) > 0) {
			return nil, fmt.Errorf("filters and watermarks cannot be applied when Video.Codec is Copy")
		}
		if len(imageWatermarks) == 0 {
			maps = append(maps, "0:v:0")
			if chain != "" {
				args = append(args, "-vf", chain)
			}
		} else {
			fc, outLabel := buildComplexGraph(chain, imageWatermarks)
			args = append(args, "-filter_complex", fc)
			maps = append(maps, outLabel)
		}
		args = append(args, videoCodecArgs(t, format)...)
		if hdrOut != "" && !videoCopy {
			// HDR needs 10 bits; this overrides the template's pixel format.
			args = append(args, "-pix_fmt", "yuv420p10le")
		}
		args = append(args, colorArgs...)
		if !videoCopy && t.Video.Fps == "" && isVariableFrameRate(o.Source) {
			// Without a target frame rate a variable frame rate source
			// keeps its timing: no frames dropped or duplicated.
			args = append(args, "-fps_mode", "vfr")
		}
	} else {
		args = append(args, "-vn")
	}
	if hasAudio {
		if strings.EqualFold(strings.TrimSpace(t.Audio.Tracks), "first") {
			maps = append(maps, "0:a:0?")
		} else {
			maps = append(maps, "0:a?") // every audio track
		}
		args = append(args, audioCodecArgs(t, format)...)
	} else {
		args = append(args, "-an")
	}
	for _, m := range maps {
		args = append(args, "-map", m)
	}

	if tc := t.TransConfig; tc != nil && tc.Duration != "" {
		if _, _, err := parseTime(tc.Duration); err != nil {
			return nil, fmt.Errorf("TransConfig.Duration: %w", err)
		}
		args = append(args, "-t", tc.Duration)
	}

	switch format {
	case "hls":
		if o.SegmentPattern == "" {
			return nil, fmt.Errorf("HLS output requires a segment pattern")
		}
		args = append(args, hlsArgs(t, o)...)
	case "mp4", "mov", "m4a":
		args = append(args, "-movflags", "+faststart", "-f", containerFormats[format])
	default:
		args = append(args, "-f", containerFormats[format])
	}
	args = append(args, o.Output)
	return args, nil
}

func hlsArgs(t TranscodeTemplate, o BuildOptions) []string {
	seg := "10"
	segType := "ts"
	playlistType := "vod"
	flags := []string{"independent_segments"}
	if m := t.MuxConfig; m != nil {
		if m.SegmentDuration != "" {
			seg = m.SegmentDuration
		}
		if m.SegmentType != "" {
			segType = strings.ToLower(m.SegmentType)
		}
		if m.PlaylistType != "" {
			playlistType = strings.ToLower(m.PlaylistType)
		}
		if len(m.HlsFlags) > 0 {
			flags = m.HlsFlags
		}
	}
	args := []string{
		"-f", "hls",
		"-hls_time", seg,
		"-hls_playlist_type", playlistType,
		"-hls_list_size", "0",
		"-hls_flags", strings.Join(flags, "+"),
		"-start_number", "0",
	}
	if segType == "fmp4" || segType == "mp4" {
		args = append(args, "-hls_segment_type", "fmp4")
	}
	if o.KeyInfoFile != "" {
		args = append(args, "-hls_key_info_file", o.KeyInfoFile)
	}
	args = append(args, "-hls_segment_filename", o.SegmentPattern)
	return args
}

func isCopyCodec(c string) bool {
	c = strings.ToLower(strings.TrimSpace(c))
	return c == "copy" || c == "pass"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// kbps renders a bitrate in kbps, passing through values that already carry
// a unit ("800k", "1.5m").
func kbps(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	last := s[len(s)-1]
	if last == 'k' || last == 'K' || last == 'm' || last == 'M' {
		return s
	}
	return s + "k"
}

func formatFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// parseTime parses seconds ("10", "10.5") or clock time ("00:01:02.5").
func parseTime(s string) (float64, bool, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f < 0 {
			return 0, false, fmt.Errorf("negative time %q", s)
		}
		return f, true, nil
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0, false, fmt.Errorf("invalid time %q", s)
	}
	var total float64
	for _, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil || v < 0 {
			return 0, false, fmt.Errorf("invalid time %q", s)
		}
		total = total*60 + v
	}
	return total, true, nil
}

// normalizeHDR returns the HDR flavour a template asks for: "", "HDR10" or
// "HLG".
func normalizeHDR(v string) string {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "HDR10":
		return "HDR10"
	case "HLG":
		return "HLG"
	}
	return ""
}

// hdrTransfer returns the HDR flavour of a source ("HDR10" for PQ,
// "HLG" for HLG), or "" for SDR.
func hdrTransfer(src *ProbeResult) string {
	if src == nil {
		return ""
	}
	v := src.Video()
	if v == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(v.ColorTransfer)) {
	case "smpte2084":
		return "HDR10"
	case "arib-std-b67":
		return "HLG"
	}
	return ""
}

// isInterlaced reports whether the source's video is interlaced.
func isInterlaced(src *ProbeResult) bool {
	if src == nil {
		return false
	}
	v := src.Video()
	if v == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v.FieldOrder)) {
	case "tt", "bb", "tb", "bt", "interleaved":
		return true
	}
	return false
}

// isVariableFrameRate reports whether the source's average frame rate
// differs from its nominal one.
func isVariableFrameRate(src *ProbeResult) bool {
	if src == nil {
		return false
	}
	v := src.Video()
	if v == nil {
		return false
	}
	return v.AvgFrameRate != "" && v.RFrameRate != "" && v.AvgFrameRate != v.RFrameRate
}

// buildVideoChain returns the linear video filter chain (deinterlacing,
// HDR tone mapping, rotation, scaling, text watermarks) and the color
// tagging arguments.
func buildVideoChain(t TranscodeTemplate, src *ProbeResult, videoCopy bool) (string, []string, error) {
	v := t.Video
	hdrOut := normalizeHDR(v.HDR)
	hdrIn := hdrTransfer(src)
	if hdrOut != "" && hdrIn == "" && !videoCopy {
		return "", nil, fmt.Errorf("Video.HDR %s needs an HDR source", hdrOut)
	}

	var parts []string
	// Deinterlacing comes first, while the fields are still there.
	if !videoCopy && !isCopyCodec(v.Codec) {
		switch strings.ToLower(strings.TrimSpace(v.Deinterlace)) {
		case "on":
			parts = append(parts, "yadif")
		case "off":
		default: // auto
			if isInterlaced(src) {
				parts = append(parts, "yadif")
			}
		}
	}

	// Rotation, before anything that depends on the frame geometry.
	switch strings.TrimSpace(v.Rotate) {
	case "90":
		parts = append(parts, "transpose=1")
	case "180":
		parts = append(parts, "hflip,vflip")
	case "270":
		parts = append(parts, "transpose=2")
	}

	var colorArgs []string
	keepMatrix := true
	switch {
	case hdrOut != "":
		// HDR in, HDR out: no conversion, keep the tags.
		colorArgs = []string{"-colorspace", "bt2020nc", "-color_primaries", "bt2020", "-color_range", "tv"}
		if hdrOut == "HDR10" {
			colorArgs = append(colorArgs, "-color_trc", "smpte2084")
		} else {
			colorArgs = append(colorArgs, "-color_trc", "arib-std-b67")
		}
		keepMatrix = false
	case hdrIn != "":
		// HDR in, SDR out: tone map to BT.709.
		parts = append(parts, "zscale=t=linear:npl=100", "format=gbrpf32le", "zscale=p=bt709",
			"tonemap=tonemap=hable:desat=0", "zscale=t=bt709:m=bt709:r=tv", "format=yuv420p")
		colorArgs = []string{"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv"}
		keepMatrix = false
	}

	scale, scaleColor := buildScale(t, src)
	if !keepMatrix {
		// The chain above already converted the colors: scale must not
		// convert them a second time.
		scale = stripScaleMatrix(scale)
	} else {
		colorArgs = scaleColor
	}
	if scale != "" {
		parts = append(parts, scale)
	}
	if len(parts) > 0 {
		parts = append(parts, "setsar=1")
	}
	for _, w := range t.Watermarks {
		if strings.EqualFold(w.Type, "text") {
			parts = append(parts, drawtextFilter(w))
		}
	}
	return strings.Join(parts, ","), colorArgs, nil
}

// scaleMatrixOption matches the in/out color matrix options of a scale
// filter (they end at the next option or at the end of the filter).
var scaleMatrixOption = regexp.MustCompile(`:(?:in|out)_color_matrix=[^:,]*`)

// stripScaleMatrix removes the in/out color matrix options from a scale
// filter.
func stripScaleMatrix(scale string) string {
	return scaleMatrixOption.ReplaceAllString(scale, "")
}

func buildScale(t TranscodeTemplate, src *ProbeResult) (string, []string) {
	v := t.Video
	W, H := v.Width, v.Height
	if W == 0 && H == 0 {
		return "", nil
	}
	var srcW, srcH int
	srcCS := ""
	if src != nil {
		if vs := src.Video(); vs != nil {
			srcW, srcH, srcCS = vs.Width, vs.Height, vs.ColorSpace
		}
	}
	matrix, colorArgs := colorMatrix(srcCS, H, srcH)
	even := "scale=trunc(iw/2)*2:trunc(ih/2)*2"

	if W > 0 && H > 0 {
		adj := "pad"
		if t.TransConfig != nil && t.TransConfig.AdjDarMethod != "" {
			adj = strings.ToLower(t.TransConfig.AdjDarMethod)
		}
		switch adj {
		case "stretch":
			return fmt.Sprintf("scale=%d:%d%s", W, H, matrix), colorArgs
		case "crop":
			return fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=increase%s,crop=%d:%d", W, H, matrix, W, H), colorArgs
		case "none":
			return fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease%s,%s", W, H, matrix, even), colorArgs
		default:
			return fmt.Sprintf("scale=w='min(%d,iw)':h='min(%d,ih)':force_original_aspect_ratio=decrease%s,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black",
				W, H, matrix, W, H), colorArgs
		}
	}

	dim, isWidth := W, true
	if W == 0 {
		dim, isWidth = H, false
	}
	mode := strings.ToLower(firstNonEmpty(v.LongMode, v.ShortMode, "auto"))
	landscape := true
	if srcW > 0 && srcH > 0 {
		landscape = srcW >= srcH
	}
	swap := (mode == "long" && !landscape) || (mode == "short" && landscape)
	applyToWidth := isWidth != swap
	if applyToWidth {
		return fmt.Sprintf("scale=%d:-2%s,%s", dim, matrix, even), colorArgs
	}
	return fmt.Sprintf("scale=-2:%d%s,%s", dim, matrix, even), colorArgs
}

// colorMatrix keeps the source matrix for SD output and converts to BT.709
// for HD output, tagging the result so players interpret colors correctly.
func colorMatrix(srcCS string, outH, srcH int) (string, []string) {
	in := normalizeColorSpace(srcCS)
	if in == "" {
		return "", nil
	}
	if outH == 0 {
		outH = srcH
	}
	out := in
	if outH >= 720 && in != "bt709" {
		out = "bt709"
	}
	matrix := ":in_color_matrix=" + in + ":out_color_matrix=" + out
	if out == "bt709" {
		return matrix, []string{"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709"}
	}
	return matrix, nil
}

func normalizeColorSpace(cs string) string {
	switch strings.ToLower(strings.TrimSpace(cs)) {
	case "bt709":
		return "bt709"
	case "bt470bg", "bt601", "smpte170m", "fcc":
		return "smpte170m"
	case "smpte240m":
		return "smpte240m"
	case "bt2020nc", "bt2020c", "bt2020":
		return "bt2020"
	}
	return ""
}

func watermarkPosition(pos string, ox, oy int, wExpr, hExpr, twExpr, thExpr string) (string, string) {
	const margin = 10
	switch strings.ToLower(strings.TrimSpace(pos)) {
	case "topright":
		return fmt.Sprintf("%s-%s-%d-%d", wExpr, twExpr, margin, ox), fmt.Sprintf("%d+%d", margin, oy)
	case "bottomleft":
		return fmt.Sprintf("%d+%d", margin, ox), fmt.Sprintf("%s-%s-%d-%d", hExpr, thExpr, margin, oy)
	case "bottomright":
		return fmt.Sprintf("%s-%s-%d-%d", wExpr, twExpr, margin, ox), fmt.Sprintf("%s-%s-%d-%d", hExpr, thExpr, margin, oy)
	case "center":
		return fmt.Sprintf("(%s-%s)/2+%d", wExpr, twExpr, ox), fmt.Sprintf("(%s-%s)/2+%d", hExpr, thExpr, oy)
	default: // TopLeft
		return fmt.Sprintf("%d+%d", margin, ox), fmt.Sprintf("%d+%d", margin, oy)
	}
}

func enableExpr(w Watermark) string {
	if w.StartTime <= 0 && w.Duration <= 0 {
		return ""
	}
	start := w.StartTime
	if w.Duration > 0 {
		return fmt.Sprintf("enable='between(t,%s,%s)'", formatFloat(start), formatFloat(start+w.Duration))
	}
	return fmt.Sprintf("enable='gte(t,%s)'", formatFloat(start))
}

func drawtextFilter(w Watermark) string {
	x, y := watermarkPosition(w.Position, w.OffsetX, w.OffsetY, "w", "h", "tw", "th")
	color := firstNonEmpty(w.FontColor, "white")
	if w.Opacity > 0 && w.Opacity < 1 && !strings.Contains(color, "@") {
		color = fmt.Sprintf("%s@%s", color, formatFloat(w.Opacity))
	}
	size := w.FontSize
	if size <= 0 {
		size = 24
	}
	text := strings.NewReplacer("\n", " ", "\r", " ", `\`, `\\`, `'`, `\'`, ":", `\:`).Replace(w.Content)
	parts := []string{
		"drawtext=text='" + text + "'",
		"expansion=none",
		"fontcolor=" + color,
		"fontsize=" + strconv.Itoa(size),
		"x=" + x,
		"y=" + y,
	}
	if w.FontFile != "" {
		parts = append(parts, "fontfile="+w.FontFile)
	}
	if e := enableExpr(w); e != "" {
		parts = append(parts, e)
	}
	return strings.Join(parts, ":")
}

// buildComplexGraph builds a filter_complex graph that applies the linear
// chain to the main video and overlays image watermarks. It returns the graph
// and the final output label.
func buildComplexGraph(chain string, images []Watermark) (string, string) {
	var b strings.Builder
	if chain == "" {
		b.WriteString("[0:v]null[v0];")
	} else {
		b.WriteString("[0:v]" + chain + "[v0];")
	}
	prev := "v0"
	for i, w := range images {
		wm := fmt.Sprintf("wm%d", i+1)
		next := fmt.Sprintf("v%d", i+1)
		var prep []string
		prep = append(prep, "format=rgba")
		if w.Opacity > 0 && w.Opacity < 1 {
			prep = append(prep, "colorchannelmixer=aa="+formatFloat(w.Opacity))
		}
		if w.Width > 0 || w.Height > 0 {
			sw, sh := "-2", "-2"
			if w.Width > 0 {
				sw = strconv.Itoa(w.Width)
			}
			if w.Height > 0 {
				sh = strconv.Itoa(w.Height)
			}
			if w.Width > 0 && w.Height > 0 {
				prep = append(prep, fmt.Sprintf("scale=%s:%s:force_original_aspect_ratio=decrease", sw, sh))
			} else {
				prep = append(prep, fmt.Sprintf("scale=%s:%s", sw, sh))
			}
		}
		fmt.Fprintf(&b, "[%d:v]%s[%s];", i+1, strings.Join(prep, ","), wm)
		x, y := watermarkPosition(w.Position, w.OffsetX, w.OffsetY, "W", "H", "w", "h")
		overlay := fmt.Sprintf("overlay=x=%s:y=%s:shortest=1", x, y)
		if e := enableExpr(w); e != "" {
			overlay += ":" + e
		}
		fmt.Fprintf(&b, "[%s][%s]%s[%s];", prev, wm, overlay, next)
		prev = next
	}
	graph := strings.TrimSuffix(b.String(), ";")
	return graph, "[" + prev + "]"
}

func videoCodecArgs(t TranscodeTemplate, format string) []string {
	v := t.Video
	if isCopyCodec(v.Codec) {
		return []string{"-c:v", "copy"}
	}
	codec := strings.ToLower(strings.TrimSpace(v.Codec))
	var enc string
	switch codec {
	case "", "h.264", "h264", "avc", "libx264":
		enc = "libx264"
	case "h.265", "h265", "hevc", "libx265":
		enc = "libx265"
	case "vp9", "libvpx-vp9":
		enc = "libvpx-vp9"
	case "vp8", "libvpx":
		enc = "libvpx"
	case "av1", "libaom-av1":
		enc = "libaom-av1"
	case "mpeg4", "mpeg-4":
		enc = "mpeg4"
	default:
		enc = codec
	}
	args := []string{"-c:v", enc}
	switch enc {
	case "libx264", "libx265":
		if v.Bitrate != "" {
			args = append(args, "-b:v", kbps(v.Bitrate))
		} else {
			args = append(args, "-crf", firstNonEmpty(v.Crf, "23"))
		}
		if v.Maxrate != "" {
			args = append(args, "-maxrate", kbps(v.Maxrate))
		}
		if v.Minrate != "" {
			args = append(args, "-minrate", kbps(v.Minrate))
		}
		if v.Bufsize != "" {
			args = append(args, "-bufsize", kbps(v.Bufsize))
		}
		args = append(args, "-preset", firstNonEmpty(v.Preset, "medium"))
		if v.Profile != "" {
			args = append(args, "-profile:v", strings.ToLower(v.Profile))
		}
		if v.Level != "" {
			args = append(args, "-level:v", v.Level)
		}
		args = append(args, "-pix_fmt", firstNonEmpty(v.PixFmt, "yuv420p"))
		if v.Gop != "" {
			args = append(args, "-g", v.Gop, "-keyint_min", v.Gop)
			if format == "hls" {
				// Fixed GOP so that every segment starts with a keyframe.
				args = append(args, "-sc_threshold", "0")
			}
		}
		if v.Bframes != "" {
			args = append(args, "-bf", v.Bframes)
		}
		if enc == "libx265" && (format == "mp4" || format == "mov" || format == "hls") {
			args = append(args, "-tag:v", "hvc1")
		}
	case "libvpx-vp9", "libvpx":
		if v.Bitrate != "" {
			args = append(args, "-b:v", kbps(v.Bitrate))
		} else {
			args = append(args, "-b:v", "0", "-crf", firstNonEmpty(v.Crf, "32"))
		}
		args = append(args, "-deadline", "good", "-row-mt", "1", "-pix_fmt", firstNonEmpty(v.PixFmt, "yuv420p"))
		if v.Gop != "" {
			args = append(args, "-g", v.Gop)
		}
	case "libaom-av1":
		if v.Bitrate != "" {
			args = append(args, "-b:v", kbps(v.Bitrate))
		} else {
			args = append(args, "-b:v", "0", "-crf", firstNonEmpty(v.Crf, "30"))
		}
		args = append(args, "-cpu-used", "6", "-pix_fmt", firstNonEmpty(v.PixFmt, "yuv420p"))
		if v.Gop != "" {
			args = append(args, "-g", v.Gop)
		}
	case "mpeg4":
		if v.Bitrate != "" {
			args = append(args, "-b:v", kbps(v.Bitrate))
		} else {
			args = append(args, "-q:v", "5")
		}
	default:
		// A specific encoder (a hardware encoder, for example): pass
		// through the options every encoder understands.
		if v.Bitrate != "" {
			args = append(args, "-b:v", kbps(v.Bitrate))
		}
		if v.PixFmt != "" {
			args = append(args, "-pix_fmt", v.PixFmt)
		}
		if v.Gop != "" {
			args = append(args, "-g", v.Gop)
		}
	}
	if v.Fps != "" {
		args = append(args, "-r", v.Fps)
	}
	return args
}

func audioCodecArgs(t TranscodeTemplate, format string) []string {
	a := t.Audio
	if isCopyCodec(a.Codec) {
		return []string{"-c:a", "copy"}
	}
	codec := strings.ToLower(strings.TrimSpace(a.Codec))
	if codec == "" {
		switch format {
		case "webm":
			codec = "opus"
		default:
			codec = "aac"
		}
	}
	var enc, defaultBitrate string
	switch codec {
	case "aac":
		enc, defaultBitrate = "aac", "128k"
	case "mp3":
		enc, defaultBitrate = "libmp3lame", "128k"
	case "ac3":
		enc, defaultBitrate = "ac3", "192k"
	case "opus":
		enc, defaultBitrate = "libopus", "96k"
	case "vorbis":
		enc, defaultBitrate = "libvorbis", "128k"
	default:
		enc, defaultBitrate = codec, "128k"
	}
	args := []string{"-c:a", enc, "-b:a", kbps(firstNonEmpty(a.Bitrate, defaultBitrate))}
	if a.Profile != "" {
		args = append(args, "-profile:a", a.Profile)
	}
	if a.SampleRate != "" {
		args = append(args, "-ar", a.SampleRate)
	}
	if a.Channels != "" {
		args = append(args, "-ac", a.Channels)
	}
	return args
}
