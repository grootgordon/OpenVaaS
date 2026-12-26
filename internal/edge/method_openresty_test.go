package edge_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// Non GET methods are rejected before anything else and never reach an
// origin. The decision phase once set the 405 status without exiting, so
// nginx went on to proxy the request: with a tenant supplied origin a POST
// was forwarded to that origin.
func TestDataplaneMethodsNeverReachOrigins(t *testing.T) {
	edgetest.FindOpenResty(t)
	origin := newDtOrigin(t)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtSelfDomain("self.example.com", 60, origin.srv.URL),
		dtDomain("vod.example.com", 60),
	}})
	// Development mode: the fake origin listens on 127.0.0.1.
	cfg := edge.Config{}
	cfg.AllowPrivateOrigins = true
	e := edgetest.Start(t, cfg, ctl)
	e.Put("a.ts", "hello")

	do := func(method, host, target string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, e.BaseURL()+target, strings.NewReader("payload"))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("%s %s (host %s): %v", method, target, host, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp
	}

	for _, host := range []string{"self.example.com", "vod.example.com", "unknown.example.com"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
			resp := do(method, host, "/a.ts")
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Errorf("%s %s %s: status %d, want 405", method, host, "/a.ts", resp.StatusCode)
			}
			if got := resp.Header.Get("Allow"); got != "GET, HEAD, OPTIONS" {
				t.Errorf("%s %s: Allow = %q, want %q", method, host, got, "GET, HEAD, OPTIONS")
			}
			if got := resp.Header.Get("X-Request-Id"); got == "" {
				t.Errorf("%s %s: X-Request-Id is missing", method, host)
			}
		}
	}

	origin.mu.Lock()
	reached := len(origin.seen)
	origin.mu.Unlock()
	if reached != 0 {
		t.Errorf("the self origin received %d requests; want none", reached)
	}
}
