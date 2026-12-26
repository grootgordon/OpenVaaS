package edge_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// The request and connection limits (server.limits, off by default).
// They run in the nginx preaccess phase of the object locations, key
// on the client IP after the trusted proxy rule and answer 429 with
// Via and X-Request-Id; /healthz and /metrics are never limited.

func limDomain(name string) edge.Domain {
	return edge.Domain{
		DomainName:   name,
		TenantId:     edgetest.TestTenantID,
		Status:       "Enabled",
		Bucket:       edgetest.TestBucket,
		Store:        "local",
		OriginType:   "oss",
		CacheExpired: []edge.CacheRule{{Type: "all", TTL: 60}},
	}
}

func limSelfDomain(name string, addr string) edge.Domain {
	d := limDomain(name)
	d.OriginType = "self"
	d.OriginAddress = addr
	return d
}

// limClient returns a client with enough idle connections for n
// concurrent requests from one address (the limit tests never change
// the client address).
func limClient(n int) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = n
	tr.MaxIdleConns = n
	return &http.Client{Transport: tr, Timeout: 20 * time.Second}
}

// limGet issues one GET with a custom Host.
func limGet(client *http.Client, base, host, target string) (*http.Response, string, error) {
	req, err := http.NewRequest(http.MethodGet, base+target, nil)
	if err != nil {
		return nil, "", err
	}
	req.Host = host
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return resp, "", err
	}
	return resp, string(body), nil
}

// limFire sends count concurrent GETs started behind one barrier and
// returns the status codes in request order.
func limFire(t *testing.T, count int, base, host, target string) []int {
	t.Helper()
	client := limClient(count)
	start := make(chan struct{})
	results := make([]int, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			req, err := http.NewRequest(http.MethodGet, base+target, nil)
			if err != nil {
				t.Errorf("build request: %v", err)
				return
			}
			req.Host = host
			resp, err := client.Do(req)
			if err != nil {
				t.Errorf("GET: %v", err)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			results[i] = resp.StatusCode
		}(i)
	}
	close(start)
	wg.Wait()
	return results
}

// limMetric reads one counter from /metrics (0 when the series is not
// rendered yet).
func limMetric(t *testing.T, e *edgetest.Edge, name, labels string) int64 {
	t.Helper()
	resp, body, err := limGet(limClient(1), e.BaseURL(), "unused", "/metrics")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /metrics: %v (status %v)", err, resp)
	}
	prefix := name + "{" + labels + "} "
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, prefix) {
			v, err := strconv.ParseInt(strings.TrimSpace(line[len(prefix):]), 10, 64)
			if err != nil {
				t.Fatalf("parse %q: %v", line, err)
			}
			return v
		}
	}
	return 0
}

// limRateConfig sets the rate limit of the brief (5 requests per
// second). burst must be positive together with the rate (the rule of
// Config.validate), so the tests use 1, the smallest bucket, which
// with nodelay behaves like no queue.
func limRateConfig(cfg *edge.Config) {
	cfg.Server.Limits.RequestsPerSecond = 5
	cfg.Server.Limits.Burst = 1
}

func TestLimitsRateOpenresty(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{limDomain("limits.example.com")}})
	var cfg edge.Config
	limRateConfig(&cfg)
	e := edgetest.Start(t, cfg, ctl)
	e.Put("bench/seg-00.ts", strings.Repeat("x", 512))

	// One warm request fills the cache; give the token bucket time to
	// recover before the measured burst.
	if resp, _, err := limGet(limClient(1), e.BaseURL(), "limits.example.com", "/bench/seg-00.ts"); err != nil || resp.StatusCode != 200 {
		t.Fatalf("warm request: %v (status %v)", err, resp)
	}
	time.Sleep(300 * time.Millisecond)

	statuses := limFire(t, 30, e.BaseURL(), "limits.example.com", "/bench/seg-00.ts")
	passed, rejected := 0, 0
	var via, requestID, body string
	for _, st := range statuses {
		switch st {
		case 200:
			passed++
		case 429:
			rejected++
			// Capture one rejection answer for its headers and body
			// (the burst is over, so keep trying until one is caught).
			if via == "" {
				resp, b, err := limGet(limClient(1), e.BaseURL(), "limits.example.com", "/bench/seg-00.ts")
				if err == nil && resp.StatusCode == 429 {
					via, requestID, body = resp.Header.Get("Via"), resp.Header.Get("X-Request-Id"), b
				}
			}
		}
	}
	// A burst of 30 against a 5 r/s bucket with burst 1: at least one
	// passes (the bucket start), the rest is throttled; a slow client
	// can stretch a few more through, but never eight in one second.
	if passed < 1 || passed > 8 {
		t.Errorf("passed = %d, want 1..8 (statuses %v)", passed, statuses)
	}
	if rejected < 15 {
		t.Errorf("rejected = %d, want at least 15 (statuses %v)", rejected, statuses)
	}
	if via != "openvaas-edge" || requestID == "" {
		t.Errorf("429 headers: Via %q X-Request-Id %q", via, requestID)
	}
	if !strings.Contains(body, "request limit exceeded") {
		t.Errorf("429 body = %q", body)
	}
	if v := limMetric(t, e, "openvaas_edge_rejections_total", `reason="rate"`); v < 1 {
		t.Errorf("openvaas_edge_rejections_total{reason=\"rate\"} = %d, want >= 1", v)
	}
}

// TestLimitsConnectionsPerIP caps concurrent connections per client
// IP: an origin that sleeps holds two slots open, the third concurrent
// request is answered 429 while the first two complete. The three
// requests use different paths so the request collapse never merges
// them, and the origin answers HEAD (the size probes) instantly while
// only GETs sleep: a probe runs in the rewrite phase, before the limit
// phase, so a sleeping probe would hold the third request there until
// the two slots freed.
func TestLimitsConnectionsPerIPOpenresty(t *testing.T) {
	o := newLimSlowOrigin(t)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{limSelfDomain("slow.example.com", o.srv.URL)}})
	cfg := edge.Config{AllowPrivateOrigins: true}
	cfg.Server.Limits.ConnectionsPerIP = 2
	cfg.Log.AccessLog = filepath.Join(t.TempDir(), "access.log")
	e := edgetest.Start(t, cfg, ctl)
	defer func() {
		if t.Failed() {
			o.dump(t)
			for _, l := range e.LogLines() {
				t.Logf("access: %s", l)
			}
		}
	}()

	type result struct {
		status int
		via    string
		reqID  string
	}
	client := limClient(3)
	run := func(path string) result {
		resp, _, err := limGet(client, e.BaseURL(), "slow.example.com", path)
		if err != nil {
			return result{status: -1}
		}
		return result{resp.StatusCode, resp.Header.Get("Via"), resp.Header.Get("X-Request-Id")}
	}

	// Two requests take the two slots and hang in the sleeping origin.
	var wg sync.WaitGroup
	first := make([]result, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			first[i] = run("/bench/slow-" + string(rune('a'+i)) + ".bin")
		}(i)
	}
	select {
	case <-o.reached2:
	case <-time.After(30 * time.Second):
		t.Fatal("origin never saw two concurrent GETs")
	}
	// The slots are taken: the third concurrent request is rejected.
	third := run("/bench/slow-c.bin")
	if third.status != 429 {
		t.Errorf("third concurrent request: status %d, want 429", third.status)
	}
	if third.via != "openvaas-edge" || third.reqID == "" {
		t.Errorf("429 headers: Via %q X-Request-Id %q", third.via, third.reqID)
	}
	wg.Wait()
	for i, r := range first {
		if r.status != 200 {
			t.Errorf("in-flight request %d: status %d, want 200", i, r.status)
		}
	}
	if v := limMetric(t, e, "openvaas_edge_rejections_total", `reason="conn"`); v < 1 {
		t.Errorf("openvaas_edge_rejections_total{reason=\"conn\"} = %d, want >= 1", v)
	}
}

// TestLimitsOffOpenresty: the default configuration answers a burst
// that the same rate limit would reject.
func TestLimitsOffOpenresty(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{limDomain("plain.example.com")}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("bench/seg-00.ts", strings.Repeat("x", 512))

	statuses := limFire(t, 30, e.BaseURL(), "plain.example.com", "/bench/seg-00.ts")
	for i, st := range statuses {
		if st != 200 {
			t.Fatalf("status %d = %d, want 200 (limits are off)", i, st)
		}
	}
}

// TestLimitsHealthAndMetricsUnlimited: /healthz and /metrics stay
// answerable while the object locations are rate limited.
func TestLimitsHealthAndMetricsUnlimited(t *testing.T) {
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{limDomain("limits.example.com")}})
	var cfg edge.Config
	limRateConfig(&cfg)
	e := edgetest.Start(t, cfg, ctl)

	for i := 0; i < 20; i++ {
		resp, _, err := limGet(limClient(20), e.BaseURL(), "limits.example.com", "/healthz")
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("/healthz request %d: status %v err %v", i, resp, err)
		}
	}
	for i := 0; i < 20; i++ {
		resp, _, err := limGet(limClient(20), e.BaseURL(), "limits.example.com", "/metrics")
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("/metrics request %d: status %v err %v", i, resp, err)
		}
	}
}

// limSlowOrigin is a fake self origin whose handler holds every
// request for 1.5 s. Only GET requests count toward reached2, which
// closes once two are in flight: a GET reaches the origin after its
// request passed the limit phase, so two concurrent GETs prove two
// slots are taken. (HEAD size probes arrive before that phase.)
type limSlowOrigin struct {
	srv      *httptest.Server
	mu       sync.Mutex
	inflight int
	log      []string
	reached2 chan struct{}
	once     sync.Once
}

func (o *limSlowOrigin) note(format string, args ...any) {
	o.mu.Lock()
	o.log = append(o.log, time.Now().Format("15:04:05.000")+" "+fmt.Sprintf(format, args...))
	o.mu.Unlock()
}

func (o *limSlowOrigin) dump(t *testing.T) {
	o.mu.Lock()
	defer o.mu.Unlock()
	t.Logf("origin timeline:\n  %s", strings.Join(o.log, "\n  "))
}

func newLimSlowOrigin(t *testing.T) *limSlowOrigin {
	t.Helper()
	o := &limSlowOrigin{reached2: make(chan struct{})}
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slow := r.Method == http.MethodGet
		if slow {
			o.mu.Lock()
			o.inflight++
			n := o.inflight
			o.mu.Unlock()
			o.note("GET %s in (get-inflight %d)", r.URL.Path, n)
			if n >= 2 {
				o.once.Do(func() { close(o.reached2) })
			}
		} else {
			o.note("%s %s in", r.Method, r.URL.Path)
		}
		if slow {
			time.Sleep(1500 * time.Millisecond)
			o.mu.Lock()
			o.inflight--
			o.mu.Unlock()
			o.note("GET %s out", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.WriteString(w, "slow")
	}))
	t.Cleanup(o.srv.Close)
	return o
}
