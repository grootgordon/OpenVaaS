package edge_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// TestLimitsBoundOriginProbes: every object never seen costs one origin
// HEAD (the size probe). The probe must run after the request limits, or a
// flood of random paths turns a rate limited client into one origin probe
// per request. A self origin counts what reaches it.
func TestLimitsBoundOriginProbes(t *testing.T) {
	origin := newDtOrigin(t)
	ctl := edgetest.NewControl(t)
	d := dtSelfDomain("probes.example.com", 3600, origin.srv.URL)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})

	cfg := edge.Config{}
	limRateConfig(&cfg) // 5 requests per second, burst 1
	cfg.AllowPrivateOrigins = true
	// Every object of the fake origin is larger than this, so each
	// request also ends as a bypass instead of filling the cache.
	cfg.Cache.MaxObjectBytes = 4
	e := edgetest.Start(t, cfg, ctl)

	client := limClient(1)
	type result struct {
		status int
		err    error
	}
	const n = 30
	results := make([]result, n)
	done := make(chan struct{}, n)
	for i := 0; i < n; i++ {
		go func(i int) {
			resp, _, err := limGet(client, e.BaseURL(), "probes.example.com", fmt.Sprintf("/cold-%02d.ts", i))
			if err == nil {
				results[i] = result{status: resp.StatusCode}
			} else {
				results[i] = result{status: 0, err: err}
			}
			done <- struct{}{}
		}(i)
	}
	for i := 0; i < n; i++ {
		<-done
	}
	passed, rejected := 0, 0
	for _, r := range results {
		switch r.status {
		case http.StatusOK:
			passed++
		case http.StatusTooManyRequests:
			rejected++
		default:
			t.Errorf("unexpected answer: status %d err %v", r.status, r.err)
		}
	}
	if rejected < 15 {
		t.Errorf("rejected = %d, want at least 15 of %d", rejected, n)
	}

	origin.mu.Lock()
	heads := 0
	for _, h := range origin.seen {
		if h.Method == http.MethodHead {
			heads++
		}
	}
	origin.mu.Unlock()
	// Each request that passes the limit costs one probe; the rejected
	// ones must cost none. The bucket passes at most a few per second.
	if heads > passed {
		t.Errorf("the origin received %d probes but only %d requests passed the limit: probes run before the limits", heads, passed)
	}
	t.Logf("passed %d, rejected %d, origin probes %d", passed, rejected, heads)
}

// TestSizeProbeStillWorks: moving the probe to the access phase must not
// break the size decision. An oversized object is streamed through
// (BYPASS) on its very first request, a small one is cached (MISS, HIT).
func TestSizeProbeStillWorks(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{dtDomain("probe.example.com", 60)}})
	cfg := edge.Config{}
	cfg.Cache.MaxObjectBytes = 10
	e := edgetest.Start(t, cfg, ctl)
	e.Put("big.ts", "0123456789abcdef") // 16 bytes
	e.Put("small.ts", "0123456789")     // 10 bytes

	resp, _ := e.Get("probe.example.com", "/big.ts")
	if resp.Header.Get("X-Cache") != "BYPASS" {
		t.Errorf("oversized object, first request: X-Cache %q, want BYPASS", resp.Header.Get("X-Cache"))
	}
	resp, _ = e.Get("probe.example.com", "/big.ts")
	if resp.Header.Get("X-Cache") != "BYPASS" {
		t.Errorf("oversized object, second request: X-Cache %q, want BYPASS", resp.Header.Get("X-Cache"))
	}
	resp, _ = e.Get("probe.example.com", "/small.ts")
	if resp.Header.Get("X-Cache") != "MISS" {
		t.Errorf("small object, first request: X-Cache %q, want MISS", resp.Header.Get("X-Cache"))
	}
	resp, _ = e.Get("probe.example.com", "/small.ts")
	if resp.Header.Get("X-Cache") != "HIT" {
		t.Errorf("small object, second request: X-Cache %q, want HIT", resp.Header.Get("X-Cache"))
	}
	// A range on the oversized object reaches the origin as a range.
	resp, body := e.Get("probe.example.com", "/big.ts", map[string]string{"Range": "bytes=0-3"})
	if resp.StatusCode != http.StatusPartialContent || string(body) != "0123" {
		t.Errorf("range on oversized object: status %d body %q, want 206 \"0123\"", resp.StatusCode, body)
	}
	time.Sleep(50 * time.Millisecond)
}
