package edge

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/httpx"
)

// accessRecord is one line of the access log.
type accessRecord struct {
	Time       string  `json:"time"`
	RequestID  string  `json:"request_id"`
	Domain     string  `json:"domain"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Query      string  `json:"query"`
	Status     int     `json:"status"`
	Bytes      int64   `json:"bytes"`
	Cache      string  `json:"cache"`
	DurationMs float64 `json:"duration_ms"`
	ClientIP   string  `json:"client_ip"`
	UserAgent  string  `json:"user_agent"`
	Referer    string  `json:"referer"`
	Range      string  `json:"range"`
}

// accessLogger writes one JSON object per request.
type accessLogger struct {
	mu     sync.Mutex
	w      io.Writer
	closer io.Closer
	enc    *json.Encoder
}

func newAccessLogger(path string) (*accessLogger, error) {
	if path == "" {
		return &accessLogger{w: os.Stdout, enc: json.NewEncoder(os.Stdout)}, nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("edge: access log: %w", err)
	}
	return &accessLogger{w: f, closer: f, enc: json.NewEncoder(f)}, nil
}

func (a *accessLogger) write(rec accessRecord) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_ = a.enc.Encode(rec)
}

func (a *accessLogger) close() error {
	if a.closer != nil {
		return a.closer.Close()
	}
	return nil
}

// responseRecorder counts status and body bytes and remembers the cache
// status the handler reported.
type responseRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *responseRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *responseRecorder) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *responseRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func logReferer(value string) string {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	return u.String()
}

// accessLog records the request and accounts usage after the handler returns.
func (s *Server) accessLog() httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			host := hostOnly(r.Host)
			d := s.lookupDomain(host)
			rec := &responseRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			now := s.now()
			domain := ""
			if d != nil {
				domain = d.DomainName
			}
			cache := rec.Header().Get("X-Cache")
			status := strconv.Itoa(rec.status)
			if domain != "" {
				var hit int64
				if cache == cacheHit || cache == cacheRevalidated {
					hit = rec.bytes
				}
				s.usage.add(d.TenantId, domain, now, rec.bytes, hit)
				s.metrics.Inc("openvaas_edge_requests_total", "Edge requests by domain and status", 1, "domain", domain, "status", status)
				s.metrics.Inc("openvaas_edge_bytes_total", "Body bytes sent to clients by domain", float64(rec.bytes), "domain", domain)
			}
			switch cache {
			case cacheHit:
				s.metrics.Inc("openvaas_edge_cache_lookups_total", "Cache lookups by result", 1, "result", "hit")
			case cacheMiss:
				s.metrics.Inc("openvaas_edge_cache_lookups_total", "Cache lookups by result", 1, "result", "miss")
			case cacheRevalidated:
				s.metrics.Inc("openvaas_edge_cache_lookups_total", "Cache lookups by result", 1, "result", "revalidated")
			case cacheBypass:
				s.metrics.Inc("openvaas_edge_cache_lookups_total", "Cache lookups by result", 1, "result", "bypass")
			}
			s.access.write(accessRecord{
				Time:      now.Format(time.RFC3339Nano),
				RequestID: httpx.RequestIDFromContext(r.Context()),
				Domain:    host,
				Method:    r.Method,
				Path:      r.URL.Path,
				// Query values may contain signed URLs or bearer tokens.
				Query:      "",
				Status:     rec.status,
				Bytes:      rec.bytes,
				Cache:      cache,
				DurationMs: float64(time.Since(start).Microseconds()) / 1000,
				ClientIP:   httpx.ClientIP(r),
				UserAgent:  r.Header.Get("User-Agent"),
				Referer:    logReferer(r.Referer()),
				Range:      r.Header.Get("Range"),
			})
		})
	}
}
