package edge_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// A freshly started OpenResty accepts connections before the manager has
// pushed the domain configuration. Requests of that window are answered
// 503, never the 404 of an unknown domain: a load balancer must not take
// the 404 for "unknown host" nor cache it.
func TestStartupAnswersServiceUnavailableUntilStatePushed(t *testing.T) {
	bin := edgetest.FindOpenResty(t)
	// Unix sockets need a short path; t.TempDir() is too long on macOS.
	dir, err := os.MkdirTemp("/tmp", "ov-edge-su-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	cfg := edge.DefaultConfig(dir)
	cfg.Engine = edge.EngineOpenresty
	cfg.Server.Openresty = bin
	cfg.Server.Listen = "127.0.0.1:" + freePortForTest(t)
	// One worker keeps the readiness of every answer in step.
	cfg.Server.Workers = 1
	// No control plane: the manager pushes the persisted state, which is
	// empty here, so an object request is 404 once the data plane is ready.
	cfg.ControlPlane.Endpoint = "http://127.0.0.1:1"
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	node, err := edge.New(cfg, logger)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = node.Close() })

	runCtx, cancelRun := context.WithCancel(context.Background())
	t.Cleanup(cancelRun)
	go func() { _ = node.Run(runCtx) }()

	// Poll from the first moment a connection is accepted. Before the
	// state push every answer must be 503; afterwards the domain is unknown
	// here, which is 404. /healthz agrees with that state: 503 "starting"
	// before, 200 "ok" after. The push can land between two polls, so the
	// two sequences are checked on their own: each must go from starting
	// to ready without ever going back.
	deadline := time.Now().Add(20 * time.Second)
	objReady, healthReady := false, false
	sawStarting, sawHealthStarting := false, false
	for time.Now().Before(deadline) && !(objReady && healthReady) {
		resp, err := getRaw(node.Addr(), "vod.example.com", "/a.ts")
		if err != nil {
			time.Sleep(2 * time.Millisecond)
			continue
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusServiceUnavailable:
			if objReady {
				t.Fatal("object request: a 503 followed an answer of the ready state")
			}
			sawStarting = true
		case http.StatusNotFound:
			objReady = true
		default:
			t.Fatalf("object request status %d during start-up, want 503 before the state push and 404 after it", resp.StatusCode)
		}

		h, body, err := getHealth(node.Addr())
		if err != nil {
			t.Fatalf("/healthz while the data plane accepts requests: %v", err)
		}
		switch {
		case h == http.StatusServiceUnavailable && strings.Contains(body, `"status":"starting"`):
			if healthReady {
				t.Fatalf("/healthz: a 503 followed a 200 (%s)", body)
			}
			sawHealthStarting = true
		case h == http.StatusOK && strings.Contains(body, `"status":"ok"`):
			healthReady = true
		default:
			t.Fatalf("/healthz answered %d %s, want 503 starting or 200 ok", h, body)
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !objReady || !healthReady {
		t.Fatalf("the data plane did not reach the ready state within 20s (object ready %v, healthz ready %v)", objReady, healthReady)
	}
	if !sawStarting || !sawHealthStarting {
		t.Log("the start-up window was not observed: the state was pushed before the first answer")
	}
}

// getHealth returns the status and body of /healthz.
func getHealth(addr string) (int, string, error) {
	resp, err := getRaw(addr, "edge", "/healthz")
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), err
}

func freePortForTest(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func getRaw(addr, host, target string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+target, nil)
	if err != nil {
		return nil, err
	}
	req.Host = host
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	return client.Do(req)
}
