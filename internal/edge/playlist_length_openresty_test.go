package edge_test

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// TestPlaylistAlwaysCarriesContentLength: a rewritten playlist always has
// an exact Content-Length and is never sent chunked, on every path that can
// serve one (first fetch, cache hit, bypass, revalidated, stale, HEAD) and
// whatever request headers the client sends. Native HLS players rely on
// the length; keeping it is the reason playlists are fetched through a
// buffered subrequest instead of being rewritten in the output filter
// (ADR 0037).
func TestPlaylistAlwaysCarriesContentLength(t *testing.T) {
	edgetest.FindOpenResty(t)
	originOK := &atomic.Bool{}
	originOK.Store(true)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !originOK.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Header().Set("ETag", `"PL1"`)
		if r.Header.Get("If-None-Match") == `"PL1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = io.WriteString(w, plLengthPlaylist)
	}))
	t.Cleanup(origin.Close)

	cached := dtAuthDomain("pl-length.example.com", 60, "a")
	bypass := dtAuthDomain("pl-bypass.example.com", 0, "a")
	// A short TTL lets the test reach the revalidated and the stale path.
	fresh := dtAuthDomain("pl-fresh.example.com", 2, "a")
	fresh.OriginType = "self"
	fresh.OriginAddress = origin.URL
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{cached, bypass, fresh}})
	cfg := edge.Config{}
	// Development mode: the fake origin listens on 127.0.0.1.
	cfg.AllowPrivateOrigins = true
	e := edgetest.Start(t, cfg, ctl)
	e.Put("video/1/index.m3u8", plLengthPlaylist)

	const path = "/video/1/index.m3u8"
	// want is the rewritten body: every URI of the playlist carries the
	// request's auth_key and the verified path.
	wantBody := func(key string) string {
		return strings.Join([]string{
			"#EXTM3U",
			"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=1280x720",
			"v/720.m3u8?auth_key=" + key + "&auth_path=%2Fvideo%2F1%2Findex.m3u8",
			"#EXT-X-STREAM-INF:BANDWIDTH=400000",
			"v/360p.m3u8?auth_key=" + key + "&auth_path=%2Fvideo%2F1%2Findex.m3u8",
			"#EXT-X-MAP:URI=\"init.mp4?auth_key=" + key + "&auth_path=%2Fvideo%2F1%2Findex.m3u8\"",
			"",
		}, "\n")
	}

	// check asserts an exact length for a plain GET answer.
	check := func(step, host string, hdr map[string]string, wantCache string) string {
		t.Helper()
		key := dtAuthKeyFor("a", path, time.Now().Unix())
		resp, body := e.Get(host, path+"?auth_key="+key, hdr)
		if resp.Header.Get("X-Cache") != wantCache {
			t.Errorf("%s: X-Cache %q, want %q", step, resp.Header.Get("X-Cache"), wantCache)
		}
		if string(body) != wantBody(key) {
			t.Fatalf("%s: body was not the rewritten playlist:\n%s", step, body)
		}
		if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(body)) {
			t.Errorf("%s: Content-Length %q, want %d (the length of the rewritten playlist)", step, got, len(body))
		}
		if resp.ContentLength != int64(len(body)) {
			t.Errorf("%s: parsed Content-Length %d, want %d", step, resp.ContentLength, len(body))
		}
		if len(resp.TransferEncoding) != 0 {
			t.Errorf("%s: Transfer-Encoding %v: the playlist must not be sent chunked", step, resp.TransferEncoding)
		}
		return key
	}

	check("first fetch", cached.DomainName, nil, "MISS")
	check("cache hit", cached.DomainName, nil, "HIT")
	// Headers a player may send must not change the answer: the playlist
	// is always complete and its length exact.
	check("cache hit with a byte range", cached.DomainName, map[string]string{"Range": "bytes=0-9"}, "HIT")
	check("cache hit with If-Range", cached.DomainName, map[string]string{"If-Range": `"PL1"`, "Range": "bytes=0-9"}, "HIT")
	check("cache hit with If-Modified-Since", cached.DomainName, map[string]string{"If-Modified-Since": "Thu, 01 Jan 1970 00:00:00 GMT"}, "HIT")
	check("cache hit with Accept-Encoding", cached.DomainName, map[string]string{"Accept-Encoding": "gzip, deflate, br"}, "HIT")
	check("bypass, TTL 0", bypass.DomainName, nil, "BYPASS")
	check("bypass, TTL 0, again", bypass.DomainName, nil, "BYPASS")
	check("short TTL, first fetch", fresh.DomainName, nil, "MISS")
	time.Sleep(3 * time.Second)
	check("expired, origin confirms 304", fresh.DomainName, nil, "REVALIDATED")
	originOK.Store(false)
	time.Sleep(3 * time.Second)
	check("expired, origin down: stale copy", fresh.DomainName, nil, "STALE")

	// HEAD answers the length of the rewritten playlist without a body.
	key := dtAuthKeyFor("a", path, time.Now().Unix())
	resp, body := e.Do(http.MethodHead, cached.DomainName, path+"?auth_key="+key, nil)
	want := int64(len(wantBody(key)))
	if resp.StatusCode != http.StatusOK || len(body) != 0 {
		t.Errorf("HEAD: status %d, %d body bytes, want 200 without a body", resp.StatusCode, len(body))
	}
	if resp.ContentLength != want {
		t.Errorf("HEAD: Content-Length %d, want %d (the length of the rewritten playlist)", resp.ContentLength, want)
	}

	// A conditional request is answered 304 without a body. The validator
	// is the ETag of the previous answer (the fs store derives its own).
	key = dtAuthKeyFor("a", path, time.Now().Unix())
	resp, body = e.Get(cached.DomainName, path+"?auth_key="+key, nil)
	etag := resp.Header.Get("ETag")
	if resp.StatusCode != http.StatusOK || etag == "" {
		t.Fatalf("before the conditional request: status %d ETag %q, want 200 with an ETag", resp.StatusCode, etag)
	}
	resp, body = e.Get(cached.DomainName, path+"?auth_key="+dtAuthKeyFor("a", path, time.Now().Unix()), map[string]string{"If-None-Match": etag})
	if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Errorf("If-None-Match: status %d, %d body bytes, want 304 without a body", resp.StatusCode, len(body))
	}
	if resp.Header.Get("ETag") != etag {
		t.Errorf("304: ETag %q, want the validator %q", resp.Header.Get("ETag"), etag)
	}
}

// TestPlaylistContentLengthOverHTTP2: the TLS listener speaks HTTP/2, and a
// rewritten playlist carries its exact length there as well. Players on
// HTTPS (Safari, iOS, smart TVs) fetch playlists over this path.
func TestPlaylistContentLengthOverHTTP2(t *testing.T) {
	edgetest.FindOpenResty(t)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		dtAuthDomain("pl-h2.example.com", 60, "a"),
	}})
	dir, err := os.MkdirTemp("/tmp", "ov-edge-h2-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	certPath, keyPath := dtSelfCert(t, dir)
	cfg := edge.Config{}
	cfg.Server.TLSListen = edgetest.AddrOf(t)
	cfg.Server.TLSCert = certPath
	cfg.Server.TLSKey = keyPath
	e := edgetest.Start(t, cfg, ctl)
	e.Put("video/1/index.m3u8", plLengthPlaylist)

	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, // self signed test certificate
		ForceAttemptHTTP2: true,
	}, Timeout: 10 * time.Second}
	for _, cache := range []string{"MISS", "HIT"} {
		const path = "/video/1/index.m3u8"
		key := dtAuthKeyFor("a", path, time.Now().Unix())
		req, err := http.NewRequest(http.MethodGet, "https://"+cfg.Server.TLSListen+path+"?auth_key="+key, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "pl-h2.example.com"
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("https GET: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.ProtoMajor != 2 {
			t.Errorf("%s: negotiated HTTP/%d, want 2", cache, resp.ProtoMajor)
		}
		if resp.Header.Get("X-Cache") != cache {
			t.Errorf("%s: X-Cache %q", cache, resp.Header.Get("X-Cache"))
		}
		if !strings.Contains(string(body), "v/720.m3u8?auth_key="+key+"&auth_path=%2Fvideo%2F1%2Findex.m3u8") {
			t.Fatalf("%s: the playlist was not rewritten:\n%s", cache, body)
		}
		if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(body)) {
			t.Errorf("%s: Content-Length %q, want %d (the length of the rewritten playlist)", cache, got, len(body))
		}
		if resp.ContentLength != int64(len(body)) {
			t.Errorf("%s: parsed Content-Length %d, want %d", cache, resp.ContentLength, len(body))
		}
	}
}

// plLengthPlaylist is a master playlist with a variant URI that has no
// query, one after another tag and a tag carrying a URI attribute.
const plLengthPlaylist = `#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=1280x720
v/720.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=400000
v/360p.m3u8
#EXT-X-MAP:URI="init.mp4"
`
