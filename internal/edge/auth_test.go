package edge

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const playKey = "play-key"

func authDomain(name, typ string, timeout int64) Domain {
	d := ossDomain(name)
	d.UrlAuth = URLAuth{Enabled: true, Type: typ, Key: playKey, Timeout: timeout}
	return d
}

// authKeyFor builds an auth_key the way the VOD control plane does:
// independently of the implementation under test.
func authKeyFor(typ, signedPath string, ts int64) string {
	tsStr := strconv.FormatInt(ts, 10)
	if strings.EqualFold(typ, "c") {
		tsStr = strconv.FormatInt(ts, 16)
	}
	h := md5.New()
	_, _ = io.WriteString(h, signedPath)
	switch strings.ToLower(typ) {
	case "b":
		_, _ = io.WriteString(h, tsStr+"rand123"+"1001"+playKey)
	default:
		_, _ = io.WriteString(h, "-"+tsStr+"-rand123-1001-"+playKey)
	}
	return tsStr + "-rand123-1001-" + hex.EncodeToString(h.Sum(nil))
}

func TestURLAuthTypes(t *testing.T) {
	for _, typ := range []string{"a", "b", "c", "A", "C"} {
		t.Run(typ, func(t *testing.T) {
			e := newTestEdge(t, &testOptions{domains: []Domain{authDomain("vod.example.com", typ, 3600)}})
			e.put("video/1/a.ts", "hello")
			const p = "/video/1/a.ts"
			now := e.now.Unix()
			ak := authKeyFor(typ, p, now)

			status(t, e.get("vod.example.com", p+"?auth_key="+ak), 200)
			// The query string is not part of the signature.
			status(t, e.get("vod.example.com", p+"?x=1&auth_key="+ak), 200)
			// The MD5 hex is compared case-insensitively.
			parts := strings.Split(ak, "-")
			upper := strings.Join([]string{parts[0], parts[1], parts[2], strings.ToUpper(parts[3])}, "-")
			status(t, e.get("vod.example.com", p+"?auth_key="+upper), 200)

			// Tampered path, key, timestamp or signature.
			status(t, e.get("vod.example.com", "/video/1/b.ts?auth_key="+ak), 403)
			status(t, e.get("vod.example.com", "/video/1/a.ts/../b.ts?auth_key="+ak), 403)
			status(t, e.get("vod.example.com", "/video/10/a.ts?auth_key="+ak), 403)
			other := strings.Join([]string{parts[0], parts[1], parts[2], strings.Repeat("0", 32)}, "-")
			status(t, e.get("vod.example.com", p+"?auth_key="+other), 403)
			other = strings.Join([]string{strconv.FormatInt(now+1, 10), parts[1], parts[2], parts[3]}, "-")
			if strings.EqualFold(typ, "c") {
				other = strings.Join([]string{strconv.FormatInt(now+1, 16), parts[1], parts[2], parts[3]}, "-")
			}
			status(t, e.get("vod.example.com", p+"?auth_key="+other), 403)

			// The other type's formula does not validate. (Types a and c
			// share one formula and only differ in the timestamp radix,
			// so there is nothing to distinguish for c.)
			if strings.EqualFold(typ, "a") {
				status(t, e.get("vod.example.com", p+"?auth_key="+authKeyFor("b", p, now)), 403)
			} else if strings.EqualFold(typ, "b") {
				status(t, e.get("vod.example.com", p+"?auth_key="+authKeyFor("a", p, now)), 403)
			}

			// Missing or malformed.
			status(t, e.get("vod.example.com", p), 403)
			status(t, e.get("vod.example.com", p+"?auth_key="), 403)
			status(t, e.get("vod.example.com", p+"?auth_key=garbage"), 403)
			status(t, e.get("vod.example.com", p+"?auth_key=1-2-3"), 403)
			status(t, e.get("vod.example.com", p+"?auth_key=1-2-3-4-5"), 403)
			status(t, e.get("vod.example.com", p+"?auth_key=x-rand123-1001-"+parts[3]), 403)

			// Expiry: now > ts + timeout is rejected.
			status(t, e.get("vod.example.com", p+"?auth_key="+authKeyFor(typ, p, now-3601)), 403)
			status(t, e.get("vod.example.com", p+"?auth_key="+authKeyFor(typ, p, now-3600)), 200)
			status(t, e.get("vod.example.com", p+"?auth_key="+authKeyFor(typ, p, now-3599)), 200)

		})
	}
}

func TestURLAuthEdgeCases(t *testing.T) {
	t.Run("no timeout", func(t *testing.T) {
		e := newTestEdge(t, &testOptions{domains: []Domain{authDomain("vod.example.com", "a", 0)}})
		e.put("a.ts", "hello")
		old := e.now.AddDate(-20, 0, 0).Unix()
		status(t, e.get("vod.example.com", "/a.ts?auth_key="+authKeyFor("a", "/a.ts", old)), 200)
	})
	t.Run("disabled", func(t *testing.T) {
		d := authDomain("vod.example.com", "a", 3600)
		d.UrlAuth.Enabled = false
		e := newTestEdge(t, &testOptions{domains: []Domain{d}})
		e.put("a.ts", "hello")
		status(t, e.get("vod.example.com", "/a.ts"), 200)
	})
	t.Run("unknown type fails closed", func(t *testing.T) {
		e := newTestEdge(t, &testOptions{domains: []Domain{authDomain("vod.example.com", "d", 3600)}})
		e.put("a.ts", "hello")
		status(t, e.get("vod.example.com", "/a.ts?auth_key="+authKeyFor("a", "/a.ts", e.now.Unix())), 403)
	})
	t.Run("empty key fails closed", func(t *testing.T) {
		d := authDomain("vod.example.com", "a", 3600)
		d.UrlAuth.Key = ""
		e := newTestEdge(t, &testOptions{domains: []Domain{d}})
		e.put("a.ts", "hello")
		status(t, e.get("vod.example.com", "/a.ts?auth_key="+authKeyFor("a", "/a.ts", e.now.Unix())), 403)
	})
}

func TestAuthPathScope(t *testing.T) {
	e := newTestEdge(t, &testOptions{domains: []Domain{authDomain("vod.example.com", "a", 3600)}})
	for _, k := range []string{
		"video/1/index.m3u8", "video/1/seg/0001.ts", "video/1/v/720p.m3u8",
		"video/2/seg/0001.ts", "video/10/seg.ts", "video/1x/a.ts",
		"index.m3u8", "a/b.ts",
	} {
		e.put(k, "hello")
	}
	const scope = "/video/1/index.m3u8"
	ak := authKeyFor("a", scope, e.now.Unix())
	q := "?auth_key=" + ak + "&auth_path=" + "%2Fvideo%2F1%2Findex.m3u8"

	for _, p := range []string{
		scope,                  // the playlist itself
		"/video/1/seg/0001.ts", // a segment under its directory
		"/video/1/v/720p.m3u8", // a variant playlist
	} {
		status(t, e.get("vod.example.com", p+q), 200)
	}
	// The directory itself is neither the playlist nor a file below it.
	status(t, e.get("vod.example.com", "/video/1"+q), 403)
	for _, p := range []string{
		"/video/2/seg/0001.ts",
		"/video/10/seg.ts",
		"/video/1x/a.ts",
		"/video/1/../2/seg/0001.ts",
		"/video/11/index.m3u8",
	} {
		status(t, e.get("vod.example.com", p+q), 403)
	}
	// The scope is checked on the cleaned path: a traversal that stays
	// inside the directory is authorized (the object is simply missing),
	// one that leaves it is not.
	status(t, e.get("vod.example.com", "/video/1/a/../b.ts"+q), 404)
	status(t, e.get("vod.example.com", "/video/1x/../1/seg/0001.ts"+q), 200)

	// Without auth_path the same signature only covers the playlist.
	status(t, e.get("vod.example.com", scope+"?auth_key="+ak), 200)
	status(t, e.get("vod.example.com", "/video/1/seg/0001.ts?auth_key="+ak), 403)

	// auth_path must be the path that was signed.
	status(t, e.get("vod.example.com", "/video/2/seg/0001.ts?auth_key="+ak+"&auth_path=%2Fvideo%2F2%2Findex.m3u8"), 403)
	// A relative or traversing auth_path is rejected.
	status(t, e.get("vod.example.com", "/video/1/seg/0001.ts?auth_key="+ak+"&auth_path=video%2F1%2Findex.m3u8"), 403)
	status(t, e.get("vod.example.com", "/video/1/seg/0001.ts?auth_key="+ak+"&auth_path=%2Fvideo%2F1%2F..%2F1%2Findex.m3u8"), 403)

	// A playlist at the root covers the whole site.
	rootKey := authKeyFor("a", "/index.m3u8", e.now.Unix())
	status(t, e.get("vod.example.com", "/index.m3u8?auth_key="+rootKey+"&auth_path=%2Findex.m3u8"), 200)
	status(t, e.get("vod.example.com", "/a/b.ts?auth_key="+rootKey+"&auth_path=%2Findex.m3u8"), 200)
	status(t, e.get("vod.example.com", "/video/1/index.m3u8?auth_key="+rootKey+"&auth_path=%2Findex.m3u8"), 200)
}

const masterPlaylist = `#EXTM3U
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

const mediaPlaylist = `#EXTM3U
#EXT-X-TARGETDURATION:6
#EXTINF:6.0,
seg/0001.ts
#EXTINF:6.0,
seg/0002.ts?token=abc
#EXT-X-ENDLIST
`

func TestPlaylistRewrite(t *testing.T) {
	e := newTestEdge(t, &testOptions{domains: []Domain{authDomain("vod.example.com", "a", 3600), ossDomain("plain.example.com")}})
	e.put("video/1/index.m3u8", masterPlaylist)
	e.put("video/1/v/720p.m3u8", mediaPlaylist)
	for _, k := range []string{"video/1/v/360p.m3u8", "video/1/init.mp4", "video/1/key.bin", "video/1/audio/index.m3u8", "video/1/seg/0001.ts", "video/1/seg/0002.ts", "video/1/iframe.m3u8"} {
		e.put(k, "hello")
	}
	const scope = "/video/1/index.m3u8"
	ak := authKeyFor("a", scope, e.now.Unix())
	suffix := "?auth_key=" + ak + "&auth_path=%2Fvideo%2F1%2Findex.m3u8"

	r := e.get("vod.example.com", scope+suffix)
	status(t, r, 200)
	xcache(t, r, cacheMiss)
	eq(t, r.Header().Get("Content-Type"), "application/vnd.apple.mpegurl")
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
	eq(t, r.Body.String(), want)
	eq(t, r.Header().Get("Content-Length"), strconv.Itoa(len(want)))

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
		status(t, e.get("vod.example.com", target), 200)
	}

	// The cache holds the origin bytes; the second response is rewritten
	// again from the cached copy.
	raw, err := os.ReadFile(filepath.Join(e.s.cfg.Cache.Dir, e.s.lookupDomain("vod.example.com").cacheKey(scope).key()+cacheDataSuffix))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, string(raw), masterPlaylist)
	r = e.get("vod.example.com", scope+suffix)
	xcache(t, r, cacheHit)
	eq(t, r.Body.String(), want)

	// Media playlist requested with the master scope: segments carry the
	// path that was actually verified.
	r = e.get("vod.example.com", "/video/1/v/720p.m3u8"+suffix)
	status(t, r, 200)
	eq(t, r.Body.String(), strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-TARGETDURATION:6",
		"#EXTINF:6.0,",
		"seg/0001.ts" + suffix,
		"#EXTINF:6.0,",
		"seg/0002.ts?token=abc&auth_key=" + ak + "&auth_path=%2Fvideo%2F1%2Findex.m3u8",
		"#EXT-X-ENDLIST",
		"",
	}, "\n"))

	// Without auth_path the request path is verified and propagated.
	self := authKeyFor("a", "/video/1/v/360p.m3u8", e.now.Unix())
	r = e.get("vod.example.com", "/video/1/v/360p.m3u8?auth_key="+self)
	status(t, r, 200)
	if !strings.Contains(r.Body.String(), "auth_path=%2Fvideo%2F1%2Fv%2F360p.m3u8") {
		t.Errorf("playlist was not rewritten with the request path: %q", r.Body.String())
	}
	status(t, e.get("vod.example.com", "/video/1/v/720p.m3u8?auth_key="+self+"&auth_path=%2Fvideo%2F1%2Fv%2F360p.m3u8"), 200)

	// No URL auth on the domain: playlists are served untouched.
	r = e.get("plain.example.com", scope)
	status(t, r, 200)
	eq(t, r.Body.String(), masterPlaylist)

	// A playlist fetched without caching is rewritten as well.
	e.put("video/1/live.m3u8", mediaPlaylist)
	live := authDomain("vod.example.com", "a", 3600)
	live.CacheExpired = []CacheRule{{Type: "suffix", Content: "m3u8", TTL: 0}}
	e.s.domains.Store(compileTable(domainsResponse{Domains: []Domain{live}}))
	liveKey := authKeyFor("a", "/video/1/live.m3u8", e.now.Unix())
	r = e.get("vod.example.com", "/video/1/live.m3u8?auth_key="+liveKey)
	status(t, r, 200)
	xcache(t, r, cacheBypass)
	if !strings.Contains(r.Body.String(), "seg/0001.ts?auth_key="+liveKey+"&auth_path=%2Fvideo%2F1%2Flive.m3u8\n") {
		t.Errorf("bypassed playlist was not rewritten: %q", r.Body.String())
	}
}

func TestRefererRules(t *testing.T) {
	white := ossDomain("white.example.com")
	white.Referer = RefererRule{WhiteList: []string{"*.example.com"}, BlackList: []string{"bad.example.com"}, AllowEmpty: true}
	strict := ossDomain("strict.example.com")
	strict.Referer = RefererRule{WhiteList: []string{"*.example.com", "exact.test"}, AllowEmpty: false}
	black := ossDomain("black.example.com")
	black.Referer = RefererRule{BlackList: []string{"*.evil.com", "spam.test"}}
	none := ossDomain("none.example.com")
	e := newTestEdge(t, &testOptions{domains: []Domain{white, strict, black, none}})
	e.put("a.ts", "hello")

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
		t.Run(fmt.Sprintf("%s/%s", c.host, c.referer), func(t *testing.T) {
			var hdr []string
			if c.referer != "" {
				hdr = []string{"Referer", c.referer}
			}
			status(t, e.get(c.host, "/a.ts", hdr...), c.want)
		})
	}
	status(t, e.do(http.MethodOptions, "strict.example.com", "/a.ts", "Referer", "http://evil.com/"), 403)
}

func TestURLHelpers(t *testing.T) {
	eq(t, hostOnly("VOD.Example.com:8080"), "vod.example.com")
	eq(t, hostOnly("[::1]:8080"), "::1")
	eq(t, hostOnly("vod.example.com"), "vod.example.com")
	eq(t, objectKey("/video/1/a.ts"), "video/1/a.ts")
	eq(t, objectKey("/video//1/./a.ts"), "video/1/a.ts")
	eq(t, objectKey("/video/1/../../a.ts"), "a.ts")
	eq(t, canonicalQuery("b=2&a=1&auth_key=x&auth_path=%2Fy"), "a=1&b=2")
	eq(t, canonicalQuery(""), "")
	eq(t, canonicalQuery("a=1;b=2&auth_key=x"), "a=1;b=2") // unparsable pairs are kept verbatim, auth dropped

	eq(t, refererHost("http://WWW.Example.com:8080/p"), "www.example.com")
	eq(t, refererHost(""), "")
	eq(t, refererHost("garbage"), "")

	for _, c := range []struct {
		header string
		size   int64
		ok     bool
		start  int64
		end    int64
	}{
		{"bytes=0-99", 1000, true, 0, 99},
		{"bytes=-50", 1000, true, 950, 999},
		{"bytes=-5000", 1000, true, 0, 999},
		{"bytes=900-", 1000, true, 900, 999},
		{"bytes=500-2000", 1000, true, 500, 999},
		{"bytes=1000-", 1000, false, 0, 0},
		{"bytes=-0", 1000, false, 0, 0},
		{"bytes=0-0", 0, false, 0, 0},
	} {
		spec, present := parseRangeHeader(c.header)
		start, end, ok := spec.resolve(c.size)
		if !present || ok != c.ok || (ok && (start != c.start || end != c.end)) {
			t.Errorf("%q: got present=%v ok=%v %d-%d", c.header, present, ok, start, end)
		}
	}
	for _, h := range []string{"", "bytes=", "bytes=-", "bytes=abc", "bytes=5-1", "bytes=0-1,2-3", "items=0-1", "bytes=99999999999999999999-", "bytes=0-99999999999999999999"} {
		if _, present := parseRangeHeader(h); present {
			t.Errorf("%q should be ignored", h)
		}
	}

	eq(t, hasScheme("https://a/b.ts"), true)
	eq(t, hasScheme("//a/b.ts"), true)
	eq(t, hasScheme("data:text/plain,x"), true)
	eq(t, hasScheme("seg/0001.ts"), false)
	eq(t, hasScheme("0001.ts"), false)
	eq(t, hasScheme("/abs/0001.ts"), false)
	eq(t, hasScheme("./a:b.ts"), false)

	// A type-c timestamp is hexadecimal in both the parameter and the
	// signature input.
	ts := int64(1734912000)
	ak := authKeyFor("c", "/a.ts", ts)
	eq(t, strings.HasPrefix(ak, strconv.FormatInt(ts, 16)+"-"), true)
	auth := URLAuth{Enabled: true, Type: "c", Key: playKey, Timeout: 60}
	if !auth.verify("/a.ts", ak, "", time.Unix(ts+60, 0)) {
		t.Error("type c signature should be valid at ts+timeout")
	}
	if auth.verify("/a.ts", ak, "", time.Unix(ts+61, 0)) {
		t.Error("type c signature should be expired at ts+timeout+1")
	}
}

func TestPlaybackScopeAndCacheHeaders(t *testing.T) {
	d := authDomain("vod.example.com", "a", 60)
	e := newTestEdge(t, &testOptions{domains: []Domain{d}})
	e.put("images/cover.jpg", "cover")
	target := "/images/cover.jpg"
	r := e.get(d.DomainName, target+"?auth_key="+authKeyFor("a", target, e.now.Unix()))
	status(t, r, 200)
	eq(t, r.Header().Get("Cache-Control"), "private, no-store")
	if withinScope("/images/other.jpg", target) || withinScope("/video/123/source.mp4", "/video/123/hls.m3u8") {
		t.Fatal("non-HLS object admitted to playlist scope")
	}
}
