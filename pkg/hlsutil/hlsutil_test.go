package hlsutil

import (
	"strings"
	"testing"
)

const master = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-STREAM-INF:BANDWIDTH=1280000,RESOLUTION=1280x720,FRAME-RATE=25.000,CODECS="avc1.4d401f,mp4a.40.2"
720p/index.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=640000,RESOLUTION=640x360
360p/index.m3u8
`

const media = "#EXTM3U\r\n#EXT-X-VERSION:3\r\n#EXT-X-TARGETDURATION:6\r\n#EXT-X-MEDIA-SEQUENCE:0\r\n" +
	"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aac\",NAME=\"English\",URI=\"audio/en/index.m3u8\"\r\n" +
	"#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,URI=\"iframe/index.m3u8\"\r\n" +
	"#EXT-X-KEY:METHOD=AES-128,URI=\"enc.key\",IV=0x0123\r\n#EXTINF:6.000000,\r\n00000.ts\r\n" +
	"#EXT-X-MAP:URI=\"init.mp4\"\r\n#EXTINF:4.500000,\r\n00001.ts?x=1\r\n#EXT-X-ENDLIST\r\n"

func TestParseMaster(t *testing.T) {
	variants, err := ParseMaster([]byte(master))
	if err != nil {
		t.Fatal(err)
	}
	if len(variants) != 2 {
		t.Fatalf("got %d variants", len(variants))
	}
	v := variants[0]
	if v.URI != "720p/index.m3u8" || v.Bandwidth != 1280000 || v.Resolution != "1280x720" || v.FrameRate != 25 || v.Codecs != "avc1.4d401f,mp4a.40.2" {
		t.Errorf("first variant = %+v", v)
	}
	if variants[1].URI != "360p/index.m3u8" || variants[1].Bandwidth != 640000 {
		t.Errorf("second variant = %+v", variants[1])
	}
	if _, err := ParseMaster([]byte(media)); err == nil {
		t.Errorf("a media playlist is not a master playlist")
	}
}

func TestParseMedia(t *testing.T) {
	info := ParseMedia([]byte(media))
	if info.Segments != 2 || info.TargetDuration != 6 || !info.EndList || info.TotalDuration != 10.5 {
		t.Errorf("media info = %+v", info)
	}
}

func TestParseAttributes(t *testing.T) {
	attrs := ParseAttributes(`BANDWIDTH=100,NAME="a,b=c",URI="x\"y",FLAG`)
	if attrs["BANDWIDTH"] != "100" || attrs["NAME"] != "a,b=c" || attrs["URI"] != `x"y` || attrs["FLAG"] != "" {
		t.Errorf("attributes = %#v", attrs)
	}
}

func TestRewriteURIs(t *testing.T) {
	var seen []string
	out := RewriteURIs([]byte(media), func(uri string, isKey bool) string {
		seen = append(seen, uri)
		sep := "?"
		if strings.Contains(uri, "?") {
			sep = "&"
		}
		return uri + sep + "auth=1"
	})
	got := string(out)
	if !strings.Contains(got, "00000.ts?auth=1\r\n") || !strings.Contains(got, "00001.ts?x=1&auth=1") {
		t.Errorf("segments not rewritten:\n%s", got)
	}
	if !strings.Contains(got, `#EXT-X-KEY:METHOD=AES-128,URI="enc.key?auth=1"`) {
		t.Errorf("key URI not rewritten:\n%s", got)
	}
	if !strings.Contains(got, `#EXT-X-MAP:URI="init.mp4?auth=1"`) {
		t.Errorf("map URI not rewritten:\n%s", got)
	}
	if !strings.Contains(got, `#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",NAME="English",URI="audio/en/index.m3u8?auth=1"`) {
		t.Errorf("alternative rendition URI not rewritten:\n%s", got)
	}
	if !strings.Contains(got, `#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,URI="iframe/index.m3u8?auth=1"`) {
		t.Errorf("iframe playlist URI not rewritten:\n%s", got)
	}
	if strings.Count(got, "\r\n") != strings.Count(media, "\r\n") {
		t.Errorf("line structure changed:\n%s", got)
	}
	if len(seen) != 6 {
		t.Errorf("rewrite called %d times: %v", len(seen), seen)
	}
	// A rewrite function that replaces its own parameter is idempotent, so
	// callers may run a second pass over an already rewritten playlist.
	replace := func(uri string, _ bool) string {
		base, query, _ := strings.Cut(uri, "?")
		var kept []string
		for _, part := range strings.Split(query, "&") {
			if part != "" && !strings.HasPrefix(part, "auth=") {
				kept = append(kept, part)
			}
		}
		return base + "?" + strings.Join(append(kept, "auth=1"), "&")
	}
	twice := string(RewriteURIs(RewriteURIs([]byte(media), replace), replace))
	if strings.Contains(twice, "auth=1&auth=1") || strings.Count(twice, "auth=1") != 6 {
		t.Errorf("second pass is not idempotent:\n%s", twice)
	}

	// Absolute URIs inside tags are left alone.
	out = RewriteURIs([]byte(`#EXT-X-KEY:METHOD=AES-128,URI="https://k.example/enc.key"`+"\n"), func(uri string, _ bool) string {
		t.Fatalf("absolute URI must not be rewritten: %s", uri)
		return uri
	})
	if !strings.Contains(string(out), "https://k.example/enc.key") {
		t.Errorf("absolute URI changed: %s", out)
	}
}

func TestBuildMasterRoundTrip(t *testing.T) {
	in := []Variant{
		{URI: "a/index.m3u8", Bandwidth: 2000000, Resolution: "1920x1080", FrameRate: 29.97, Codecs: "avc1.640028"},
		{URI: "b/index.m3u8", Bandwidth: 800000},
	}
	out, err := ParseMaster(BuildMaster(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0] != in[0] || out[1].URI != "b/index.m3u8" || out[1].Bandwidth != 800000 {
		t.Errorf("round trip = %+v", out)
	}
}
