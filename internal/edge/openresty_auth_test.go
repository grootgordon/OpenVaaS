package edge_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// The URL auth, playlist and referer tests of the Go edge
// (auth_test.go), ported one to one to the OpenResty data plane. The
// legacy tests used a fake clock; here the timestamps come from
// time.Now and every expiry boundary case takes its timestamp directly
// before its request, so the second that matters is the one the request
// runs in.

// t4AuthDomain is an enabled oss domain with URL auth of the given type
// and timeout (the legacy authDomain helper).
func t4AuthDomain(name string, typ string, timeout int64) edge.Domain {
	d := edgetest.OssDomain(name)
	d.UrlAuth = edge.URLAuth{Enabled: true, Type: typ, Key: dtPlayKey, Timeout: timeout}
	return d
}

const t4MasterPlaylist = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",URI="audio/index.m3u8"
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,URI="iframe.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=1280x720
v/720p.m3u8?x=1
#EXT-X-STREAM-INF:BANDWIDTH=400000
v/360p.m3u8
#EXT-X-MAP:URI="init.mp4"
#EXT-X-KEY:METHOD=AES-128,URI="key.bin?k=1",IV=0x1
seg/0001.ts?auth_key=stale&keep=1
https://other.example/abs.ts
//cdn.other/abs2.ts
`

const t4MediaPlaylist = `#EXTM3U
#EXT-X-TARGETDURATION:6
#EXTINF:6.0,
seg/0001.ts
#EXTINF:6.0,
seg/0002.ts?token=abc
#EXT-X-ENDLIST
`

// TestURLAuthTypesOpenresty is auth_test.go TestURLAuthTypes: the a, b
// and c signature formulas (type names case insensitive), the case
// insensitive digest comparison, tampered paths and signatures, missing
// and malformed keys, and the expiry boundary now == ts + timeout is
// valid while now > ts + timeout is not.
func TestURLAuthTypesOpenresty(t *testing.T) {
	for _, typ := range []string{"a", "b", "c", "A", "C"} {
		t.Run(typ, func(t *testing.T) {
			t.Parallel()
			ctl := edgetest.NewControl(t)
			ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
				t4AuthDomain("vod.example.com", typ, 3600),
			}})
			e := edgetest.Start(t, edge.Config{}, ctl)
			e.Put("video/1/a.ts", "hello")
			const p = "/video/1/a.ts"
			now := time.Now().Unix()
			ak := dtAuthKeyFor(typ, p, now)

			if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?auth_key="+ak, nil); resp.StatusCode != 200 {
				t.Fatalf("signed request: status %d, want 200", resp.StatusCode)
			}
			// The query string is not part of the signature.
			if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?x=1&auth_key="+ak, nil); resp.StatusCode != 200 {
				t.Errorf("extra query parameter: status %d, want 200", resp.StatusCode)
			}
			// The MD5 hex is compared case-insensitively.
			parts := strings.Split(ak, "-")
			upper := strings.Join([]string{parts[0], parts[1], parts[2], strings.ToUpper(parts[3])}, "-")
			if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?auth_key="+upper, nil); resp.StatusCode != 200 {
				t.Errorf("upper case digest: status %d, want 200", resp.StatusCode)
			}

			// Tampered path, key, timestamp or signature.
			for _, bad := range []string{
				"/video/1/b.ts?auth_key=" + ak,
				"/video/1/a.ts/../b.ts?auth_key=" + ak,
				"/video/10/a.ts?auth_key=" + ak,
				p + "?auth_key=" + strings.Join([]string{parts[0], parts[1], parts[2], strings.Repeat("0", 32)}, "-"),
				p + "?auth_key=" + strings.Join([]string{strconv.FormatInt(now+1, 10), parts[1], parts[2], parts[3]}, "-"),
			} {
				if resp, body := e.Do(http.MethodGet, "vod.example.com", bad, nil); resp.StatusCode != 403 {
					t.Errorf("tampered %q: status %d body %q, want 403", bad, resp.StatusCode, body)
				}
			}
			// A type c timestamp is hexadecimal in the first part.
			if strings.EqualFold(typ, "c") {
				other := strings.Join([]string{strconv.FormatInt(now+1, 16), parts[1], parts[2], parts[3]}, "-")
				if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?auth_key="+other, nil); resp.StatusCode != 403 {
					t.Errorf("type c tampered ts: status %d, want 403", resp.StatusCode)
				}
			}

			// The other type's formula does not validate. (Types a and c
			// share one formula and only differ in the timestamp radix,
			// so there is nothing to distinguish for c.)
			if strings.EqualFold(typ, "a") {
				if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?auth_key="+dtAuthKeyFor("b", p, now), nil); resp.StatusCode != 403 {
					t.Errorf("type b key on type a domain: status %d, want 403", resp.StatusCode)
				}
			} else if strings.EqualFold(typ, "b") {
				if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?auth_key="+dtAuthKeyFor("a", p, now), nil); resp.StatusCode != 403 {
					t.Errorf("type a key on type b domain: status %d, want 403", resp.StatusCode)
				}
			}

			// Missing or malformed.
			for _, q := range []string{
				p,
				p + "?auth_key=",
				p + "?auth_key=garbage",
				p + "?auth_key=1-2-3",
				p + "?auth_key=1-2-3-4-5",
				p + "?auth_key=x-rand123-1001-" + parts[3],
			} {
				if resp, body := e.Do(http.MethodGet, "vod.example.com", q, nil); resp.StatusCode != 403 {
					t.Errorf("malformed %q: status %d body %q, want 403", q, resp.StatusCode, body)
				}
			}

			// Expiry: now > ts + timeout is rejected, the exact boundary
			// and anything before it are valid. The timestamp is taken
			// directly before its request, so the boundary case is
			// judged in the second it was signed for.
			ts := time.Now().Unix()
			if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?auth_key="+dtAuthKeyFor(typ, p, ts-3601), nil); resp.StatusCode != 403 {
				t.Errorf("expired: status %d, want 403", resp.StatusCode)
			}
			ts = time.Now().Unix()
			if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?auth_key="+dtAuthKeyFor(typ, p, ts-3600), nil); resp.StatusCode != 200 {
				t.Errorf("expiry boundary (ts+timeout == now): status %d, want 200", resp.StatusCode)
			}
			ts = time.Now().Unix()
			if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?auth_key="+dtAuthKeyFor(typ, p, ts-3599), nil); resp.StatusCode != 200 {
				t.Errorf("within timeout: status %d, want 200", resp.StatusCode)
			}
		})
	}
}

// TestURLAuthEdgeCasesOpenresty is auth_test.go TestURLAuthEdgeCases:
// Timeout 0 never expires, a disabled URL auth accepts unsigned
// requests, and an unknown type or an empty key fails closed.
func TestURLAuthEdgeCasesOpenresty(t *testing.T) {
	t.Run("no timeout", func(t *testing.T) {
		t.Parallel()
		ctl := edgetest.NewControl(t)
		ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
			t4AuthDomain("vod.example.com", "a", 0),
		}})
		e := edgetest.Start(t, edge.Config{}, ctl)
		e.Put("a.ts", "hello")
		old := time.Now().AddDate(-20, 0, 0).Unix()
		if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts?auth_key="+dtAuthKeyFor("a", "/a.ts", old), nil); resp.StatusCode != 200 {
			t.Errorf("20 year old signature with Timeout 0: status %d, want 200", resp.StatusCode)
		}
	})
	t.Run("disabled", func(t *testing.T) {
		t.Parallel()
		d := t4AuthDomain("vod.example.com", "a", 3600)
		d.UrlAuth.Enabled = false
		ctl := edgetest.NewControl(t)
		ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
		e := edgetest.Start(t, edge.Config{}, ctl)
		e.Put("a.ts", "hello")
		if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts", nil); resp.StatusCode != 200 {
			t.Errorf("unsigned with URL auth disabled: status %d, want 200", resp.StatusCode)
		}
	})
	t.Run("unknown type fails closed", func(t *testing.T) {
		t.Parallel()
		ctl := edgetest.NewControl(t)
		ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
			t4AuthDomain("vod.example.com", "d", 3600),
		}})
		e := edgetest.Start(t, edge.Config{}, ctl)
		e.Put("a.ts", "hello")
		ak := dtAuthKeyFor("a", "/a.ts", time.Now().Unix())
		if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts?auth_key="+ak, nil); resp.StatusCode != 403 {
			t.Errorf("unknown type: status %d, want 403", resp.StatusCode)
		}
	})
	t.Run("empty key fails closed", func(t *testing.T) {
		t.Parallel()
		d := t4AuthDomain("vod.example.com", "a", 3600)
		d.UrlAuth.Key = ""
		ctl := edgetest.NewControl(t)
		ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
		e := edgetest.Start(t, edge.Config{}, ctl)
		e.Put("a.ts", "hello")
		ak := dtAuthKeyFor("a", "/a.ts", time.Now().Unix())
		if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/a.ts?auth_key="+ak, nil); resp.StatusCode != 403 {
			t.Errorf("empty domain key: status %d, want 403", resp.StatusCode)
		}
	})
}

// TestAuthPathScopeOpenresty is auth_test.go TestAuthPathScope: the
// auth_path scope covers the playlist itself, its directory and every
// resource below it, never the directory name, a sibling directory or a
// source. upload; the scope is judged on the cleaned request path and a
// relative or traversing auth_path is rejected; a root playlist covers
// the whole site.
func TestAuthPathScopeOpenresty(t *testing.T) {
	t.Parallel()
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		t4AuthDomain("vod.example.com", "a", 3600),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	for _, k := range []string{
		"video/1/index.m3u8", "video/1/seg/0001.ts", "video/1/v/720p.m3u8",
		"video/2/seg/0001.ts", "video/10/seg.ts", "video/1x/a.ts",
		"index.m3u8", "a/b.ts",
	} {
		e.Put(k, "hello")
	}
	const scope = "/video/1/index.m3u8"
	ak := dtAuthKeyFor("a", scope, time.Now().Unix())
	q := "?auth_key=" + ak + "&auth_path=" + "%2Fvideo%2F1%2Findex.m3u8"

	for _, p := range []string{
		scope,                  // the playlist itself
		"/video/1/seg/0001.ts", // a segment under its directory
		"/video/1/v/720p.m3u8", // a variant playlist
	} {
		if resp, body := e.Do(http.MethodGet, "vod.example.com", p+q, nil); resp.StatusCode != 200 {
			t.Errorf("in scope %q: status %d body %q, want 200", p, resp.StatusCode, body)
		}
	}
	// The directory itself is neither the playlist nor a file below it.
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/video/1"+q, nil); resp.StatusCode != 403 {
		t.Errorf("the scope directory: status %d, want 403", resp.StatusCode)
	}
	for _, p := range []string{
		"/video/2/seg/0001.ts",
		"/video/10/seg.ts",
		"/video/1x/a.ts",
		"/video/1/../2/seg/0001.ts",
		"/video/11/index.m3u8",
	} {
		if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+q, nil); resp.StatusCode != 403 {
			t.Errorf("out of scope %q: status %d, want 403", p, resp.StatusCode)
		}
	}
	// The scope is checked on the cleaned path: a traversal that stays
	// inside the directory is authorized (the object is simply missing),
	// one that leaves it is not.
	if resp, body := e.Do(http.MethodGet, "vod.example.com", "/video/1/a/../b.ts"+q, nil); resp.StatusCode != 404 {
		t.Errorf("traversal inside the scope (missing object): status %d body %q, want 404", resp.StatusCode, body)
	}
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/video/1x/../1/seg/0001.ts"+q, nil); resp.StatusCode != 200 {
		t.Errorf("traversal into the scope: status %d, want 200", resp.StatusCode)
	}

	// Without auth_path the same signature only covers the playlist.
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", scope+"?auth_key="+ak, nil); resp.StatusCode != 200 {
		t.Errorf("playlist with the self signature: status %d, want 200", resp.StatusCode)
	}
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/video/1/seg/0001.ts?auth_key="+ak, nil); resp.StatusCode != 403 {
		t.Errorf("segment with the playlist signature: status %d, want 403", resp.StatusCode)
	}

	// auth_path must be the path that was signed.
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/video/2/seg/0001.ts?auth_key="+ak+"&auth_path=%2Fvideo%2F2%2Findex.m3u8", nil); resp.StatusCode != 403 {
		t.Errorf("auth_path other than the signed one: status %d, want 403", resp.StatusCode)
	}
	// A relative or traversing auth_path is rejected.
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/video/1/seg/0001.ts?auth_key="+ak+"&auth_path=video%2F1%2Findex.m3u8", nil); resp.StatusCode != 403 {
		t.Errorf("relative auth_path: status %d, want 403", resp.StatusCode)
	}
	if resp, _ := e.Do(http.MethodGet, "vod.example.com", "/video/1/seg/0001.ts?auth_key="+ak+"&auth_path=%2Fvideo%2F1%2F..%2F1%2Findex.m3u8", nil); resp.StatusCode != 403 {
		t.Errorf("traversing auth_path: status %d, want 403", resp.StatusCode)
	}

	// A playlist at the root covers the whole site.
	rootKey := dtAuthKeyFor("a", "/index.m3u8", time.Now().Unix())
	for _, p := range []string{"/index.m3u8", "/a/b.ts", "/video/1/index.m3u8"} {
		if resp, _ := e.Do(http.MethodGet, "vod.example.com", p+"?auth_key="+rootKey+"&auth_path=%2Findex.m3u8", nil); resp.StatusCode != 200 {
			t.Errorf("root scope %q: status %d, want 200", p, resp.StatusCode)
		}
	}
}

// TestPlaylistRewriteOpenresty is auth_test.go TestPlaylistRewrite: the
// exact rewritten master and media playlist bodies, the corrected
// Content-Length, the cache holding the origin bytes while every answer
// is rewritten for its own signature, the scope propagated into the
// rewritten URIs, untouched playlists on a domain without URL auth, and
// a TTL 0 (bypassed) playlist that is rewritten as well.
func TestPlaylistRewriteOpenresty(t *testing.T) {
	t.Parallel()
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{
		t4AuthDomain("vod.example.com", "a", 3600),
		edgetest.OssDomain("plain.example.com"),
	}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("video/1/index.m3u8", t4MasterPlaylist)
	e.Put("video/1/v/720p.m3u8", t4MediaPlaylist)
	for _, k := range []string{"video/1/v/360p.m3u8", "video/1/init.mp4", "video/1/key.bin", "video/1/audio/index.m3u8", "video/1/seg/0001.ts", "video/1/seg/0002.ts", "video/1/iframe.m3u8"} {
		e.Put(k, "hello")
	}
	const scope = "/video/1/index.m3u8"
	ak := dtAuthKeyFor("a", scope, time.Now().Unix())
	suffix := "?auth_key=" + ak + "&auth_path=%2Fvideo%2F1%2Findex.m3u8"

	resp, body := e.Do(http.MethodGet, "vod.example.com", scope+suffix, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200 (body %q)", resp.StatusCode, body)
	}
	if got := resp.Header.Get("X-Cache"); got != "MISS" {
		t.Errorf("X-Cache = %q, want MISS", got)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/vnd.apple.mpegurl" {
		t.Errorf("Content-Type = %q", got)
	}
	want := strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-VERSION:3",
		`#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",URI="audio/index.m3u8` + suffix + `"`,
		`#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,URI="iframe.m3u8` + suffix + `"`,
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=1280x720",
		"v/720p.m3u8?x=1&auth_key=" + ak + "&auth_path=%2Fvideo%2F1%2Findex.m3u8",
		"#EXT-X-STREAM-INF:BANDWIDTH=400000",
		"v/360p.m3u8" + suffix,
		`#EXT-X-MAP:URI="init.mp4` + suffix + `"`,
		`#EXT-X-KEY:METHOD=AES-128,URI="key.bin?k=1&auth_key=` + ak + `&auth_path=%2Fvideo%2F1%2Findex.m3u8",IV=0x1`,
		"seg/0001.ts?keep=1&auth_key=" + ak + "&auth_path=%2Fvideo%2F1%2Findex.m3u8",
		"https://other.example/abs.ts",
		"//cdn.other/abs2.ts",
		"",
	}, "\n")
	if string(body) != want {
		t.Fatalf("rewritten master playlist =\n%q\nwant\n%q", body, want)
	}
	if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(want)) {
		t.Errorf("Content-Length = %q, want %d", got, len(want))
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Error("the playlist answer carries no ETag")
	}

	// Every rewritten URI is accepted by the edge.
	for _, uri := range []string{
		"audio/index.m3u8", "iframe.m3u8", "v/720p.m3u8?x=1", "v/360p.m3u8", "init.mp4", "key.bin?k=1", "seg/0001.ts?keep=1",
	} {
		target := "/video/1/" + uri
		if !strings.Contains(uri, "?") {
			target += suffix
		} else {
			target += "&auth_key=" + ak + "&auth_path=%2Fvideo%2F1%2Findex.m3u8"
		}
		if resp, body := e.Do(http.MethodGet, "vod.example.com", target, nil); resp.StatusCode != 200 {
			t.Errorf("rewritten URI %q: status %d body %q, want 200", uri, resp.StatusCode, body)
		}
	}

	// A matching If-None-Match is answered 304 with the ETag and no
	// body, exactly like the Go edge (server.go serveFile answered 304
	// before the rewrite); the answer comes from the edge, the rewrite
	// is not needed.
	resp, body = e.Do(http.MethodGet, "vod.example.com", scope+suffix, map[string]string{"If-None-Match": etag})
	if resp.StatusCode != 304 || len(body) != 0 {
		t.Fatalf("If-None-Match on a playlist: status %d body %q, want an empty 304", resp.StatusCode, body)
	}
	if got := resp.Header.Get("ETag"); got != etag {
		t.Errorf("304 ETag = %q, want %q", got, etag)
	}
	// The weak, star and list forms match like the Go etagMatches.
	for _, inm := range []string{"W/" + etag, "*", `"other", ` + etag} {
		if resp, _ = e.Do(http.MethodGet, "vod.example.com", scope+suffix, map[string]string{"If-None-Match": inm}); resp.StatusCode != 304 {
			t.Errorf("If-None-Match %q: status %d, want 304", inm, resp.StatusCode)
		}
	}
	if resp, _ = e.Do(http.MethodGet, "vod.example.com", scope+suffix, map[string]string{"If-None-Match": `"other"`}); resp.StatusCode != 200 {
		t.Errorf("non matching If-None-Match: status %d, want 200", resp.StatusCode)
	}

	// HEAD keeps answering the rewritten length without a body.
	resp, body = e.Do(http.MethodHead, "vod.example.com", scope+suffix, nil)
	if resp.StatusCode != 200 || len(body) != 0 {
		t.Fatalf("HEAD: status %d body %q, want an empty 200", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(want)) {
		t.Errorf("HEAD Content-Length = %q, want the rewritten length %d", got, len(want))
	}

	// The cache holds the origin bytes (the legacy test read the cache
	// file; the second request here is a HIT and is rewritten again from
	// the cached copy).
	resp, body = e.Do(http.MethodGet, "vod.example.com", scope+suffix, nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("second request: status %d X-Cache %q", resp.StatusCode, resp.Header.Get("X-Cache"))
	}
	if string(body) != want {
		t.Fatalf("rewritten HIT body =\n%q\nwant\n%q", body, want)
	}

	// Media playlist requested with the master scope: segments carry the
	// path that was actually verified.
	resp, body = e.Do(http.MethodGet, "vod.example.com", "/video/1/v/720p.m3u8"+suffix, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("media playlist: status %d", resp.StatusCode)
	}
	wantMedia := strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-TARGETDURATION:6",
		"#EXTINF:6.0,",
		"seg/0001.ts" + suffix,
		"#EXTINF:6.0,",
		"seg/0002.ts?token=abc&auth_key=" + ak + "&auth_path=%2Fvideo%2F1%2Findex.m3u8",
		"#EXT-X-ENDLIST",
		"",
	}, "\n")
	if string(body) != wantMedia {
		t.Fatalf("rewritten media playlist =\n%q\nwant\n%q", body, wantMedia)
	}

	// Without auth_path the request path is verified and propagated.
	self := dtAuthKeyFor("a", "/video/1/v/360p.m3u8", time.Now().Unix())
	resp, body = e.Do(http.MethodGet, "vod.example.com", "/video/1/v/360p.m3u8?auth_key="+self, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("self signed playlist: status %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), "auth_path=%2Fvideo%2F1%2Fv%2F360p.m3u8") {
		t.Errorf("playlist was not rewritten with the request path: %q", body)
	}
	if resp, _ = e.Do(http.MethodGet, "vod.example.com", "/video/1/v/720p.m3u8?auth_key="+self+"&auth_path=%2Fvideo%2F1%2Fv%2F360p.m3u8", nil); resp.StatusCode != 200 {
		t.Errorf("media playlist under the 360p scope: status %d, want 200", resp.StatusCode)
	}

	// No URL auth on the domain: playlists are served untouched.
	resp, body = e.Do(http.MethodGet, "plain.example.com", scope, nil)
	if resp.StatusCode != 200 || string(body) != t4MasterPlaylist {
		t.Fatalf("plain playlist: status %d body %q, want the origin bytes", resp.StatusCode, body)
	}

	// A playlist fetched without caching is rewritten as well.
	e.Put("video/1/live.m3u8", t4MediaPlaylist)
	live := t4AuthDomain("vod.example.com", "a", 3600)
	live.CacheExpired = []edge.CacheRule{{Type: "suffix", Content: "m3u8", TTL: 0}}
	ctl.SetDomains(edgetest.DomainsResponse{Version: 2, Domains: []edge.Domain{live}})
	e.Sync()
	liveKey := dtAuthKeyFor("a", "/video/1/live.m3u8", time.Now().Unix())
	resp, body = e.Do(http.MethodGet, "vod.example.com", "/video/1/live.m3u8?auth_key="+liveKey, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("bypassed playlist: status %d", resp.StatusCode)
	}
	if got := resp.Header.Get("X-Cache"); got != "BYPASS" {
		t.Errorf("bypassed playlist X-Cache = %q, want BYPASS", got)
	}
	if !strings.Contains(string(body), "seg/0001.ts?auth_key="+liveKey+"&auth_path=%2Fvideo%2F1%2Flive.m3u8\n") {
		t.Errorf("bypassed playlist was not rewritten: %q", body)
	}
}

// TestRefererRulesOpenresty is auth_test.go TestRefererRules: the
// white/black list matrix with wildcards, case and port handling, empty
// referers with and without AllowEmpty, the black list winning over the
// white list, domains without rules passing everything, and the referer
// check running before OPTIONS.
func TestRefererRulesOpenresty(t *testing.T) {
	t.Parallel()
	white := edgetest.OssDomain("white.example.com")
	white.Referer = edge.RefererRule{WhiteList: []string{"*.example.com"}, BlackList: []string{"bad.example.com"}, AllowEmpty: true}
	strict := edgetest.OssDomain("strict.example.com")
	strict.Referer = edge.RefererRule{WhiteList: []string{"*.example.com", "exact.test"}, AllowEmpty: false}
	black := edgetest.OssDomain("black.example.com")
	black.Referer = edge.RefererRule{BlackList: []string{"*.evil.com", "spam.test"}}
	none := edgetest.OssDomain("none.example.com")
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{white, strict, black, none}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("a.ts", "hello")

	cases := []struct {
		host, referer string
		want          int
	}{
		{"white.example.com", "", 200},
		{"white.example.com", "http://www.example.com/page", 200},
		{"white.example.com", "https://WWW.Example.COM:8443/page", 200},
		{"white.example.com", "http://example.com/", 403},
		{"white.example.com", "http://evil.com/", 403},
		{"white.example.com", "http://bad.example.com/", 403},
		{"white.example.com", "not a url", 200},
		{"strict.example.com", "", 403},
		{"strict.example.com", "http://www.example.com/", 200},
		{"strict.example.com", "http://exact.test/", 200},
		{"strict.example.com", "http://other.test/", 403},
		{"black.example.com", "", 200},
		{"black.example.com", "http://a.evil.com/", 403},
		{"black.example.com", "http://evil.com/", 200},
		{"black.example.com", "http://spam.test:81/", 403},
		{"black.example.com", "http://good.test/", 200},
		{"none.example.com", "http://anything.test/", 200},
		{"none.example.com", "", 200},
	}
	for _, c := range cases {
		t.Run(c.host+"/"+c.referer, func(t *testing.T) {
			var hdr map[string]string
			if c.referer != "" {
				hdr = map[string]string{"Referer": c.referer}
			}
			if resp, body := e.Do(http.MethodGet, c.host, "/a.ts", hdr); resp.StatusCode != c.want {
				t.Errorf("Referer %q: status %d body %q, want %d", c.referer, resp.StatusCode, body, c.want)
			}
		})
	}
	// The referer check runs before OPTIONS (data plane spec 3).
	if resp, _ := e.Do(http.MethodOptions, "strict.example.com", "/a.ts", map[string]string{"Referer": "http://evil.com/"}); resp.StatusCode != 403 {
		t.Errorf("OPTIONS with a rejected referer: status %d, want 403", resp.StatusCode)
	}
}

// TestPlaybackScopeAndCacheHeadersOpenresty is auth_test.go
// TestPlaybackScopeAndCacheHeaders: a signed answer is
// Cache-Control: private, no-store, and the playlist scope never
// admits a non-HLS object or a source. upload (the pure withinScope
// checks of the legacy test, observed through the 403 they produce).
func TestPlaybackScopeAndCacheHeadersOpenresty(t *testing.T) {
	t.Parallel()
	d := t4AuthDomain("vod.example.com", "a", 60)
	ctl := edgetest.NewControl(t)
	ctl.SetDomains(edgetest.DomainsResponse{Version: 1, Domains: []edge.Domain{d}})
	e := edgetest.Start(t, edge.Config{}, ctl)
	e.Put("images/cover.jpg", "cover")
	e.Put("video/123/source.mp4", "video")
	target := "/images/cover.jpg"
	now := time.Now().Unix()

	resp, body := e.Do(http.MethodGet, d.DomainName, target+"?auth_key="+dtAuthKeyFor("a", target, now), nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d body %q, want 200", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("Cache-Control = %q, want private, no-store", got)
	}
	// withinScope("/images/other.jpg", target) == false: the auth_path
	// is not a playlist, so the scope is invalid and the signature of
	// the other path does not match.
	if resp, _ = e.Do(http.MethodGet, d.DomainName, "/images/other.jpg?auth_key="+dtAuthKeyFor("a", target, now)+"&auth_path=%2Fimages%2Fcover.jpg", nil); resp.StatusCode != 403 {
		t.Errorf("non-HLS auth_path: status %d, want 403", resp.StatusCode)
	}
	// withinScope("/video/123/source.mp4", "/video/123/hls.m3u8") ==
	// false: a source. base name is never in playlist scope.
	playlistKey := dtAuthKeyFor("a", "/video/123/hls.m3u8", now)
	if resp, _ = e.Do(http.MethodGet, d.DomainName, "/video/123/source.mp4?auth_key="+playlistKey+"&auth_path=%2Fvideo%2F123%2Fhls.m3u8", nil); resp.StatusCode != 403 {
		t.Errorf("source. upload in playlist scope: status %d, want 403", resp.StatusCode)
	}
}
