package edge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

var (
	errNotFound     = errors.New("edge: origin object not found")
	errNotModified  = errors.New("edge: origin object not modified")
	errInvalidRange = errors.New("edge: invalid range")
)

// originRequest describes one origin fetch.
type originRequest struct {
	key      string // object key (oss origins)
	urlPath  string // request path, used by self origins
	rawQuery string // request query, used by self origins
	etag     string // conditional fetch when set
	rng      *storage.ByteRange
	head     bool // only the object metadata is needed
}

// originResponse is the result of an origin fetch.
type originResponse struct {
	body         io.ReadCloser
	info         storage.ObjectInfo
	partial      bool   // the origin answered a range request with 206
	contentRange string // Content-Range as sent by a self origin
}

// openOrigin fetches an object from the origin of a domain.
func (s *Server) openOrigin(ctx context.Context, d *domain, req originRequest) (originResponse, error) {
	if strings.EqualFold(d.OriginType, "self") {
		return s.openSelfOrigin(ctx, d, req)
	}
	if !strings.EqualFold(d.OriginType, "oss") {
		return originResponse{}, fmt.Errorf("edge: unknown origin type %q", d.OriginType)
	}
	store, err := s.stores.Get(d.Store)
	if err != nil {
		return originResponse{}, err
	}
	if req.head {
		info, err := store.Head(ctx, d.Bucket, req.key)
		if err != nil {
			return originResponse{}, mapOriginError(err)
		}
		if info.ContentType == "" {
			info.ContentType = storage.ContentTypeFor(req.key)
		}
		return originResponse{body: io.NopCloser(strings.NewReader("")), info: info}, nil
	}
	rc, info, err := store.Get(ctx, d.Bucket, req.key, storage.GetOptions{IfNoneMatch: req.etag, Range: req.rng})
	if err != nil {
		return originResponse{info: info}, mapOriginError(err)
	}
	if info.ContentType == "" {
		info.ContentType = storage.ContentTypeFor(req.key)
	}
	out := originResponse{body: rc, info: info, partial: req.rng != nil}
	if req.rng != nil {
		out.contentRange = contentRangeFor(req.rng, info.Size)
	}
	return out, nil
}

func mapOriginError(err error) error {
	switch {
	case errors.Is(err, storage.ErrNotModified):
		return errNotModified
	case errors.Is(err, storage.ErrNotFound):
		return errNotFound
	case errors.Is(err, storage.ErrInvalidRange):
		return errInvalidRange
	}
	return err
}

// contentRangeFor renders the Content-Range header of a resolved range.
func contentRangeFor(r *storage.ByteRange, size int64) string {
	start, end, ok := resolveByteRange(r, size)
	if !ok {
		return "bytes */" + strconv.FormatInt(size, 10)
	}
	return "bytes " + strconv.FormatInt(start, 10) + "-" + strconv.FormatInt(end, 10) + "/" + strconv.FormatInt(size, 10)
}

func (s *Server) openSelfOrigin(ctx context.Context, d *domain, or originRequest) (originResponse, error) {
	if d.originBad {
		return originResponse{}, fmt.Errorf("edge: invalid origin address %q", d.OriginAddress)
	}
	u := *d.originURL
	u.Path = d.originURL.Path + or.urlPath
	u.RawPath = ""
	if or.rawQuery != "" {
		u.RawQuery = or.rawQuery
	}
	method := http.MethodGet
	if or.head {
		method = http.MethodHead
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return originResponse{}, err
	}
	req.Host = d.originURL.Host
	req.Header.Set("User-Agent", "openvaas-edge")
	if or.etag != "" {
		req.Header.Set("If-None-Match", `"`+strings.Trim(or.etag, `"`)+`"`)
	}
	if or.rng != nil {
		req.Header.Set("Range", rangeHeader(or.rng))
	}
	resp, err := s.originClient.Do(req)
	if err != nil {
		return originResponse{}, fmt.Errorf("edge: origin request failed")
	}
	info := storage.ObjectInfo{Key: strings.TrimPrefix(or.urlPath, "/")}
	out := originResponse{body: resp.Body, info: info}
	switch {
	case resp.StatusCode == http.StatusNotModified:
		resp.Body.Close()
		return originResponse{info: info}, errNotModified
	case resp.StatusCode == http.StatusNotFound:
		resp.Body.Close()
		return originResponse{info: info}, errNotFound
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		resp.Body.Close()
		return originResponse{info: info}, errInvalidRange
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
	default:
		resp.Body.Close()
		return originResponse{info: info}, fmt.Errorf("edge: origin returned status %d", resp.StatusCode)
	}
	info.ETag = normalizeETag(resp.Header.Get("ETag"))
	info.ContentType = resp.Header.Get("Content-Type")
	if info.ContentType == "" {
		info.ContentType = storage.ContentTypeFor(info.Key)
	}
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			info.LastModified = t
		}
	}
	info.Size = resp.ContentLength
	out.partial = resp.StatusCode == http.StatusPartialContent
	out.contentRange = resp.Header.Get("Content-Range")
	if cr := out.contentRange; cr != "" {
		if total, ok := parseContentRangeTotal(cr); ok {
			info.Size = total
		}
	}
	out.info = info
	return out, nil
}

// normalizeETag strips the quoting and weakness marker of an ETag value.
func normalizeETag(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "W/")
	return strings.Trim(v, `"`)
}

// parseContentRangeTotal extracts the instance length of "bytes a-b/total".
func parseContentRangeTotal(v string) (int64, bool) {
	i := strings.LastIndexByte(v, '/')
	if i < 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v[i+1:]), 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func rangeHeader(r *storage.ByteRange) string {
	if r.Start < 0 {
		return "bytes=-" + strconv.FormatInt(-r.Start, 10)
	}
	if r.End < 0 {
		return "bytes=" + strconv.FormatInt(r.Start, 10) + "-"
	}
	return "bytes=" + strconv.FormatInt(r.Start, 10) + "-" + strconv.FormatInt(r.End, 10)
}

// etagMatches reports whether an If-None-Match header matches an ETag.
func etagMatches(header, etag string) bool {
	if header == "" || etag == "" {
		return false
	}
	etag = normalizeETag(etag)
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "*" || normalizeETag(part) == etag {
			return true
		}
	}
	return false
}

// rangeSpec is a parsed Range header: either a suffix range (the last
// -Start bytes) or an explicit range whose End is -1 when open ended.
type rangeSpec struct {
	start, end int64
	suffix     bool
}

// parseRangeHeader parses a Range header. present is false when the
// header is absent or must be ignored (other units, multi-range requests
// and invalid syntax all fall back to the full representation).
func parseRangeHeader(header string) (spec rangeSpec, present bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return spec, false
	}
	eq := strings.IndexByte(header, '=')
	if eq < 0 || !strings.EqualFold(strings.TrimSpace(header[:eq]), "bytes") {
		return spec, false
	}
	v := strings.TrimSpace(header[eq+1:])
	if v == "" || strings.Contains(v, ",") {
		return spec, false
	}
	dash := strings.IndexByte(v, '-')
	if dash < 0 {
		return spec, false
	}
	startStr := strings.TrimSpace(v[:dash])
	endStr := strings.TrimSpace(v[dash+1:])
	if startStr == "" {
		if !isDigits(endStr) {
			return spec, false
		}
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil {
			return spec, false
		}
		return rangeSpec{start: -n, end: -1, suffix: true}, true
	}
	if !isDigits(startStr) || (endStr != "" && !isDigits(endStr)) {
		return spec, false
	}
	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil {
		return spec, false
	}
	end := int64(-1)
	if endStr != "" {
		if end, err = strconv.ParseInt(endStr, 10, 64); err != nil || end < start {
			return spec, false
		}
	}
	return rangeSpec{start: start, end: end}, true
}

// resolve clamps a range against an object size.
func (sp rangeSpec) resolve(size int64) (start, end int64, ok bool) {
	if size <= 0 {
		return 0, 0, false
	}
	if sp.suffix {
		n := -sp.start
		if n <= 0 {
			return 0, 0, false
		}
		if n > size {
			n = size
		}
		return size - n, size - 1, true
	}
	if sp.start >= size {
		return 0, 0, false
	}
	end = sp.end
	if end < 0 || end > size-1 {
		end = size - 1
	}
	return sp.start, end, true
}

// resolveByteRange clamps a storage range against an object size.
func resolveByteRange(r *storage.ByteRange, size int64) (start, end int64, ok bool) {
	if r.Start < 0 {
		return rangeSpec{start: r.Start, suffix: true}.resolve(size)
	}
	return rangeSpec{start: r.Start, end: r.End}.resolve(size)
}

// byteRange converts a spec into the storage form (unclamped).
func (sp rangeSpec) byteRange() *storage.ByteRange {
	if sp.suffix {
		return &storage.ByteRange{Start: sp.start, End: -1}
	}
	return &storage.ByteRange{Start: sp.start, End: sp.end}
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// objectKey maps a URL path to an object key.
func objectKey(urlPath string) string {
	clean := path.Clean("/" + urlPath)
	return strings.TrimPrefix(clean, "/")
}

func hostOnly(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if strings.HasPrefix(host, "[") {
		if i := strings.IndexByte(host, ']'); i > 0 {
			return strings.ToLower(host[1:i])
		}
		return strings.ToLower(host)
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 && !strings.Contains(host[i+1:], ":") {
		host = host[:i]
	}
	return strings.ToLower(host)
}

// canonicalQuery returns the query string used in a cache key: auth
// parameters removed, parameters sorted.
func canonicalQuery(raw string) string {
	if raw == "" {
		return ""
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		// Keep what was understood and drop the auth parameters by hand.
		var kept []string
		for _, part := range strings.Split(raw, "&") {
			if part == "" || strings.HasPrefix(part, "auth_key=") || strings.HasPrefix(part, "auth_path=") {
				continue
			}
			kept = append(kept, part)
		}
		return strings.Join(kept, "&")
	}
	values.Del("auth_key")
	values.Del("auth_path")
	return values.Encode()
}
