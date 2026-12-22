// Package hlsutil parses and rewrites HLS playlists (RFC 8216).
package hlsutil

import (
	"fmt"
	"strconv"
	"strings"
)

// Variant is one entry of a master playlist.
type Variant struct {
	URI        string
	Bandwidth  int
	Resolution string
	FrameRate  float64
	Codecs     string
}

// ParseAttributes parses an HLS attribute list such as
// BANDWIDTH=1280000,RESOLUTION=1280x720,CODECS="avc1.4d401f,mp4a.40.2".
func ParseAttributes(s string) map[string]string {
	out := map[string]string{}
	i := 0
	for i < len(s) {
		// key
		start := i
		for i < len(s) && s[i] != '=' && s[i] != ',' {
			i++
		}
		if i >= len(s) || s[i] == ',' {
			i++
			continue
		}
		key := strings.TrimSpace(s[start:i])
		i++ // skip '='
		var val strings.Builder
		if i < len(s) && s[i] == '"' {
			i++
			for i < len(s) && s[i] != '"' {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				val.WriteByte(s[i])
				i++
			}
			i++ // skip closing quote
			for i < len(s) && s[i] != ',' {
				i++
			}
		} else {
			for i < len(s) && s[i] != ',' {
				val.WriteByte(s[i])
				i++
			}
		}
		i++ // skip ','
		if key != "" {
			out[key] = val.String()
		}
	}
	return out
}

func isTag(line, tag string) bool {
	return strings.HasPrefix(line, "#"+tag+":") || line == "#"+tag
}

// ParseMaster returns the variants of a master playlist.
func ParseMaster(playlist []byte) ([]Variant, error) {
	lines := strings.Split(strings.ReplaceAll(string(playlist), "\r\n", "\n"), "\n")
	var out []Variant
	var pending *Variant
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if isTag(line, "EXT-X-STREAM-INF") {
			attrs := ParseAttributes(line[len("#EXT-X-STREAM-INF:"):])
			v := Variant{
				Bandwidth:  atoiDefault(attrs["BANDWIDTH"], 0),
				Resolution: attrs["RESOLUTION"],
				Codecs:     attrs["CODECS"],
			}
			if fr, err := strconv.ParseFloat(attrs["FRAME-RATE"], 64); err == nil {
				v.FrameRate = fr
			}
			pending = &v
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if pending != nil {
			pending.URI = line
			out = append(out, *pending)
			pending = nil
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("hlsutil: no variants found in master playlist")
	}
	return out, nil
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return v
}

// MediaInfo summarizes a media playlist.
type MediaInfo struct {
	Segments       int
	TargetDuration int
	EndList        bool
	TotalDuration  float64
}

// ParseMedia summarizes a media playlist.
func ParseMedia(playlist []byte) MediaInfo {
	lines := strings.Split(strings.ReplaceAll(string(playlist), "\r\n", "\n"), "\n")
	var info MediaInfo
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
		case line == "#EXT-X-ENDLIST":
			info.EndList = true
		case isTag(line, "EXT-X-TARGETDURATION"):
			info.TargetDuration = atoiDefault(strings.TrimSpace(line[len("#EXT-X-TARGETDURATION:"):]), 0)
		case isTag(line, "EXTINF"):
			v := strings.TrimSuffix(strings.TrimSpace(line[len("#EXTINF:"):]), ",")
			if i := strings.IndexByte(v, ','); i >= 0 {
				v = v[:i]
			}
			if d, err := strconv.ParseFloat(v, 64); err == nil {
				info.TotalDuration += d
			}
			info.Segments++
		}
	}
	return info
}

// uriTags are the playlist tags that carry a resource URI attribute.
var uriTags = []string{
	"#EXT-X-KEY:",                // encryption key
	"#EXT-X-MAP:",                // initialization segment
	"#EXT-X-MEDIA:",              // alternative audio / subtitle renditions
	"#EXT-X-I-FRAME-STREAM-INF:", // trick-play playlists
}

func hasURITag(line string) bool {
	for _, tag := range uriTags {
		if strings.HasPrefix(line, tag) {
			return true
		}
	}
	return false
}

// RewriteURIs rewrites every resource URI in a playlist. Segment and variant
// URIs are passed with isKey=false; URIs inside the tags listed in uriTags
// with isKey=true. Tag lines, ordering and line structure are preserved and
// absolute URIs are never touched. Whether running the function twice over
// one playlist is idempotent depends on the rewrite function: it must
// replace its own parameters rather than append them again.
func RewriteURIs(playlist []byte, rewrite func(uri string, isKey bool) string) []byte {
	text := string(playlist)
	crlf := strings.Contains(text, "\r\n")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
		case hasURITag(line):
			lines[i] = rewriteTagURI(raw, rewrite)
		case strings.HasPrefix(line, "#"):
		default:
			lines[i] = rewrite(line, false)
		}
	}
	out := strings.Join(lines, "\n")
	if crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return []byte(out)
}

// rewriteTagURI rewrites the URI="..." attribute of a tag line, leaving
// absolute URIs untouched.
func rewriteTagURI(line string, rewrite func(uri string, isKey bool) string) string {
	const key = `URI="`
	start := strings.Index(line, key)
	if start < 0 {
		return line
	}
	start += len(key)
	end := strings.IndexByte(line[start:], '"')
	if end < 0 {
		return line
	}
	uri := line[start : start+end]
	if isAbsolute(uri) {
		return line
	}
	return line[:start] + rewrite(uri, true) + line[start+end:]
}

func isAbsolute(uri string) bool {
	return strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") || strings.HasPrefix(uri, "//")
}

// BuildMaster renders a master playlist for the given variants.
func BuildMaster(variants []Variant) []byte {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	for _, v := range variants {
		b.WriteString("#EXT-X-STREAM-INF:BANDWIDTH=" + strconv.Itoa(v.Bandwidth))
		if v.Resolution != "" {
			b.WriteString(",RESOLUTION=" + v.Resolution)
		}
		if v.FrameRate > 0 {
			b.WriteString(",FRAME-RATE=" + strconv.FormatFloat(v.FrameRate, 'f', 3, 64))
		}
		if v.Codecs != "" {
			b.WriteString(",CODECS=\"" + v.Codecs + "\"")
		}
		b.WriteByte('\n')
		b.WriteString(v.URI)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}
