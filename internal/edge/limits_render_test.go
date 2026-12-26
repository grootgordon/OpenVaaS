package edge

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The render side of the server.limits configuration: the zones and
// status directives of the http block, the directives of the object
// locations and the unlimited health endpoints. The integration tests
// of the limits live in limits_openresty_test.go (package edge_test).

// limConf renders DefaultConfig in a temporary runtime directory.
func limConf(t *testing.T, setLimits func(c *Config)) string {
	t.Helper()
	cfg := DefaultConfig(filepath.Join(t.TempDir(), "data"))
	if setLimits != nil {
		setLimits(&cfg)
	}
	runDir := t.TempDir()
	luaPath := filepath.Join(runDir, "lua", "CONTENT", "lua", "?.lua")
	conf, err := renderConfig(cfg, runDir, luaPath, "test")
	if err != nil {
		t.Fatal(err)
	}
	return string(conf)
}

// limBlock returns the body of one location block (from its opening
// brace to the matching close at the same indentation).
func limBlock(conf, header string) string {
	start := strings.Index(conf, header)
	if start < 0 {
		return ""
	}
	body := conf[start:]
	end := strings.Index(body, "\n        }")
	if end < 0 {
		return ""
	}
	return body[:end]
}

func TestRenderLimitsOn(t *testing.T) {
	conf := limConf(t, func(c *Config) {
		c.Server.Limits.RequestsPerSecond = 5
		c.Server.Limits.Burst = 1
		c.Server.Limits.ConnectionsPerIP = 2
	})
	for _, want := range []string{
		"limit_req_zone $binary_remote_addr zone=ov_req:10m rate=5r/s;",
		"limit_conn_zone $binary_remote_addr zone=ov_conn:10m;",
		"limit_req_status 429;",
		"limit_conn_status 429;",
		"limit_req_log_level warn;",
		"limit_conn ov_conn 2;",
		"limit_req zone=ov_req burst=1 nodelay;",
		"error_page 429 = @rate_limited;",
		"location @rate_limited { internal; content_by_lua_block { require(\"openvaas.edge.decide\").fail(429, \"request limit exceeded\") } }",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("rendered nginx.conf does not contain %q", want)
		}
	}
	// The object locations carry the limit directives; both of them.
	plain := limBlock(conf, "location / {\n")
	if !strings.Contains(plain, "limit_conn ov_conn 2;") || !strings.Contains(plain, "limit_req zone=ov_req burst=1 nodelay;") {
		t.Errorf("location / misses the limit directives:\n%s", plain)
	}
	m3u8 := limBlock(conf, "location ~* \\.m3u8$ {\n")
	if !strings.Contains(m3u8, "limit_conn ov_conn 2;") || !strings.Contains(m3u8, "limit_req zone=ov_req burst=1 nodelay;") {
		t.Errorf("playlist location misses the limit directives:\n%s", m3u8)
	}
	// Monitoring keeps working while object traffic is throttled.
	health := limBlock(conf, "location = /healthz {\n")
	if strings.Contains(health, "limit_conn") || strings.Contains(health, "limit_req") {
		t.Errorf("/healthz is limited:\n%s", health)
	}
	metrics := limBlock(conf, "location = /metrics {\n")
	if strings.Contains(metrics, "limit_conn") || strings.Contains(metrics, "limit_req") {
		t.Errorf("/metrics is limited:\n%s", metrics)
	}
	// The internal locations stay unlimited: subrequests of playlists
	// and preloads must never consume a client's budget.
	fetch := limBlock(conf, "location ^~ /__fetch/ {\n")
	if strings.Contains(fetch, "limit_conn") || strings.Contains(fetch, "limit_req") {
		t.Errorf("/__fetch/ is limited:\n%s", fetch)
	}
}

// TestRenderLimitsPartial renders only one of the two limits: the
// zones and directives of the other must not appear.
func TestRenderLimitsPartial(t *testing.T) {
	conf := limConf(t, func(c *Config) {
		c.Server.Limits.RequestsPerSecond = 2.5
		c.Server.Limits.Burst = 4
	})
	if !strings.Contains(conf, "limit_req_zone $binary_remote_addr zone=ov_req:10m rate=150r/m;") {
		t.Errorf("fractional rate not rendered as an r/m value:\n%s", conf)
	}
	if strings.Contains(conf, "limit_conn_zone") || strings.Contains(conf, "limit_conn ") {
		t.Errorf("connection limit rendered although unset:\n%s", conf)
	}
}

func TestRenderLimitsOff(t *testing.T) {
	conf := limConf(t, nil)
	for _, banned := range []string{"limit_req_zone", "limit_conn_zone", "limit_req ", "limit_conn ", "limit_req_status", "limit_conn_status"} {
		if strings.Contains(conf, banned) {
			t.Errorf("default configuration renders %q", banned)
		}
	}
}

// TestNginxRate checks the rate rendering: integer rates stay r/s,
// fractional rates become r/m values rounded down, and a rate below
// one request per minute becomes exactly that.
func TestNginxRate(t *testing.T) {
	for _, tc := range []struct {
		rps  float64
		want string
	}{
		{5, "5r/s"},
		{1000, "1000r/s"},
		{0.5, "30r/m"},
		{2.5, "150r/m"},
		{1, "1r/s"},
		{0.008, "1r/m"},
	} {
		if got := nginxRate(tc.rps); got != tc.want {
			t.Errorf("nginxRate(%v) = %q, want %q", tc.rps, got, tc.want)
		}
	}
}

// TestRenderLimitsNginxT lets a real OpenResty check a configuration
// with both limits on, when one is available.
func TestRenderLimitsNginxT(t *testing.T) {
	bin := os.Getenv("OPENVAAS_TEST_OPENRESTY")
	if bin == "" {
		t.Skip("OpenResty not found: set OPENVAAS_TEST_OPENRESTY")
	}
	dir, err := os.MkdirTemp("/tmp", "ov-limits-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := ln.Addr().String()
	ln.Close()
	cfg := DefaultConfig(dir)
	cfg.Server.Listen = listen
	cfg.Server.Limits.RequestsPerSecond = 5
	cfg.Server.Limits.Burst = 1
	cfg.Server.Limits.ConnectionsPerIP = 2
	if err := os.MkdirAll(cfg.Cache.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(dir, "run")
	if err := os.MkdirAll(filepath.Join(runDir, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	luaPath, err := extractAssets(runDir)
	if err != nil {
		t.Fatal(err)
	}
	conf, err := renderConfig(cfg, runDir, luaPath, "test")
	if err != nil {
		t.Fatal(err)
	}
	confPath := filepath.Join(runDir, "nginx.conf")
	if err := os.WriteFile(confPath, conf, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bin, "-t", "-p", runDir, "-c", "nginx.conf").CombinedOutput()
	if err != nil {
		t.Fatalf("nginx -t failed with limits on: %v\n%s", err, out)
	}
}
