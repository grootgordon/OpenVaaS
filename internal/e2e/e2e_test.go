// Package e2e wires the whole platform (MPS with a worker, VOD and the CDN
// edge) together in one process and drives a video from upload to playback
// through the edge node.
package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/internal/vod"
	"github.com/grootgordon/OpenVaaS/pkg/hlsutil"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

const (
	demoAK = "openvaas-demo"
	demoSK = "openvaas-demo-secret"
	domain = "play-1001.openvod.local"
)

type env struct {
	client   *openapi.Client
	edgeBase string
	dir      string
}

func logger() *slog.Logger {
	level := slog.LevelError
	if os.Getenv("OPENVAAS_TEST_VERBOSE") != "" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

func newEnv(t *testing.T) *env {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	// The edge runs the OpenResty data plane through the manager; a
	// machine without it skips the test (like the ffmpeg check above).
	openrestyBin := edgetest.FindOpenResty(t)
	// The edge runtime directory holds unix sockets: keep it short (a
	// t.TempDir() path is too long on macOS).
	dir, err := os.MkdirTemp("/tmp", "ov-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx, cancel := context.WithCancel(context.Background())
	objects := testenv.StoreConfig(t, filepath.Join(dir, "objects"))

	mpsCfg := mps.DefaultConfig(filepath.Join(dir, "mps"))
	mpsCfg.Server.Listen = "127.0.0.1:0"
	mpsCfg.Worker.PollInterval = 100 * time.Millisecond
	mpsCfg.Callback.Interval = 100 * time.Millisecond
	mpsCfg.Storage.Stores["local"] = objects
	mpsCfg.Database = testenv.Database(t, filepath.Join(dir, "mps", "mps.db"))
	identDB := testenv.Database(t, filepath.Join(dir, "identity.db"))
	mpsCfg.Identity.Database = identDB
	mpsSrv, err := mps.New(mpsCfg, logger())
	if err != nil {
		t.Fatalf("mps: %v", err)
	}
	mpsSrv.StartBackground(ctx)
	mpsHTTP := httptest.NewServer(mpsSrv.Handler())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	vodCfg := vod.DefaultConfig(filepath.Join(dir, "vod"))
	vodCfg.Server.Listen = ln.Addr().String()
	vodCfg.Server.PublicEndpoint = "http://" + ln.Addr().String()
	vodCfg.MPS.Endpoint = mpsHTTP.URL
	vodCfg.Storage.Stores["local"] = objects
	vodCfg.Database = testenv.Database(t, filepath.Join(dir, "vod", "vod.db"))
	vodCfg.Identity.Database = identDB
	vodCfg.Worker.CallbackInterval = 100 * time.Millisecond
	vodCfg.Worker.ReconcileInterval = time.Second
	vodSrv, err := vod.New(vodCfg, logger())
	if err != nil {
		t.Fatalf("vod: %v", err)
	}
	vodHTTP := &http.Server{Handler: vodSrv.Handler()}
	go func() { _ = vodHTTP.Serve(ln) }()
	vodSrv.StartBackground(ctx)

	edgeCfg := edge.DefaultConfig(filepath.Join(dir, "edge"))
	edgeCfg.Server.Listen = edgetest.FreePort(t)
	edgeCfg.Server.Openresty = openrestyBin
	edgeCfg.Server.Workers = 1
	edgeCfg.Storage.Stores["local"] = objects
	edgeCfg.ControlPlane.Endpoint = "http://" + ln.Addr().String()
	edgeCfg.ControlPlane.SyncInterval = 200 * time.Millisecond
	edgeCfg.ControlPlane.UsageInterval = time.Second
	edgeNode, err := edge.New(edgeCfg, logger())
	if err != nil {
		t.Fatalf("edge: %v", err)
	}
	edgeBase := "http://" + edgeCfg.Server.Listen
	runDone := make(chan error, 1)
	go func() { runDone <- edgeNode.Run(ctx) }()
	waitEdgeHealthy(t, edgeBase)
	// Run starts the background loops itself; the runtime directory sits
	// next to the cache directory and holds the nginx pid file.
	runDir := filepath.Join(filepath.Dir(edgeCfg.Cache.Dir), "run")

	t.Cleanup(func() {
		cancel()
		edgeNode.Close()
		select {
		case <-runDone:
		case <-time.After(30 * time.Second):
			t.Errorf("edge Run did not return within 30s")
		}
		assertNoNginx(t, runDir)
		shutCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = vodHTTP.Shutdown(shutCtx)
		vodSrv.Close()
		mpsHTTP.Close()
		mpsSrv.Close()
	})
	return &env{
		client:   openapi.NewClient("http://"+ln.Addr().String(), demoAK, demoSK, vod.APIVersion),
		edgeBase: edgeBase,
		dir:      dir,
	}
}

// waitEdgeHealthy polls the edge /healthz until the manager answers.
func waitEdgeHealthy(t *testing.T, base string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := client.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("edge did not become healthy at %s: %v", base, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// assertNoNginx fails the test while the data plane pid file still names
// a living process (the cleanup of every edge start must leave none).
func assertNoNginx(t *testing.T, runDir string) {
	t.Helper()
	pidFile := filepath.Join(runDir, "nginx.pid")
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return // pid file gone: the data plane shut down
		}
		pid, perr := strconv.Atoi(strings.TrimSpace(string(raw)))
		if perr == nil && !nginxAlive(pid) {
			return // pid file lingers but the process is dead
		}
		if time.Now().After(deadline) {
			t.Fatalf("nginx pid %s is still alive after Close", strings.TrimSpace(string(raw)))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func nginxAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func (e *env) do(t *testing.T, action string, params map[string]any) map[string]any {
	t.Helper()
	out, err := e.client.Do(context.Background(), action, params)
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return out
}

func (e *env) wait(t *testing.T, what string, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// edgeGet fetches a path (with query) from the edge using the playback domain.
func (e *env) edgeGet(t *testing.T, rawURL string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("bad url %q: %v", rawURL, err)
	}
	req, err := http.NewRequest(http.MethodGet, e.edgeBase+u.RequestURI(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = u.Host
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("edge request: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, body
}

func (e *env) sample(t *testing.T) string {
	t.Helper()
	out := filepath.Join(e.dir, "sample.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=640x360:rate=25:duration=5",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=5",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate sample: %v: %s", err, b)
	}
	return out
}

func TestUploadTranscodeAndPlayThroughEdge(t *testing.T) {
	e := newEnv(t)
	sample := e.sample(t)
	st, _ := os.Stat(sample)

	// 1. Upload with automatic transcoding (the default template group).
	ticket := e.do(t, "CreateUploadVideo", map[string]any{
		"Title": "E2E", "FileName": "sample.mp4", "FileSize": st.Size(), "TemplateGroupId": 1,
	})
	videoID := ticket["VideoId"].(string)
	authRaw, _ := base64.StdEncoding.DecodeString(ticket["UploadAuth"].(string))
	var auth struct {
		UploadToken string `json:"UploadToken"`
	}
	_ = json.Unmarshal(authRaw, &auth)
	f, _ := os.Open(sample)
	defer f.Close()
	uploadURL := e.client.Endpoint + "/upload/video/" + videoID + "?token=" + url.QueryEscape(auth.UploadToken)
	req, _ := http.NewRequest(http.MethodPut, uploadURL, f)
	req.ContentLength = st.Size()
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("upload: %v %v", err, resp)
	}
	resp.Body.Close()

	// 2. Wait for the transcode task.
	var task map[string]any
	e.wait(t, "transcode", 3*time.Minute, func() bool {
		list := e.do(t, "ListTranscodeTask", map[string]any{"VideoId": videoID})["TranscodeTaskList"].([]any)
		if len(list) == 0 {
			return false
		}
		task = list[0].(map[string]any)
		return task["Status"] == "success" || task["Status"] == "fail"
	})
	if task["Status"] != "success" {
		t.Fatalf("transcode failed: %v", task)
	}

	// 3. Play information with signed URLs.
	play := e.do(t, "GetPlayInfo", map[string]any{"VideoId": videoID})
	list := play["PlayInfoList"].([]any)
	if len(list) != 3 {
		t.Fatalf("expected 3 renditions, got %d", len(list))
	}
	masterURL := ""
	for _, raw := range list {
		pi := raw.(map[string]any)
		u, _ := url.Parse(pi["PlayURL"].(string))
		if u.Host != domain {
			t.Errorf("play url host = %s", u.Host)
		}
		if pi["MasterPlayURL"] != nil && pi["MasterPlayURL"].(string) != "" {
			masterURL = pi["MasterPlayURL"].(string)
		}
	}
	if masterURL == "" {
		t.Fatal("no master play url")
	}

	// 4. The edge must know the domain.
	e.wait(t, "edge domain sync", 10*time.Second, func() bool {
		r, _ := e.edgeGet(t, "http://"+domain+"/", nil)
		return r.StatusCode != http.StatusNotFound
	})

	// 5. Master playlist through the edge: MISS, then HIT, with rewritten URIs.
	r, body := e.edgeGet(t, masterURL, nil)
	if r.StatusCode != 200 || r.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("master: status=%d cache=%q", r.StatusCode, r.Header.Get("X-Cache"))
	}
	if ct := r.Header.Get("Content-Type"); !strings.Contains(ct, "mpegurl") {
		t.Errorf("master content type = %q", ct)
	}
	r2, _ := e.edgeGet(t, masterURL, nil)
	if r2.Header.Get("X-Cache") != "HIT" {
		t.Errorf("second master request: X-Cache = %q, want HIT", r2.Header.Get("X-Cache"))
	}
	variants, err := hlsutil.ParseMaster(body)
	if err != nil || len(variants) != 3 {
		t.Fatalf("master playlist: %v (%d variants)\n%s", err, len(variants), body)
	}
	masterPath := mustPath(t, masterURL)
	for _, v := range variants {
		if v.Bandwidth < 100000 {
			t.Errorf("variant %s bandwidth %d", v.URI, v.Bandwidth)
		}
		variantURL := "http://" + domain + pathJoin(masterPath, v.URI)
		if !strings.Contains(v.URI, "auth_key=") || !strings.Contains(v.URI, "auth_path=") {
			t.Errorf("variant URI is not signed: %s", v.URI)
		}
		vr, vbody := e.edgeGet(t, variantURL, nil)
		if vr.StatusCode != 200 {
			t.Fatalf("variant %s: status %d %s", v.URI, vr.StatusCode, vbody)
		}
		// Segment URIs are relative to the variant playlist, not the master.
		variantPath := mustPath(t, variantURL)
		info := hlsutil.ParseMedia(vbody)
		if info.Segments < 1 || !info.EndList {
			t.Fatalf("variant %s is not a complete media playlist:\n%s", v.URI, vbody)
		}
		// First segment.
		segURI := ""
		for _, line := range strings.Split(string(vbody), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				segURI = line
				break
			}
		}
		if !strings.Contains(segURI, "auth_key=") {
			t.Errorf("segment URI is not signed: %s", segURI)
		}
		sr, sbody := e.edgeGet(t, "http://"+domain+pathJoin(variantPath, segURI), nil)
		if sr.StatusCode != 200 || len(sbody) < 1000 {
			t.Fatalf("segment: status %d, %d bytes", sr.StatusCode, len(sbody))
		}
		if ct := sr.Header.Get("Content-Type"); ct != "video/mp2t" {
			t.Errorf("segment content type = %q", ct)
		}
		// Range request on the segment.
		rr, rbody := e.edgeGet(t, "http://"+domain+pathJoin(variantPath, segURI), map[string]string{"Range": "bytes=0-99"})
		if rr.StatusCode != http.StatusPartialContent || len(rbody) != 100 || !strings.HasPrefix(rr.Header.Get("Content-Range"), "bytes 0-99/") {
			t.Errorf("range request: status %d, %d bytes, Content-Range %q", rr.StatusCode, len(rbody), rr.Header.Get("Content-Range"))
		}
	}

	// 6. URL authentication: no signature, tampered path and expired key are rejected.
	r, _ = e.edgeGet(t, "http://"+domain+masterPath, nil)
	if r.StatusCode != http.StatusForbidden {
		t.Errorf("unsigned request: status %d, want 403", r.StatusCode)
	}
	other := "/video/" + strings.Repeat("0", 32) + "/hls.m3u8"
	r, _ = e.edgeGet(t, "http://"+domain+other+mustQuery(t, masterURL), nil)
	if r.StatusCode != http.StatusForbidden {
		t.Errorf("signature replayed on another path: status %d, want 403", r.StatusCode)
	}
	expired := strings.Replace(mustQuery(t, masterURL), "auth_key=", "auth_key=1", 1)
	r, _ = e.edgeGet(t, "http://"+domain+masterPath+expired, nil)
	if r.StatusCode != http.StatusForbidden {
		t.Errorf("expired signature: status %d, want 403", r.StatusCode)
	}

	// 7. Refresh purges the cache entry; the next request is a MISS again.
	e.do(t, "RefreshVodObjectCaches", map[string]any{"ObjectPath": masterURL, "ObjectType": "File"})
	e.wait(t, "refresh task", 15*time.Second, func() bool {
		tasks := e.do(t, "DescribeVodRefreshTasks", nil)["RefreshTaskList"].([]any)
		return len(tasks) == 1 && tasks[0].(map[string]any)["Status"] == "success"
	})
	r, _ = e.edgeGet(t, masterURL, nil)
	if r.Header.Get("X-Cache") != "MISS" {
		t.Errorf("after refresh: X-Cache = %q, want MISS", r.Header.Get("X-Cache"))
	}

	// 8. Preload fetches the object back into the cache.
	e.do(t, "PreloadVodObjectCaches", map[string]any{"ObjectPath": masterURL})
	e.wait(t, "preload task", 15*time.Second, func() bool {
		tasks := e.do(t, "DescribeVodPreloadTasks", nil)["PreloadTaskList"].([]any)
		return len(tasks) == 1 && tasks[0].(map[string]any)["Status"] == "success"
	})
	r, _ = e.edgeGet(t, masterURL, nil)
	if r.Header.Get("X-Cache") != "HIT" {
		t.Errorf("after preload: X-Cache = %q, want HIT", r.Header.Get("X-Cache"))
	}

	// 9. The edge reports usage to VOD.
	e.wait(t, "usage report", 30*time.Second, func() bool {
		usage := e.do(t, "DescribeVodDomainUsageData", map[string]any{"DomainName": domain})["DomainUsageDataList"].([]any)
		return len(usage) > 0 && usage[0].(map[string]any)["Flow"].(float64) > 0
	})

	// 10. Unknown domains are not served.
	r, _ = e.edgeGet(t, "http://unknown.example.com/anything", nil)
	if r.StatusCode != http.StatusNotFound {
		t.Errorf("unknown domain: status %d, want 404", r.StatusCode)
	}
}

func mustPath(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Path
}

func mustQuery(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return "?" + u.RawQuery
}

// pathJoin resolves a (possibly relative) playlist URI against the directory
// of the playlist path, keeping the query string.
func pathJoin(basePath, ref string) string {
	ru, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	dir := basePath[:strings.LastIndex(basePath, "/")+1]
	out := dir + strings.TrimPrefix(ru.Path, "./")
	if ru.RawQuery != "" {
		out += "?" + ru.RawQuery
	}
	return out
}
