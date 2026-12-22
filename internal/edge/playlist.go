package edge

import (
	"strings"

	"github.com/grootgordon/OpenVaaS/pkg/hlsutil"
)

// extraURITags are the tags carrying a URI attribute that
// hlsutil.RewriteURIs does not cover (alternative renditions and iframe
// playlists). They are rewritten by a second pass; the rewrite is
// idempotent, so it does not matter which pass sees a line first.
var extraURITags = []string{"#EXT-X-MEDIA:", "#EXT-X-I-FRAME-STREAM-INF:"}

// rewriteURIs appends the encoded extra parameters to every relative URI
// of a playlist (segments, variants and the URI of tags such as
// #EXT-X-KEY, #EXT-X-MAP, #EXT-X-MEDIA and #EXT-X-I-FRAME-STREAM-INF).
// Existing query strings are preserved; stale auth parameters are
// replaced. Absolute URIs are left alone.
func rewriteURIs(body []byte, extra string) []byte {
	rewrite := func(uri string, isKey bool) string {
		if uri == "" || hasScheme(uri) {
			return uri
		}
		rest, fragment, _ := strings.Cut(uri, "#")
		base, rawQuery, _ := strings.Cut(rest, "?")
		var kept []string
		for _, part := range strings.Split(rawQuery, "&") {
			if part == "" || strings.HasPrefix(part, "auth_key=") || strings.HasPrefix(part, "auth_path=") {
				continue
			}
			kept = append(kept, part)
		}
		kept = append(kept, extra)
		out := base + "?" + strings.Join(kept, "&")
		if fragment != "" {
			out += "#" + fragment
		}
		return out
	}
	out := hlsutil.RewriteURIs(body, rewrite)

	text := string(out)
	crlf := strings.Contains(text, "\r\n")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		matched := false
		for _, tag := range extraURITags {
			if strings.HasPrefix(trimmed, tag) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if rewritten := rewriteTagURI(line, rewrite); rewritten != line {
			lines[i] = rewritten
			changed = true
		}
	}
	if !changed {
		return out
	}
	joined := strings.Join(lines, "\n")
	if crlf {
		joined = strings.ReplaceAll(joined, "\n", "\r\n")
	}
	return []byte(joined)
}

// rewriteTagURI rewrites the URI="..." attribute of a tag line.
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
	if hasScheme(uri) {
		return line
	}
	return line[:start] + rewrite(uri, true) + line[start+end:]
}
