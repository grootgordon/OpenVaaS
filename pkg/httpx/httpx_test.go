package httpx

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsRender(t *testing.T) {
	m := NewMetrics()
	m.Inc("requests_total", "Total requests", 2, "service", "vod", "status", "200")
	m.Inc("requests_total", "Total requests", 1, "service", "vod", "status", "500")
	m.Set("cache_bytes", "Cache size", 1024)
	m.Observe("duration_seconds", "Duration", 0.02)
	m.Observe("duration_seconds", "Duration", 2)
	out := m.Render()
	for _, want := range []string{
		"# HELP requests_total Total requests",
		"# TYPE requests_total counter",
		`requests_total{service="vod",status="200"} 2`,
		`requests_total{service="vod",status="500"} 1`,
		"# TYPE cache_bytes gauge",
		"cache_bytes 1024",
		"# TYPE duration_seconds histogram",
		`duration_seconds_bucket{le="0.025"} 1`,
		`duration_seconds_bucket{le="+Inf"} 2`,
		"duration_seconds_sum 2.02",
		"duration_seconds_count 2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered metrics missing %q:\n%s", want, out)
		}
	}
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("metrics handler: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestMiddleware(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var seenID string
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenID = RequestIDFromContext(r.Context())
		if r.URL.Path == "/panic" {
			panic("boom")
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("ok"))
	}), RequestID(), Recover(logger), CORS("*"), HTTPMetrics(NewMetrics(), "test"))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusCreated || rec.Body.String() != "ok" {
		t.Errorf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Request-Id") == "" || seenID == "" || seenID != rec.Header().Get("X-Request-Id") {
		t.Errorf("request id not propagated: header=%q ctx=%q", rec.Header().Get("X-Request-Id"), seenID)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("missing CORS header")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("panic status = %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, "/", nil))
	if rec.Code != http.StatusNoContent {
		t.Errorf("OPTIONS status = %d", rec.Code)
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.5:1234"
	if got := ClientIP(r); got != "10.0.0.5" {
		t.Errorf("ClientIP = %q", got)
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.1")
	if got := ClientIP(r); got != "203.0.113.7" {
		t.Errorf("ClientIP with XFF = %q", got)
	}
	r.Header.Set("X-Real-IP", "198.51.100.9")
	if got := ClientIP(r); got != "203.0.113.7" {
		t.Errorf("XFF must take precedence, got %q", got)
	}
}
