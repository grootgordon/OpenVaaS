// Package httpx provides HTTP middleware and a tiny Prometheus-compatible
// metrics registry without external dependencies.
package httpx

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/idgen"
)

// Middleware wraps an http.Handler.
type Middleware func(http.Handler) http.Handler

// Chain applies middlewares so that the first one is outermost.
func Chain(h http.Handler, m ...Middleware) http.Handler {
	for i := len(m) - 1; i >= 0; i-- {
		h = m[i](h)
	}
	return h
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

type ctxKey int

const requestIDKey ctxKey = 0

// WithRequestID stores a request id in the context.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

// RequestIDFromContext returns the request id stored by the RequestID middleware.
func RequestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey).(string); ok {
		return v
	}
	return ""
}

// RequestID attaches a request id to the context and response.
func RequestID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get("X-Request-Id")
			if id == "" {
				id = idgen.RequestID()
			}
			w.Header().Set("X-Request-Id", id)
			next.ServeHTTP(w, r.WithContext(WithRequestID(r.Context(), id)))
		})
	}
}

// Recover turns panics into 500 responses.
func Recover(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					logger.Error("http: panic recovered", "path", r.URL.Path, "panic", rec)
					http.Error(w, "internal server error", http.StatusInternalServerError)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// Logging writes one structured log line per request.
func Logging(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sw := &statusWriter{ResponseWriter: w}
			next.ServeHTTP(sw, r)
			if sw.status == 0 {
				sw.status = http.StatusOK
			}
			logger.Info("http request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", sw.status,
				"bytes", sw.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
				"client_ip", ClientIP(r),
			)
		})
	}
}

// CORS allows browser clients (console and players) to call the API.
func CORS(allowOrigin string) Middleware {
	if allowOrigin == "" {
		allowOrigin = "*"
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", allowOrigin)
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, HEAD, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With, X-Internal-Token, X-Upload-Token, Content-MD5, Range")
			h.Set("Access-Control-Expose-Headers", "ETag, Content-Length, Content-Range, X-Request-Id, X-Cache")
			h.Set("Access-Control-Max-Age", "86400")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ClientIP extracts the client address.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	if xr := r.Header.Get("X-Real-IP"); xr != "" {
		return xr
	}
	addr := r.RemoteAddr
	if i := strings.LastIndexByte(addr, ':'); i > 0 && !strings.Contains(addr[i:], "]") {
		return addr[:i]
	}
	return addr
}

// ---------------------------------------------------------------- metrics

type metricKind int

const (
	kindCounter metricKind = iota
	kindGauge
	kindHistogram
)

type metricSeries struct {
	labels map[string]string
	value  float64
	// histogram state
	buckets []float64
	counts  []uint64
	sum     float64
	total   uint64
}

type metricFamily struct {
	name    string
	help    string
	kind    metricKind
	buckets []float64
	series  map[string]*metricSeries
}

// Metrics is a minimal metric registry that can be exposed in the
// Prometheus text exposition format.
type Metrics struct {
	mu       sync.Mutex
	families map[string]*metricFamily
}

var defaultBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

func NewMetrics() *Metrics { return &Metrics{families: map[string]*metricFamily{}} }

func (m *Metrics) family(name, help string, kind metricKind, buckets []float64) *metricFamily {
	f, ok := m.families[name]
	if !ok {
		f = &metricFamily{name: name, help: help, kind: kind, buckets: buckets, series: map[string]*metricSeries{}}
		m.families[name] = f
	}
	return f
}

func labelKey(labels []string) (string, map[string]string) {
	m := map[string]string{}
	var b strings.Builder
	for i := 0; i+1 < len(labels); i += 2 {
		m[labels[i]] = labels[i+1]
		b.WriteString(labels[i])
		b.WriteByte('=')
		b.WriteString(labels[i+1])
		b.WriteByte(',')
	}
	return b.String(), m
}

// Inc adds delta to a counter.
func (m *Metrics) Inc(name, help string, delta float64, labels ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.family(name, help, kindCounter, nil)
	key, lm := labelKey(labels)
	s, ok := f.series[key]
	if !ok {
		s = &metricSeries{labels: lm}
		f.series[key] = s
	}
	s.value += delta
}

// Set sets a gauge.
func (m *Metrics) Set(name, help string, value float64, labels ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.family(name, help, kindGauge, nil)
	key, lm := labelKey(labels)
	s, ok := f.series[key]
	if !ok {
		s = &metricSeries{labels: lm}
		f.series[key] = s
	}
	s.value = value
}

// Histogram declares a histogram with explicit upper bounds (seconds).
// The first declaration of a family wins; observations that follow use
// these buckets instead of the short default ones.
func (m *Metrics) Histogram(name, help string, buckets []float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.family(name, help, kindHistogram, buckets)
}

// Observe records a value in a histogram (seconds by convention).
func (m *Metrics) Observe(name, help string, value float64, labels ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.family(name, help, kindHistogram, defaultBuckets)
	key, lm := labelKey(labels)
	s, ok := f.series[key]
	if !ok {
		s = &metricSeries{labels: lm, buckets: f.buckets, counts: make([]uint64, len(f.buckets))}
		f.series[key] = s
	}
	for i, b := range s.buckets {
		if value <= b {
			s.counts[i]++
		}
	}
	s.sum += value
	s.total++
}

func writeLabels(b *strings.Builder, labels map[string]string, extra ...string) {
	if len(labels) == 0 && len(extra) == 0 {
		return
	}
	b.WriteByte('{')
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	first := true
	for _, k := range keys {
		if !first {
			b.WriteByte(',')
		}
		first = false
		fmt.Fprintf(b, "%s=%q", k, labels[k])
	}
	for i := 0; i+1 < len(extra); i += 2 {
		if !first {
			b.WriteByte(',')
		}
		first = false
		fmt.Fprintf(b, "%s=%q", extra[i], extra[i+1])
	}
	b.WriteByte('}')
}

// Render writes the registry in Prometheus text exposition format.
func (m *Metrics) Render() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, 0, len(m.families))
	for n := range m.families {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		f := m.families[n]
		fmt.Fprintf(&b, "# HELP %s %s\n", f.name, f.help)
		switch f.kind {
		case kindCounter:
			fmt.Fprintf(&b, "# TYPE %s counter\n", f.name)
		case kindGauge:
			fmt.Fprintf(&b, "# TYPE %s gauge\n", f.name)
		case kindHistogram:
			fmt.Fprintf(&b, "# TYPE %s histogram\n", f.name)
		}
		keys := make([]string, 0, len(f.series))
		for k := range f.series {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			s := f.series[k]
			switch f.kind {
			case kindCounter, kindGauge:
				b.WriteString(f.name)
				writeLabels(&b, s.labels)
				b.WriteByte(' ')
				b.WriteString(strconv.FormatFloat(s.value, 'f', -1, 64))
				b.WriteByte('\n')
			case kindHistogram:
				for i, bound := range s.buckets {
					b.WriteString(f.name)
					b.WriteString("_bucket")
					writeLabels(&b, s.labels, "le", strconv.FormatFloat(bound, 'f', -1, 64))
					fmt.Fprintf(&b, " %d\n", s.counts[i])
				}
				b.WriteString(f.name)
				b.WriteString("_bucket")
				writeLabels(&b, s.labels, "le", "+Inf")
				fmt.Fprintf(&b, " %d\n", s.total)
				b.WriteString(f.name)
				b.WriteString("_sum")
				writeLabels(&b, s.labels)
				fmt.Fprintf(&b, " %s\n", strconv.FormatFloat(s.sum, 'f', -1, 64))
				b.WriteString(f.name)
				b.WriteString("_count")
				writeLabels(&b, s.labels)
				fmt.Fprintf(&b, " %d\n", s.total)
			}
		}
	}
	return b.String()
}

// Handler serves the registry at /metrics.
func (m *Metrics) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(m.Render()))
	})
}

// HTTPMetrics records request counts and latency for an HTTP handler.
func HTTPMetrics(m *Metrics, service string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sw := &statusWriter{ResponseWriter: w}
			next.ServeHTTP(sw, r)
			if sw.status == 0 {
				sw.status = http.StatusOK
			}
			m.Inc("openvaas_http_requests_total", "Total HTTP requests", 1, "service", service, "method", r.Method, "status", strconv.Itoa(sw.status))
			m.Observe("openvaas_http_request_duration_seconds", "HTTP request duration", time.Since(start).Seconds(), "service", service, "method", r.Method)
		})
	}
}
