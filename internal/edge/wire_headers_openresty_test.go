package edge_test

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// TestWireHeadersAreCanonical reads the HTTP/1.1 answer from the wire
// instead of through net/http (which joins repeated headers and folds
// names). Three properties only the raw bytes prove: every header appears
// once (Accept-Ranges was sent twice on answers from a cache file, because
// it is a special field in nginx and writing it from Lua did not replace
// the origin's line), the kept upstream headers keep the canonical names
// nginx sends (Content-Length, Last-Modified), and no header is repeated.
func TestWireHeadersAreCanonical(t *testing.T) {
	edgetest.FindOpenResty(t)
	ctl := edgetest.NewControl(t)
	cors := dtDomain("wire-cors.example.com", 60)
	cors.Cors = true
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtDomain("wire.example.com", 60),
		cors,
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "0123456789")

	canonical := map[string]string{
		"content-length": "Content-Length", "last-modified": "Last-Modified",
		"content-type": "Content-Type", "etag": "ETag", "date": "Date",
		"accept-ranges": "Accept-Ranges", "cache-control": "Cache-Control",
		"via": "Via", "x-cache": "X-Cache", "x-request-id": "X-Request-Id",
		"x-content-type-options": "X-Content-Type-Options",
		"connection":             "Connection",
	}
	steps := []struct {
		what, host string
		cache      string
		extra      map[string]string
	}{
		{"first fetch", "wire.example.com", "MISS", nil},
		{"cache hit", "wire.example.com", "HIT", nil},
		{"cache hit with CORS", "wire-cors.example.com", "MISS", map[string]string{
			"Access-Control-Allow-Origin": "*", "Access-Control-Allow-Methods": "GET, HEAD, OPTIONS",
			"Access-Control-Expose-Headers": "ETag, Content-Length, Content-Range, X-Cache, X-Request-Id",
		}},
	}
	for _, st := range steps {
		status, lines := wireRequest(t, e.Addr(), st.host, "/a.ts")
		if !strings.HasPrefix(status, "HTTP/1.1 200 ") {
			t.Fatalf("%s: status line %q", st.what, status)
		}
		counts := map[string]int{}
		values := map[string]string{}
		for _, line := range lines {
			i := strings.Index(line, ":")
			if i <= 0 {
				t.Fatalf("%s: malformed header line %q", st.what, line)
			}
			name := line[:i]
			counts[strings.ToLower(name)]++
			values[strings.ToLower(name)] = strings.TrimPrefix(line[i+1:], " ")
			if want, ok := canonical[strings.ToLower(name)]; ok && name != want {
				t.Errorf("%s: header name %q is not the canonical spelling %q", st.what, name, want)
			}
		}
		for name, n := range counts {
			if n > 1 {
				t.Errorf("%s: header %q appears %d times on the wire", st.what, name, n)
			}
		}
		want := map[string]string{
			"accept-ranges": "bytes", "content-length": "10", "x-cache": st.cache,
			"content-type": "video/mp2t", "cache-control": "public, max-age=60", "via": "openvaas-edge",
		}
		for name, value := range st.extra {
			want[strings.ToLower(name)] = value
		}
		for name, value := range want {
			if got := values[name]; got != value {
				t.Errorf("%s: %s = %q, want %q", st.what, name, got, value)
			}
		}
	}
}

// TestWirePlaylistHeaderOnce: the same properties for a rewritten playlist,
// whose headers the parent request writes itself.
func TestWirePlaylistHeaderOnce(t *testing.T) {
	edgetest.FindOpenResty(t)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtAuthDomain("wire-pl.example.com", 60, "a"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("video/1/index.m3u8", plLengthPlaylist)

	const path = "/video/1/index.m3u8"
	for _, cache := range []string{"MISS", "HIT"} {
		target := path + "?auth_key=" + dtAuthKeyFor("a", path, time.Now().Unix())
		status, lines := wireRequest(t, e.Addr(), "wire-pl.example.com", target)
		if !strings.HasPrefix(status, "HTTP/1.1 200 ") {
			t.Fatalf("%s: status line %q", cache, status)
		}
		counts := map[string]int{}
		values := map[string]string{}
		for _, line := range lines {
			i := strings.Index(line, ":")
			name := line[:i]
			counts[strings.ToLower(name)]++
			values[strings.ToLower(name)] = strings.TrimPrefix(line[i+1:], " ")
			if name == "Accept-Ranges" || name == "Content-Length" || name == "Content-Type" || name == "ETag" {
				continue
			}
			if strings.ToLower(name) == name && name != "via" && name != "date" && name != "etag" && name != "server" {
				t.Errorf("%s: header name %q is not the canonical spelling", cache, name)
			}
		}
		for name, n := range counts {
			if n > 1 {
				t.Errorf("%s: header %q appears %d times on the wire", cache, name, n)
			}
		}
		if values["accept-ranges"] != "bytes" || values["cache-control"] != "private, no-store" || values["x-cache"] != cache {
			t.Errorf("%s: accept-ranges %q cache-control %q x-cache %q", cache, values["accept-ranges"], values["cache-control"], values["x-cache"])
		}
	}
}

// wireRequest sends one HTTP/1.1 request over a fresh connection and
// returns the status line and the header lines without their line ends.
func wireRequest(t *testing.T, addr, host, target string) (string, []string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", target, host)
	r := bufio.NewReader(conn)
	var lines []string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("reading the answer: %v (got %q)", err, lines)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		lines = append(lines, line)
	}
	return lines[0], lines[1:]
}
