package edge

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files")

// TestRenderGolden compares the rendered nginx.conf of DefaultConfig
// with the stored golden file. The Lua path carries a placeholder
// instead of the content hash so the golden does not change when a Lua
// module changes. Rendering also writes stores.lua next to the
// configuration; the runtime directory is created for it and removed
// afterwards so the checkout stays clean.
func TestRenderGolden(t *testing.T) {
	cfg := DefaultConfig("./data")
	runDir := filepath.Join(cfg.Cache.Dir, "..", "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Remove(filepath.Join(runDir, "stores.lua"))
		_ = os.Remove(runDir)
		_ = os.Remove(filepath.Dir(cfg.Cache.Dir))
	}()
	luaPath := filepath.Join(runDir, "lua", "CONTENT", "lua", "?.lua")
	conf, err := renderConfig(cfg, runDir, luaPath, "1.31.9.1")
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "nginx.conf.golden")
	if *updateGolden {
		if err := os.WriteFile(golden, conf, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("run with -update to create the golden file: %v", err)
	}
	if !bytes.Equal(conf, want) {
		t.Fatalf("rendered nginx.conf differs from the golden file; rerun with -update after reviewing the diff")
	}
}

// TestRenderNginxT renders a full configuration into a temporary
// runtime directory and lets a real OpenResty check it, when available.
func TestRenderNginxT(t *testing.T) {
	bin := os.Getenv("OPENVAAS_TEST_OPENRESTY")
	if bin == "" {
		t.Skip("OpenResty not found: set OPENVAAS_TEST_OPENRESTY")
	}
	dir, err := os.MkdirTemp("/tmp", "ov-edge-")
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
	cfg.Cache.Dir = filepath.Join(dir, "cache")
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
	cmd := exec.Command(bin, "-t", "-p", runDir, "-c", "nginx.conf")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("nginx -t failed: %v\n%s", err, out)
	}
}

// TestLookupOpenResty verifies that a missing binary is reported with
// every path that was searched.
func TestLookupOpenResty(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	cfg.Engine = EngineOpenresty
	cfg.Server.Openresty = filepath.Join(t.TempDir(), "missing-openresty")
	t.Setenv("OPENVAAS_OPENRESTY", filepath.Join(t.TempDir(), "missing-env-openresty"))
	_, err := lookupOpenResty(cfg)
	if err == nil {
		t.Skip("an OpenResty is on the PATH; the not-found path cannot be tested")
	}
	for _, want := range []string{"missing-openresty", "missing-env-openresty", "PATH:openresty", "docs/ops/DEPLOY.md"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("lookup error does not mention %q: %v", want, err)
		}
	}
}

// TestAdminClient talks to an httptest server over a unix socket in a
// short temporary path.
func TestAdminClient(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ov-admin-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "admin.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var gotPaths []string
	mux := http.NewServeMux()
	mux.HandleFunc("/state", func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.Method+" "+r.URL.Path)
		_, _ = w.Write([]byte(`{"StateVersion":3,"Domains":2,"OpenResty":"1.31.9.1","Started":100}`))
	})
	mux.HandleFunc("/state/domains", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Stored":true}`))
	})
	mux.HandleFunc("/state/generations", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("task") != "refresh" {
			http.Error(w, "missing task hint", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"Stored":true}`))
	})
	mux.HandleFunc("/usage", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"TenantId":1001,"DomainName":"a.example.com","HourTs":1000,"Requests":2,"TrafficBytes":20,"HitBytes":10}]`))
	})
	mux.HandleFunc("/flush", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Flushed":true}`))
	})
	mux.HandleFunc("/fail", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom body", http.StatusInternalServerError)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	c := newAdminClient(sock)
	ctx := context.Background()
	st, err := c.state(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.StateVersion != 3 || st.Domains != 2 || st.OpenResty != "1.31.9.1" || st.Started != 100 {
		t.Errorf("state = %+v", st)
	}
	if err := c.putDomains(ctx, domainsResponse{Version: 2}); err != nil {
		t.Fatal(err)
	}
	if err := c.putGenerations(ctx, map[string]map[string]uint64{"a.example.com": {"": 1}}, "refresh"); err != nil {
		t.Fatal(err)
	}
	if err := c.putGenerations(ctx, nil, ""); err == nil {
		t.Error("putGenerations without a task hint must fail here")
	}
	recs, err := c.usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].DomainName != "a.example.com" || recs[0].Requests != 2 {
		t.Errorf("usage = %+v", recs)
	}
	if err := c.flush(ctx); err != nil {
		t.Fatal(err)
	}

	fail := newAdminClient(sock)
	err = fail.do(ctx, http.MethodGet, "/fail", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "status 500") || !strings.Contains(err.Error(), "/fail") {
		t.Errorf("admin error = %v, want status and path", err)
	}
	if errors.Is(err, errNotModifiedDom) {
		t.Error("error must not be the 304 sentinel")
	}
	if _, err := c.state(ctx); err != nil {
		t.Fatal(err)
	}
}
