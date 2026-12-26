package edge_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// TestAccessLogDurationIsMilliseconds: the duration_ms field of the access
// log is milliseconds with three decimals. It logged 0.000 for every
// request faster than half a millisecond, because $request_time (seconds)
// was formatted without the conversion; the only test of the field checked
// that it is a JSON number.
func TestAccessLogDurationIsMilliseconds(t *testing.T) {
	edgetest.FindOpenResty(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(250 * time.Millisecond)
		_, _ = io.WriteString(w, "slow")
	}))
	t.Cleanup(origin.Close)
	ctl := edgetest.NewControl(t)
	// TTL 0: every request goes to the origin and is never cached.
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtSelfDomain("slow.example.com", 0, origin.URL),
	}})
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true
	cfg.Log.AccessLog = filepath.Join(t.TempDir(), "access.log")
	e := edgetest.Start(t, cfg, ctl)

	resp, body := e.Get("slow.example.com", "/slow")
	if resp.Header.Get("X-Cache") != "BYPASS" || string(body) != "slow" {
		t.Fatalf("slow object: X-Cache %q body %q", resp.Header.Get("X-Cache"), body)
	}
	// The access log is buffered: wait for the line to be flushed.
	var record map[string]any
	for _, line := range e.WaitLogLines(t, 2, 10*time.Second) {
		var r map[string]any
		if json.Unmarshal([]byte(line), &r) == nil && r["path"] == "/slow" {
			record = r
		}
	}
	if record == nil {
		t.Fatal("the access log has no line for /slow")
	}
	ms, ok := record["duration_ms"].(float64)
	if !ok {
		t.Fatalf("duration_ms = %v, want a JSON number", record["duration_ms"])
	}
	// The origin sleeps 250 ms: anything far from that is not a duration
	// in milliseconds (0.000 was the defect, seconds would read 0.25x).
	if ms < 150 || ms > 5000 {
		t.Errorf("duration_ms = %v for a request that took about 250 ms", ms)
	}
}
