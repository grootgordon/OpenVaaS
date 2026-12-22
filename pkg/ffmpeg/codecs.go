package ffmpeg

import (
	"fmt"
	"strings"
)

// CodecsAttribute renders the RFC 6381 CODECS attribute of a probed
// output for an HLS master playlist: the video codec and every audio
// codec, for example "avc1.64001f,mp4a.40.2". An empty string is returned
// when nothing is known.
func CodecsAttribute(pr *ProbeResult) string {
	if pr == nil {
		return ""
	}
	var parts []string
	if v := pr.Video(); v != nil {
		if c := videoCodecsString(v); c != "" {
			parts = append(parts, c)
		}
	}
	for _, s := range pr.Streams {
		if s.CodecType == "audio" {
			if c := audioCodecsString(&s); c != "" {
				parts = append(parts, c)
			}
		}
	}
	return strings.Join(parts, ",")
}

func videoCodecsString(v *ProbeStream) string {
	switch strings.ToLower(v.CodecName) {
	case "h264":
		profile := h264ProfileHex(v.Profile)
		level := v.Level
		if level <= 0 {
			level = 31 // 3.1, the common HD level
		}
		return fmt.Sprintf("avc1.%s00%02x", profile, level)
	case "hevc", "h265":
		level := v.Level
		if level <= 0 {
			level = 93 // 3.1
		}
		// hvc1.<profile>.<compat>.<tier><level>.<constraints>
		return fmt.Sprintf("hvc1.1.6.L%d.B0", level)
	case "vp9":
		return "vp09.00.10.08"
	case "vp8":
		return "vp8"
	case "av1":
		return "av01.0.04M.08"
	case "mpeg4":
		return "mp4v.20.9"
	}
	return ""
}

// h264ProfileHex maps an ffprobe profile name to the profile_idc byte.
func h264ProfileHex(profile string) string {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "baseline", "constrained baseline":
		return "42"
	case "main":
		return "4d"
	case "high":
		return "64"
	case "high 10", "high 10 intra":
		return "6e"
	case "high 4:2:2", "high 4:2:2 intra":
		return "7a"
	case "high 4:4:4 predictive", "high 4:4:4 intra":
		return "f4"
	}
	return "4d" // Main
}

func audioCodecsString(a *ProbeStream) string {
	switch strings.ToLower(a.CodecName) {
	case "aac":
		switch strings.ToLower(strings.TrimSpace(a.Profile)) {
		case "he-aac", "he-aacv2":
			return "mp4a.40.5"
		}
		return "mp4a.40.2"
	case "mp3":
		return "mp4a.40.34"
	case "ac3":
		return "ac-3"
	case "eac3":
		return "ec-3"
	case "opus":
		return "Opus"
	case "vorbis":
		return "vorbis"
	case "flac":
		return "fLaC"
	}
	return ""
}
