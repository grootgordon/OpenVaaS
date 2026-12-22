package vod

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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
	"sync"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/hlsutil"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
	"github.com/grootgordon/OpenVaaS/pkg/webhook"
)

const (
	demoAK = "openvaas-demo"
	demoSK = "openvaas-demo-secret"
	rootAK = "openvaas-root"
	rootSK = "openvaas-root-secret"
)

// testStoreConfig returns the object store used by the integration tests:
// a real S3 endpoint (OPENVAAS_TEST_S3_ENDPOINT), the in-process S3 protocol
// fake (OPENVAAS_TEST_S3=1) or the local filesystem.
func testStoreConfig(t *testing.T, dir string) storage.StoreConfig {
	t.Helper()
	return testenv.StoreConfig(t, filepath.Join(dir, "objects"))
}

func testLogger() *slog.Logger {
	level := slog.LevelError
	if os.Getenv("OPENVAAS_TEST_VERBOSE") != "" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

type vodEnv struct {
	srv       *Server
	baseURL   string
	client    *openapi.Client
	root      *openapi.Client
	mpsClient *openapi.Client
	store     storage.Store
	dir       string
	cancel    context.CancelFunc
}

func newTestVOD(t *testing.T) *vodEnv {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())

	// MPS with a shared object store root and a shared identity database
	// (the production wiring of DESIGN-PLATFORM.md 4.2).
	mcfg := mps.DefaultConfig(filepath.Join(dir, "mps"))
	mcfg.Server.Listen = "127.0.0.1:0"
	mcfg.Worker.Concurrency = 2
	mcfg.Worker.PollInterval = 100 * time.Millisecond
	mcfg.Callback.Interval = 100 * time.Millisecond
	mcfg.Storage.Stores["local"] = testStoreConfig(t, dir)
	mcfg.Database = testenv.Database(t, filepath.Join(dir, "mps", "mps.db"))
	identDB := testenv.Database(t, filepath.Join(dir, "identity.db"))
	mcfg.Identity.Database = identDB
	mpsSrv, err := mps.New(mcfg, testLogger())
	if err != nil {
		t.Fatalf("start mps: %v", err)
	}
	mpsSrv.StartBackground(ctx)
	mpsHTTP := httptest.NewServer(mpsSrv.Handler())

	// VOD on a fixed port so that the MPS callback URL is known up front.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	vcfg := DefaultConfig(filepath.Join(dir, "vod"))
	vcfg.Server.Listen = ln.Addr().String()
	vcfg.Server.PublicEndpoint = "http://" + ln.Addr().String()
	vcfg.MPS.Endpoint = mpsHTTP.URL
	vcfg.Storage.Stores["local"] = mcfg.Storage.Stores["local"]
	vcfg.Database = testenv.Database(t, filepath.Join(dir, "vod", "vod.db"))
	vcfg.Identity.Database = identDB
	vcfg.Worker.CallbackInterval = 100 * time.Millisecond
	vcfg.Worker.ReconcileInterval = time.Second
	vcfg.Worker.URLUploadConcurrency = 1
	srv, err := New(vcfg, testLogger())
	if err != nil {
		t.Fatalf("start vod: %v", err)
	}
	httpSrv := &http.Server{Handler: srv.Handler()}
	go func() { _ = httpSrv.Serve(ln) }()
	srv.StartBackground(ctx)

	t.Cleanup(func() {
		cancel()
		shutCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = httpSrv.Shutdown(shutCtx)
		srv.Close()
		mpsHTTP.Close()
		mpsSrv.Close()
	})
	return &vodEnv{
		srv:       srv,
		baseURL:   "http://" + ln.Addr().String(),
		client:    openapi.NewClient("http://"+ln.Addr().String(), demoAK, demoSK, APIVersion),
		root:      openapi.NewClient("http://"+ln.Addr().String(), rootAK, rootSK, APIVersion),
		mpsClient: openapi.NewClient(mpsHTTP.URL, demoAK, demoSK, mps.APIVersion),
		store:     srv.stores.Default(),
		dir:       dir,
		cancel:    cancel,
	}
}

func (e *vodEnv) do(t *testing.T, c *openapi.Client, action string, params map[string]any) map[string]any {
	t.Helper()
	out, err := c.Do(context.Background(), action, params)
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return out
}

func (e *vodEnv) doErr(t *testing.T, c *openapi.Client, action string, params map[string]any) error {
	t.Helper()
	_, err := c.Do(context.Background(), action, params)
	if err == nil {
		t.Fatalf("%s: expected an error", action)
	}
	return err
}

func TestVODDelegatedUserScope(t *testing.T) {
	e := newTestVOD(t)
	service := e.do(t, e.root, "CreateUser", map[string]any{"UserName": "delegate-service", "Role": "service"})
	if service["ProvisioningWarning"] != nil {
		t.Fatalf("service account provisioning warning: %v", service["ProvisioningWarning"])
	}
	serviceID := int64(obj(service["User"])["UserId"].(float64))
	if _, err := e.srv.store.GetSettings(context.Background(), serviceID); !openapi.IsCode(err, "EntityNotExists.User") {
		t.Fatalf("VOD initialized settings for a service account: %v", err)
	}
	key := obj(service["AccessKey"])
	delegate := openapi.NewClient(e.baseURL, str(key["AccessKeyId"]), str(key["AccessKeySecret"]), APIVersion)
	vod := openapi.NewClient(e.baseURL, e.srv.cfg.MPS.AccessKeyID, e.srv.cfg.MPS.AccessKeySecret, APIVersion)

	e.do(t, delegate, "ListVideos", map[string]any{"TenantId": 1001})
	e.do(t, e.root, "ListVideos", map[string]any{"UserId": 1001})
	e.do(t, e.root, "ListVideos", map[string]any{"TenantId": 1001})
	if err := e.doErr(t, vod, "ListVideos", map[string]any{"TenantId": 1001}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("VOD's MPS key can delegate against VOD: %v", err)
	}
	if err := e.doErr(t, delegate, "ListAccessKeys", map[string]any{"TenantId": 1001}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("service account can list a user's keys: %v", err)
	}
	for _, tc := range []struct {
		client *openapi.Client
		params map[string]any
		code   string
	}{
		{delegate, nil, "MissingParameter"},
		{delegate, map[string]any{"TenantId": ""}, "InvalidParameter"},
		{delegate, map[string]any{"TenantId": 999999999}, "EntityNotExists.User"},
		{e.root, map[string]any{"UserId": 1001, "TenantId": 999999999}, "InvalidParameter"},
	} {
		if err := e.doErr(t, tc.client, "ListVideos", tc.params); !openapi.IsCode(err, tc.code) {
			t.Errorf("ListVideos with %v = %v, want %s", tc.params, err, tc.code)
		}
	}

	vodServiceID, err := e.srv.ident.AccessKeyOwner(context.Background(), e.srv.cfg.MPS.AccessKeyID)
	if err != nil {
		t.Fatal(err)
	}
	rotated := obj(e.do(t, e.root, "CreateAccessKey", map[string]any{"UserId": vodServiceID})["AccessKey"])
	rotatedClient := openapi.NewClient(e.baseURL, str(rotated["AccessKeyId"]), str(rotated["AccessKeySecret"]), APIVersion)
	if err := e.doErr(t, rotatedClient, "ListVideos", map[string]any{"TenantId": 1001}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("VOD service account with a new key can call VOD: %v", err)
	}

	e.do(t, e.root, "UpdateUser", map[string]any{"UserId": 1001, "Status": "Disabled"})
	if err := e.doErr(t, delegate, "ListVideos", map[string]any{"TenantId": 1001}); !openapi.IsCode(err, "Forbidden.UserAccountDisabled") {
		t.Errorf("delegate can list videos for a disabled user: %v", err)
	}
	e.do(t, e.root, "UpdateUser", map[string]any{"UserId": 1001, "Status": "Active"})
	e.do(t, e.root, "DeleteAccessKey", map[string]any{"UserId": vodServiceID, "TargetAccessKeyId": e.srv.cfg.MPS.AccessKeyID})
	if err := e.doErr(t, rotatedClient, "ListVideos", map[string]any{"TenantId": 1001}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("removing the configured key let the VOD service account bypass the policy: %v", err)
	}
	e.do(t, e.client, "ListVideos", nil)
}

func (e *vodEnv) wait(t *testing.T, what string, timeout time.Duration, fn func() bool) {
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

func (e *vodEnv) sample(t *testing.T) string {
	t.Helper()
	sample := filepath.Join(e.dir, "sample.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=15:duration=4",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", sample)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate sample: %v: %s", err, out)
	}
	return sample
}

func obj(v any) map[string]any { return v.(map[string]any) }
func arr(v any) []any          { return v.([]any) }
func str(v any) string         { return v.(string) }

func decodeB64JSON(t *testing.T, s string) map[string]any {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	return m
}

// uploadFile PUTs a local file to the upload gateway using a ticket.
func (e *vodEnv) uploadFile(t *testing.T, kind string, ticket map[string]any, path string) map[string]any {
	t.Helper()
	addr := decodeB64JSON(t, str(ticket["UploadAddress"]))
	auth := decodeB64JSON(t, str(ticket["UploadAuth"]))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	idKey := map[string]string{"video": "VideoId", "image": "ImageId", "attached": "FileId"}[kind]
	u := str(addr["Endpoint"]) + "/" + kind + "/" + str(ticket[idKey]) + "?token=" + url.QueryEscape(str(auth["UploadToken"]))
	req, err := http.NewRequest(http.MethodPut, u, f)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = st.Size()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(body, &out)
	if resp.StatusCode != 200 {
		t.Fatalf("upload failed: %d %s", resp.StatusCode, body)
	}
	return out
}

func fastGroupTemplates() []map[string]any {
	hls := func(def string, w, h int, bitrate string) map[string]any {
		return map[string]any{
			"Definition": def, "Container": "hls",
			"Video":     map[string]any{"Codec": "H.264", "Width": w, "Height": h, "Bitrate": bitrate, "Fps": "15", "Gop": "15", "Preset": "ultrafast"},
			"Audio":     map[string]any{"Codec": "AAC", "Bitrate": "64"},
			"MuxConfig": map[string]any{"Segment": map[string]any{"Duration": "2"}},
		}
	}
	return []map[string]any{
		hls("SD", 640, 360, "400"),
		hls("LD", 320, 240, "200"),
		{
			"Definition": "MP4", "Container": "mp4",
			"Video": map[string]any{"Codec": "H.264", "Width": 320, "Height": 240, "Bitrate": "250", "Fps": "15", "Preset": "ultrafast"},
			"Audio": map[string]any{"Codec": "AAC", "Bitrate": "64"},
		},
	}
}

func TestVODEndToEnd(t *testing.T) {
	e := newTestVOD(t)
	sample := e.sample(t)
	sampleSize, _ := os.Stat(sample)
	ctx := context.Background()

	var videoID, groupID, domainName string

	t.Run("ProvisionedDefaults", func(t *testing.T) {
		domains := arr(e.do(t, e.client, "ListVodDomain", nil)["DomainList"])
		if len(domains) != 1 {
			t.Fatalf("expected 1 provisioned domain, got %d", len(domains))
		}
		d := obj(domains[0])
		domainName = str(d["DomainName"])
		if domainName != "play-1001.openvod.local" || d["DomainStatus"] != "enabled" {
			t.Fatalf("unexpected default domain: %v", d)
		}
		if d["Cname"] != domainName+".openvod.local" {
			t.Errorf("unexpected cname %v", d["Cname"])
		}
		groups := arr(e.do(t, e.client, "ListTranscodeTemplateGroups", nil)["TranscodeTemplateGroupList"])
		if len(groups) != 1 {
			t.Fatalf("expected the default template group, got %d", len(groups))
		}
		g := obj(groups[0])
		if g["Name"] != "standard" || g["IsDefault"] != true {
			t.Errorf("unexpected default group: %v", g)
		}
		templates := arr(g["TranscodeTemplateList"])
		if len(templates) != 3 {
			t.Fatalf("expected 3 renditions, got %d", len(templates))
		}
		for _, raw := range templates {
			if obj(raw)["MpsTemplateId"].(float64) == 0 {
				t.Errorf("template was not mirrored to MPS: %v", raw)
			}
		}
		// The mirrored templates exist in MPS for this tenant.
		mpsTpls := arr(e.do(t, e.mpsClient, "ListTranscodeTemplate", nil)["TranscodeTemplateList"])
		if len(mpsTpls) != 3 {
			t.Errorf("expected 3 mirrored MPS templates, got %d", len(mpsTpls))
		}
	})

	t.Run("Upload", func(t *testing.T) {
		ticket := e.do(t, e.client, "CreateUploadVideo", map[string]any{
			"Title": "测试视频", "FileName": "sample.mp4", "FileSize": sampleSize.Size(), "Tags": "demo,test",
		})
		videoID = str(ticket["VideoId"])
		if len(videoID) != 32 {
			t.Fatalf("unexpected video id %q", videoID)
		}
		auth := decodeB64JSON(t, str(ticket["UploadAuth"]))
		token := str(auth["UploadToken"])

		// A wrong token is rejected.
		addr := decodeB64JSON(t, str(ticket["UploadAddress"]))
		bad, _ := http.Post(str(addr["Endpoint"])+"/video/"+videoID+"?token=wrong", "application/octet-stream", strings.NewReader("x"))
		bad.Body.Close()
		if bad.StatusCode != http.StatusForbidden {
			t.Errorf("wrong token: status %d, want 403", bad.StatusCode)
		}

		out := e.uploadFile(t, "video", ticket, sample)
		if out["Status"] != "Completed" || out["Size"].(float64) != float64(sampleSize.Size()) {
			t.Fatalf("unexpected upload result: %v", out)
		}
		v := obj(e.do(t, e.client, "GetVideoInfo", map[string]any{"VideoId": videoID})["Video"])
		if v["Status"] != "Normal" || v["Title"] != "测试视频" || v["Tags"] != "demo,test" {
			t.Fatalf("unexpected video: %v", v)
		}
		si := obj(v["SourceInfo"])
		if si["SourceSize"].(float64) != float64(sampleSize.Size()) || si["SourceFormat"] != "mp4" {
			t.Errorf("unexpected source info: %v", si)
		}
		// The upload token cannot be reused.
		replay, _ := http.Post(str(addr["Endpoint"])+"/video/"+videoID+"?token="+url.QueryEscape(token), "application/octet-stream", strings.NewReader("x"))
		replay.Body.Close()
		if replay.StatusCode != http.StatusConflict {
			t.Errorf("token replay: status %d, want 409", replay.StatusCode)
		}

		// Chunked upload of a second video.
		ticket2 := e.do(t, e.client, "CreateUploadVideo", map[string]any{"Title": "分片上传", "FileName": "chunked.mp4"})
		id2 := str(ticket2["VideoId"])
		auth2 := decodeB64JSON(t, str(ticket2["UploadAuth"]))
		addr2 := decodeB64JSON(t, str(ticket2["UploadAddress"]))
		data, _ := os.ReadFile(sample)
		half := len(data) / 2
		put := func(u string, body []byte) {
			req, _ := http.NewRequest(http.MethodPut, u, bytes.NewReader(body))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("chunk upload status %d", resp.StatusCode)
			}
		}
		base := str(addr2["Endpoint"]) + "/video/" + id2 + "?token=" + url.QueryEscape(str(auth2["UploadToken"]))
		put(base+"&part=1&parts=2", data[:half])
		put(base+"&part=2&parts=2", data[half:])
		completeURL := str(addr2["Endpoint"]) + "/video/" + id2 + "/complete?token=" + url.QueryEscape(str(auth2["UploadToken"])) + "&parts=2"
		resp, err := http.Post(completeURL, "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("complete status %d", resp.StatusCode)
		}
		// The chunks are removed once the object has been assembled.
		if objs, err := e.store.List(ctx, "ovod-1001", "video/"+id2+"/source.mp4.part", 0); err == nil && len(objs) > 0 {
			t.Errorf("chunk objects were not cleaned up: %v", objs)
		}
		v2 := obj(e.do(t, e.client, "GetVideoInfo", map[string]any{"VideoId": id2})["Video"])
		if obj(v2["SourceInfo"])["SourceSize"].(float64) != float64(len(data)) {
			t.Errorf("chunked upload size = %v, want %d", obj(v2["SourceInfo"])["SourceSize"], len(data))
		}
		e.do(t, e.client, "DeleteVideo", map[string]any{"VideoId": id2})

		// Unsupported extension.
		if err := e.doErr(t, e.client, "CreateUploadVideo", map[string]any{"FileName": "notes.txt"}); !openapi.IsCode(err, "InvalidParameter") {
			t.Errorf("expected InvalidParameter, got %v", err)
		}
	})

	t.Run("MediaInfo", func(t *testing.T) {
		e.wait(t, "media info", 30*time.Second, func() bool {
			v := obj(e.do(t, e.client, "GetVideoInfo", map[string]any{"VideoId": videoID})["Video"])
			si := obj(v["SourceInfo"])
			d, _ := si["SourceDuration"].(string)
			return d != "" && d != "0"
		})
		si := obj(obj(e.do(t, e.client, "GetVideoInfo", map[string]any{"VideoId": videoID})["Video"])["SourceInfo"])
		if si["SourceWidth"] != "320" || si["SourceHeight"] != "240" {
			t.Errorf("unexpected source dimensions: %v", si)
		}
		if len(arr(si["SourceStreamInfo"])) != 2 {
			t.Errorf("expected video and audio stream info, got %v", si["SourceStreamInfo"])
		}
	})

	t.Run("Transcode", func(t *testing.T) {
		g := e.do(t, e.client, "CreateTranscodeTemplateGroup", map[string]any{
			"Name": "fast", "TranscodeTemplateList": fastGroupTemplates(),
		})
		groupID = str(g["TranscodeTemplateGroupId"])
		sub := e.do(t, e.client, "SubmitTranscodeJobs", map[string]any{"VideoId": videoID, "TemplateGroupId": groupID})
		taskID := str(obj(arr(sub["TranscodeTaskList"])[0])["TaskId"])
		e.wait(t, "transcode task", 2*time.Minute, func() bool {
			task := obj(e.do(t, e.client, "GetTranscodeTask", map[string]any{"TaskId": taskID})["TranscodeTask"])
			return task["Status"] == "success" || task["Status"] == "fail"
		})
		task := obj(e.do(t, e.client, "GetTranscodeTask", map[string]any{"TaskId": taskID})["TranscodeTask"])
		if task["Status"] != "success" {
			t.Fatalf("transcode failed: %v", task)
		}
		v := obj(e.do(t, e.client, "GetVideoInfo", map[string]any{"VideoId": videoID})["Video"])
		if v["Status"] != "Normal" {
			t.Errorf("video status after transcode = %v", v["Status"])
		}
		mi := obj(e.do(t, e.client, "GetMediaInfo", map[string]any{"MediaId": videoID})["MediaInfo"])
		streams := arr(obj(mi["TranscodeInfo"])["TranscodeStreamInfos"])
		if len(streams) != 3 {
			t.Fatalf("expected 3 streams, got %d: %v", len(streams), streams)
		}
		for _, raw := range streams {
			st := obj(raw)
			dur, _ := strconv.ParseFloat(str(st["Duration"]), 64)
			if st["Bitrate"].(float64) <= 0 || dur <= 0 {
				t.Errorf("stream %v has no bitrate/duration: %v", st["Definition"], st)
			}
		}
		// Objects: master playlist, two variant playlists with segments, one mp4.
		bucket := "ovod-1001"
		master, _, err := e.store.Get(ctx, bucket, "video/"+videoID+"/hls.m3u8", storage.GetOptions{})
		if err != nil {
			t.Fatalf("master playlist: %v", err)
		}
		raw, _ := io.ReadAll(master)
		master.Close()
		variants, err := hlsutil.ParseMaster(raw)
		if err != nil || len(variants) != 2 {
			t.Fatalf("master playlist: %v (%d variants)\n%s", err, len(variants), raw)
		}
		for _, vr := range variants {
			if vr.Bandwidth < 100000 {
				t.Errorf("variant %s has an implausible bandwidth %d", vr.URI, vr.Bandwidth)
			}
			rc, _, err := e.store.Get(ctx, bucket, "video/"+videoID+"/"+vr.URI, storage.GetOptions{})
			if err != nil {
				t.Fatalf("variant %s: %v", vr.URI, err)
			}
			pl, _ := io.ReadAll(rc)
			rc.Close()
			if info := hlsutil.ParseMedia(pl); info.Segments < 1 || !info.EndList {
				t.Errorf("variant %s has no complete segments:\n%s", vr.URI, pl)
			}
		}
		if _, err := e.store.Head(ctx, bucket, "video/"+videoID+"/MP4.mp4"); err != nil {
			t.Errorf("mp4 rendition: %v", err)
		}
		// Usage metering recorded the transcode seconds.
		usage := arr(e.do(t, e.client, "DescribeVodUsageData", nil)["UsageDataList"])
		if len(usage) == 0 || obj(usage[0])["TranscodeSeconds"].(float64) <= 0 {
			t.Errorf("transcode usage not recorded: %v", usage)
		}
	})

	t.Run("Play", func(t *testing.T) {
		res := e.do(t, e.client, "GetPlayInfo", map[string]any{"VideoId": videoID})
		list := arr(res["PlayInfoList"])
		if len(list) != 3 {
			t.Fatalf("expected 3 play infos, got %d", len(list))
		}
		playKey := str(e.do(t, e.client, "DescribeVodPlayerAccessKey", nil)["AccessKey"])
		var master string
		for _, raw := range list {
			pi := obj(raw)
			u, err := url.Parse(str(pi["PlayURL"]))
			if err != nil {
				t.Fatalf("bad play url %q: %v", pi["PlayURL"], err)
			}
			if u.Host != domainName {
				t.Errorf("play url host = %s, want %s", u.Host, domainName)
			}
			parts := strings.Split(u.Query().Get("auth_key"), "-")
			if len(parts) != 4 {
				t.Fatalf("play url has no auth_key: %s", u)
			}
			var ts int64
			fmt.Sscan(parts[0], &ts)
			if got := AuthKey("a", u.Path, playKey, ts, parts[1], parts[2]); got != u.Query().Get("auth_key") {
				t.Errorf("auth_key signature mismatch for %s", u.Path)
			}
			if pi["Format"] == "hls" {
				mu, err := url.Parse(str(pi["MasterPlayURL"]))
				if err != nil || mu.Path != "/video/"+videoID+"/hls.m3u8" {
					t.Errorf("HLS rendition %v has no master play url: %v", pi["Definition"], pi["MasterPlayURL"])
				}
				master = str(pi["MasterPlayURL"])
			}
		}
		if master == "" {
			t.Errorf("no master play url for the HLS group")
		}
		filtered := arr(e.do(t, e.client, "GetPlayInfo", map[string]any{"VideoId": videoID, "Definition": "SD"})["PlayInfoList"])
		if len(filtered) != 1 || obj(filtered[0])["Definition"] != "SD" {
			t.Errorf("definition filter failed: %v", filtered)
		}
		byFormat := arr(e.do(t, e.client, "GetPlayInfo", map[string]any{"VideoId": videoID, "Formats": []string{"mp4"}})["PlayInfoList"])
		if len(byFormat) != 1 || obj(byFormat[0])["Format"] != "mp4" {
			t.Errorf("format filter failed: %v", byFormat)
		}

		// PlayAuth flow.
		auth := str(e.do(t, e.client, "GetVideoPlayAuth", map[string]any{"VideoId": videoID})["PlayAuth"])
		resp, err := http.Get(e.baseURL + "/api/playinfo?playauth=" + url.QueryEscape(auth))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("playinfo status %d: %s", resp.StatusCode, body)
		}
		var pub map[string]any
		_ = json.Unmarshal(body, &pub)
		if len(arr(pub["PlayInfoList"])) != 3 {
			t.Errorf("playinfo via auth returned %d streams", len(arr(pub["PlayInfoList"])))
		}
		// A tampered token is rejected.
		raw, _ := base64.StdEncoding.DecodeString(auth)
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		payload["VideoId"] = strings.Repeat("0", 32)
		tampered, _ := json.Marshal(payload)
		resp, _ = http.Get(e.baseURL + "/api/playinfo?playauth=" + url.QueryEscape(base64.StdEncoding.EncodeToString(tampered)))
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("tampered playauth: status %d, want 403", resp.StatusCode)
		}
	})

	t.Run("Snapshot", func(t *testing.T) {
		sub := e.do(t, e.client, "SubmitSnapshotJob", map[string]any{
			"VideoId": videoID, "Count": 2, "CoverSnapshot": true,
			"NormalSnapshotConfig": map[string]any{"Width": 160, "Height": 120},
		})
		jobID := str(sub["JobId"])
		e.wait(t, "snapshot job", time.Minute, func() bool {
			jobs := arr(e.do(t, e.client, "ListSnapshotJob", map[string]any{"VideoId": videoID})["SnapshotJobList"])
			for _, raw := range jobs {
				j := obj(raw)
				if j["JobId"] == jobID {
					return j["Status"] == "success" || j["Status"] == "fail"
				}
			}
			return false
		})
		jobs := arr(e.do(t, e.client, "ListSnapshotJob", map[string]any{"VideoId": videoID})["SnapshotJobList"])
		var job map[string]any
		for _, raw := range jobs {
			if obj(raw)["JobId"] == jobID {
				job = obj(raw)
			}
		}
		if job["Status"] != "success" {
			t.Fatalf("snapshot job failed: %v", job)
		}
		snaps := arr(obj(job["Result"])["Snapshots"])
		if len(snaps) != 2 {
			t.Fatalf("expected 2 snapshots, got %d", len(snaps))
		}
		for _, raw := range snaps {
			s := obj(raw)
			if s["Width"].(float64) != 160 || s["Height"].(float64) != 120 || !strings.HasPrefix(str(s["URL"]), "http") {
				t.Errorf("unexpected snapshot: %v", s)
			}
			if _, err := e.store.Head(ctx, "ovod-1001", str(s["Object"])); err != nil {
				t.Errorf("snapshot object %s: %v", s["Object"], err)
			}
		}
		v := obj(e.do(t, e.client, "GetVideoInfo", map[string]any{"VideoId": videoID})["Video"])
		if v["CoverURL"] == "" {
			t.Errorf("cover was not set from the snapshot")
		}

		// Sprite.
		sub = e.do(t, e.client, "SubmitSnapshotJob", map[string]any{
			"VideoId": videoID, "SnapshotType": "Sprite",
			"SpriteSnapshotConfig": map[string]any{"Rows": 2, "Columns": 2, "CellWidth": 80, "CellHeight": 60},
		})
		spriteJobID := str(sub["JobId"])
		e.wait(t, "sprite job", time.Minute, func() bool {
			jobs := arr(e.do(t, e.client, "ListSnapshotJob", map[string]any{"VideoId": videoID})["SnapshotJobList"])
			for _, raw := range jobs {
				j := obj(raw)
				if j["JobId"] == spriteJobID {
					return j["Status"] == "success" || j["Status"] == "fail"
				}
			}
			return false
		})
		for _, raw := range arr(e.do(t, e.client, "ListSnapshotJob", map[string]any{"VideoId": videoID})["SnapshotJobList"]) {
			j := obj(raw)
			if j["JobId"] != spriteJobID {
				continue
			}
			if j["Status"] != "success" {
				t.Fatalf("sprite job failed: %v", j)
			}
			sprite := obj(obj(j["Result"])["Sprite"])
			if sprite["Rows"].(float64) != 2 || sprite["Cols"].(float64) != 2 || len(arr(sprite["Frames"])) != 4 {
				t.Errorf("unexpected sprite: %v", sprite)
			}
		}
	})

	t.Run("Categories", func(t *testing.T) {
		root := obj(e.do(t, e.client, "AddCategory", map[string]any{"CategoryName": "电影", "SortValue": 1})["Category"])
		child := obj(e.do(t, e.client, "AddCategory", map[string]any{"ParentId": root["CategoryId"], "CategoryName": "动作"})["Category"])
		if child["Level"].(float64) != 2 {
			t.Errorf("child level = %v", child["Level"])
		}
		grand := obj(e.do(t, e.client, "AddCategory", map[string]any{"ParentId": child["CategoryId"], "CategoryName": "经典"})["Category"])
		if err := e.doErr(t, e.client, "AddCategory", map[string]any{"ParentId": grand["CategoryId"], "CategoryName": "太深了"}); !openapi.IsCode(err, "InvalidParameter") {
			t.Errorf("expected a depth error, got %v", err)
		}
		tree := arr(e.do(t, e.client, "GetCategories", nil)["CategoryList"])
		if len(tree) != 1 || len(arr(obj(tree[0])["SubCategories"])) != 1 {
			t.Fatalf("unexpected category tree: %v", tree)
		}
		if err := e.doErr(t, e.client, "DeleteCategory", map[string]any{"CategoryId": root["CategoryId"]}); !openapi.IsCode(err, "InvalidCategory.NotEmpty") {
			t.Errorf("expected InvalidCategory.NotEmpty, got %v", err)
		}
		e.do(t, e.client, "UpdateCategory", map[string]any{"CategoryId": grand["CategoryId"], "CategoryName": "修复版"})
		e.do(t, e.client, "DeleteCategory", map[string]any{"CategoryId": grand["CategoryId"]})
		v := e.do(t, e.client, "UpdateVideoInfo", map[string]any{"VideoId": videoID, "CategoryId": child["CategoryId"], "Description": "描述"})
		if obj(v["Video"])["CategoryName"] != "动作" {
			t.Errorf("category name not resolved: %v", v["Video"])
		}
		search := arr(e.do(t, e.client, "SearchMedia", map[string]any{"Title": "测试"})["MediaList"])
		if len(search) != 1 || obj(search[0])["MediaId"] != videoID {
			t.Errorf("search failed: %v", search)
		}
	})

	t.Run("CDN", func(t *testing.T) {
		d := obj(e.do(t, e.client, "AddVodDomain", map[string]any{"DomainName": "vod.test.local", "Description": "test"})["Domain"])
		if d["Cname"] != "vod.test.local.openvod.local" || d["DomainStatus"] != "enabled" {
			t.Fatalf("unexpected domain: %v", d)
		}
		if err := e.doErr(t, e.client, "AddVodDomain", map[string]any{"DomainName": "vod.test.local"}); !openapi.IsCode(err, "EntityAlreadyExists.Domain") {
			t.Errorf("expected EntityAlreadyExists.Domain, got %v", err)
		}
		e.do(t, e.client, "BatchSetVodDomainConfigs", map[string]any{
			"DomainNames": []string{"vod.test.local"},
			"Functions": []map[string]any{
				{"functionArgs": []map[string]any{{"argName": "url_auth", "argValue": `{"type":"b","ttl":600}`}}},
				{"functionArgs": []map[string]any{{"argName": "referer_white_list", "argValue": `{"allow_empty":"true","refer_list":["*.example.com"]}`}}},
			},
		})
		if err := e.doErr(t, e.client, "BatchSetVodDomainConfigs", map[string]any{
			"DomainNames": []string{"vod.test.local"},
			"Functions":   []map[string]any{{"functionArgs": []map[string]any{{"argName": "url_auth", "argValue": `{"type":"x"}`}}}},
		}); !openapi.IsCode(err, "InvalidParameter") {
			t.Errorf("expected InvalidParameter for a bad url_auth type, got %v", err)
		}
		configs := arr(e.do(t, e.client, "DescribeVodDomainConfigs", map[string]any{"DomainName": "vod.test.local"})["DomainConfigList"])
		found := map[string]bool{}
		for _, raw := range configs {
			found[str(obj(raw)["FunctionName"])] = true
		}
		for _, fn := range []string{"url_auth", "referer_white_list", "cache_expired", "cors"} {
			if !found[fn] {
				t.Errorf("config %s is missing: %v", fn, configs)
			}
		}
		// Play URLs on the new domain use type b authentication.
		res := e.do(t, e.client, "GetPlayInfo", map[string]any{"VideoId": videoID, "PlayDomain": "vod.test.local", "Formats": []string{"mp4"}})
		u, _ := url.Parse(str(obj(arr(res["PlayInfoList"])[0])["PlayURL"]))
		if u.Host != "vod.test.local" {
			t.Errorf("play domain = %s", u.Host)
		}
		playKey := str(e.do(t, e.client, "DescribeVodPlayerAccessKey", nil)["AccessKey"])
		parts := strings.Split(u.Query().Get("auth_key"), "-")
		var ts int64
		fmt.Sscan(parts[0], &ts)
		if got := AuthKey("b", u.Path, playKey, ts, parts[1], parts[2]); got != u.Query().Get("auth_key") {
			t.Errorf("type b auth_key mismatch")
		}

		// Refresh / preload and the edge sync API.
		refresh := e.do(t, e.client, "RefreshVodObjectCaches", map[string]any{
			"ObjectPath": "https://vod.test.local/video/x/a.ts", "ObjectType": "File",
		})
		e.do(t, e.client, "PreloadVodObjectCaches", map[string]any{"ObjectPath": "/video/x/b.ts"})
		tasks := arr(e.do(t, e.client, "DescribeVodRefreshTasks", nil)["RefreshTaskList"])
		if len(tasks) != 1 || obj(tasks[0])["TaskId"] != refresh["RefreshTaskId"] || obj(tasks[0])["ObjectPath"] != "/video/x/a.ts" {
			t.Fatalf("unexpected refresh tasks: %v", tasks)
		}
		preload := arr(e.do(t, e.client, "DescribeVodPreloadTasks", nil)["PreloadTaskList"])
		if len(preload) != 1 || obj(preload[0])["ObjectPath"] != "/video/x/b.ts" {
			t.Errorf("unexpected preload tasks: %v", preload)
		}

		internal := func(method, path string, body any, token string) (int, map[string]any) {
			var r io.Reader
			if body != nil {
				raw, _ := json.Marshal(body)
				r = bytes.NewReader(raw)
			}
			req, _ := http.NewRequest(method, e.baseURL+path, r)
			if token != "" {
				req.Header.Set("X-Internal-Token", token)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			return resp.StatusCode, out
		}
		const token = "openvaas-internal-token"
		if status, _ := internal("GET", "/internal/edge/domains", nil, ""); status != http.StatusForbidden {
			t.Errorf("edge domains without token: status %d, want 403", status)
		}
		status, domains := internal("GET", "/internal/edge/domains", nil, token)
		if status != 200 || len(arr(domains["Domains"])) != 2 {
			t.Fatalf("edge domains: status %d body %v", status, domains)
		}
		var custom map[string]any
		for _, raw := range arr(domains["Domains"]) {
			d := obj(raw)
			if d["DomainName"] == "vod.test.local" {
				custom = d
			}
		}
		if custom == nil || custom["Bucket"] != "ovod-1001" || custom["Store"] != "local" {
			t.Fatalf("edge domain mapping is wrong: %v", custom)
		}
		ua := obj(custom["UrlAuth"])
		if ua["Enabled"] != true || ua["Type"] != "b" || ua["Timeout"].(float64) != 600 || ua["Key"] != playKey {
			t.Errorf("edge url auth = %v", ua)
		}
		if obj(custom["Referer"])["AllowEmpty"] != true || len(arr(obj(custom["Referer"])["WhiteList"])) != 1 {
			t.Errorf("edge referer = %v", custom["Referer"])
		}
		if len(arr(custom["CacheExpired"])) == 0 || custom["Cors"] != true {
			t.Errorf("edge cache/cors config = %v", custom)
		}

		status, taskResp := internal("GET", "/internal/edge/tasks?since=0&limit=10", nil, token)
		edgeTasks := arr(taskResp["Tasks"])
		if status != 200 || len(edgeTasks) != 2 {
			t.Fatalf("edge tasks: status %d body %v", status, taskResp)
		}
		first := obj(edgeTasks[0])
		if first["Type"] != "Refresh" || first["DomainName"] != "vod.test.local" || first["ObjectPath"] != "/video/x/a.ts" {
			t.Errorf("unexpected edge task: %v", first)
		}
		internal("POST", "/internal/edge/tasks/ack", map[string]any{"Ids": []int64{int64(first["Id"].(float64))}}, token)
		_, taskResp = internal("GET", "/internal/edge/tasks?since=0&limit=10", nil, token)
		if len(arr(taskResp["Tasks"])) != 1 {
			t.Errorf("task was not acked: %v", taskResp)
		}
		tasks = arr(e.do(t, e.client, "DescribeVodRefreshTasks", nil)["RefreshTaskList"])
		if obj(tasks[0])["Status"] != "success" {
			t.Errorf("refresh task status after ack = %v", obj(tasks[0])["Status"])
		}

		hour := time.Now().UTC().Truncate(time.Hour)
		internal("POST", "/internal/edge/usage", map[string]any{"Usage": []map[string]any{
			{"DomainName": "vod.test.local", "HourTs": hour.Unix(), "TrafficBytes": 1000, "HitBytes": 800, "Requests": 5},
		}}, token)
		usage := arr(e.do(t, e.client, "DescribeVodDomainUsageData", map[string]any{
			"DomainName": "vod.test.local", "StartTime": hour.Add(-time.Hour), "EndTime": hour.Add(time.Hour),
		})["DomainUsageDataList"])
		if len(usage) != 1 || obj(usage[0])["Flow"].(float64) != 1000 || obj(usage[0])["HitRate"].(float64) != 0.8 {
			t.Errorf("unexpected domain usage: %v", usage)
		}
	})

	t.Run("Callbacks", func(t *testing.T) {
		var mu sync.Mutex
		var events []map[string]any
		var sigOK, vodSigOK bool
		hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			ok := webhook.Verify("cb-secret", r.Header.Get(webhook.HeaderTimestamp), body, r.Header.Get(webhook.HeaderSignature), time.Now(), 5*time.Minute)
			var payload map[string]any
			_ = json.Unmarshal(body, &payload)
			mu.Lock()
			events = append(events, payload)
			sigOK = ok
			vodSigOK = r.Header.Get("X-VOD-Signature") != ""
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		}))
		defer hook.Close()
		e.do(t, e.client, "SetMessageCallback", map[string]any{
			"CallbackURL": hook.URL, "AuthKey": "cb-secret", "EventTypes": []string{"TranscodeComplete"},
		})
		cb := obj(e.do(t, e.client, "GetMessageCallback", nil)["MessageCallback"])
		if cb["AuthKey"] != "******" || len(arr(cb["EventTypes"])) != 1 {
			t.Errorf("unexpected callback config: %v", cb)
		}
		e.do(t, e.client, "SubmitTranscodeJobs", map[string]any{"VideoId": videoID, "TemplateGroupId": groupID})
		e.wait(t, "transcode callback", 2*time.Minute, func() bool {
			mu.Lock()
			defer mu.Unlock()
			for _, ev := range events {
				if ev["EventType"] == "TranscodeComplete" && ev["Status"] == "success" {
					return true
				}
			}
			return false
		})
		mu.Lock()
		defer mu.Unlock()
		if !sigOK || !vodSigOK {
			t.Errorf("callback signatures: openvaas=%v vod=%v", sigOK, vodSigOK)
		}
		for _, ev := range events {
			if ev["EventType"] == "UploadComplete" {
				t.Errorf("UploadComplete must not be delivered when not subscribed: %v", ev)
			}
		}
		for _, ev := range events {
			if ev["EventType"] == "TranscodeComplete" {
				if ev["VideoId"] != videoID || len(arr(ev["StreamInfos"])) != 3 {
					t.Errorf("unexpected transcode event: %v", ev)
				}
			}
		}

		// The MPS callback endpoint rejects unsigned requests.
		resp, _ := http.Post(e.baseURL+"/internal/mps/callback", "application/json", strings.NewReader(`{"Events":[]}`))
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("unsigned mps callback: status %d, want 403", resp.StatusCode)
		}
	})

	t.Run("URLUpload", func(t *testing.T) {
		files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, sample)
		}))
		defer files.Close()
		sub := e.do(t, e.client, "UploadMediaByURL", map[string]any{
			"UploadURLs": []map[string]any{{"SourceURL": files.URL + "/pulled.mp4", "Title": "拉取视频", "FileName": "pulled.mp4"}},
		})
		jobID := str(arr(sub["UploadJobIds"])[0])
		var info map[string]any
		e.wait(t, "url upload", time.Minute, func() bool {
			info = obj(arr(e.do(t, e.client, "GetURLUploadInfo", map[string]any{"UploadJobIds": []string{jobID}})["URLUploadInfoList"])[0])
			return info["Status"] == "success" || info["Status"] == "fail"
		})
		if info["Status"] != "success" || info["VideoId"] == "" {
			t.Fatalf("url upload failed: %v", info)
		}
		v := obj(e.do(t, e.client, "GetVideoInfo", map[string]any{"VideoId": info["VideoId"]})["Video"])
		if v["Title"] != "拉取视频" || obj(v["SourceInfo"])["SourceSize"].(float64) != float64(sampleSize.Size()) {
			t.Errorf("unexpected pulled video: %v", v)
		}
		if err := e.doErr(t, e.client, "UploadMediaByURL", map[string]any{
			"UploadURLs": []map[string]any{{"SourceURL": "file:///etc/passwd"}},
		}); !openapi.IsCode(err, "InvalidParameter") {
			t.Errorf("expected InvalidParameter for a file URL, got %v", err)
		}
	})

	t.Run("Image", func(t *testing.T) {
		ticket := e.do(t, e.client, "CreateUploadImage", map[string]any{"Title": "封面", "ImageExt": "png"})
		png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")
		addr := decodeB64JSON(t, str(ticket["UploadAddress"]))
		auth := decodeB64JSON(t, str(ticket["UploadAuth"]))
		u := str(addr["Endpoint"]) + "/image/" + str(ticket["ImageId"]) + "?token=" + url.QueryEscape(str(auth["UploadToken"]))
		req, _ := http.NewRequest(http.MethodPut, u, bytes.NewReader(png))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("image upload status %d", resp.StatusCode)
		}
		im := obj(e.do(t, e.client, "GetImageInfo", map[string]any{"ImageId": ticket["ImageId"]})["ImageInfo"])
		if im["Width"].(float64) != 1 || im["Height"].(float64) != 1 || im["Format"] != "png" || !strings.HasPrefix(str(im["URL"]), "http") {
			t.Errorf("unexpected image info: %v", im)
		}
		images := arr(e.do(t, e.client, "ListImages", nil)["ImageList"])
		if len(images) != 1 {
			t.Errorf("expected 1 image, got %d", len(images))
		}
	})

	t.Run("TenantIsolation", func(t *testing.T) {
		created := e.do(t, e.root, "CreateUser", map[string]any{"UserName": "tenant2"})
		if created["ProvisioningWarning"] != nil {
			t.Fatalf("tenant provisioning failed: %v", created["ProvisioningWarning"])
		}
		key := obj(created["AccessKey"])
		other := openapi.NewClient(e.baseURL, str(key["AccessKeyId"]), str(key["AccessKeySecret"]), APIVersion)

		if err := e.doErr(t, other, "GetVideoInfo", map[string]any{"VideoId": videoID}); !openapi.IsCode(err, "InvalidVideo.NotFound") {
			t.Errorf("expected InvalidVideo.NotFound, got %v", err)
		}
		if total := e.do(t, other, "ListVideos", nil)["Total"].(float64); total != 0 {
			t.Errorf("tenant 2 sees %v videos", total)
		}
		if err := e.doErr(t, other, "GetPlayInfo", map[string]any{"VideoId": videoID}); !openapi.IsCode(err, "InvalidVideo.NotFound") {
			t.Errorf("expected InvalidVideo.NotFound, got %v", err)
		}
		if err := e.doErr(t, other, "GetPlayInfo", map[string]any{"VideoId": videoID, "PlayDomain": "vod.test.local"}); !openapi.IsCode(err, "InvalidVideo.NotFound") {
			t.Errorf("expected InvalidVideo.NotFound, got %v", err)
		}
		if err := e.doErr(t, other, "SubmitTranscodeJobs", map[string]any{"VideoId": videoID, "TemplateGroupId": groupID}); !openapi.IsCode(err, "InvalidVideo.NotFound") {
			t.Errorf("expected InvalidVideo.NotFound, got %v", err)
		}
		if err := e.doErr(t, other, "DeleteVodDomain", map[string]any{"DomainName": "vod.test.local"}); !openapi.IsCode(err, "InvalidDomainName.NotFound") {
			t.Errorf("expected InvalidDomainName.NotFound, got %v", err)
		}
		// TenantId is ignored for regular users.
		if err := e.doErr(t, other, "GetVideoInfo", map[string]any{"VideoId": videoID, "TenantId": 1001}); !openapi.IsCode(err, "InvalidVideo.NotFound") {
			t.Errorf("TenantId must be ignored for regular users, got %v", err)
		}
		// Tenant 2 got its own domain, bucket and template group.
		domains := arr(e.do(t, other, "ListVodDomain", nil)["DomainList"])
		if len(domains) != 1 || str(obj(domains[0])["DomainName"]) == domainName {
			t.Errorf("tenant 2 domains: %v", domains)
		}
		if _, err := e.store.Head(ctx, "ovod-1001", "video/"+videoID+"/hls.m3u8"); err != nil {
			t.Errorf("tenant 1 object was disturbed: %v", err)
		}
		// Non-root users cannot create users.
		if err := e.doErr(t, other, "CreateUser", map[string]any{"UserName": "x"}); !openapi.IsCode(err, "Forbidden") {
			t.Errorf("expected Forbidden, got %v", err)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		e.do(t, e.client, "DeleteVideo", map[string]any{"VideoId": videoID})
		if err := e.doErr(t, e.client, "GetVideoInfo", map[string]any{"VideoId": videoID}); !openapi.IsCode(err, "InvalidVideo.NotFound") {
			t.Errorf("expected InvalidVideo.NotFound, got %v", err)
		}
		objs, err := e.store.List(ctx, "ovod-1001", "video/"+videoID+"/", 0)
		if err == nil && len(objs) > 0 {
			t.Errorf("objects were not deleted: %v", objs)
		}
		for _, raw := range arr(e.do(t, e.client, "ListVideos", nil)["VideoList"]) {
			if obj(raw)["VideoId"] == videoID {
				t.Errorf("video still listed after delete")
			}
		}
	})
}

func TestAuthKeyVectors(t *testing.T) {
	// The three schemes must produce stable, distinct signatures.
	a := AuthKey("a", "/video/1/a.m3u8", "secret", 1700000000, "rnd", "1001")
	b := AuthKey("b", "/video/1/a.m3u8", "secret", 1700000000, "rnd", "1001")
	c := AuthKey("c", "/video/1/a.m3u8", "secret", 1700000000, "rnd", "1001")
	if !strings.HasPrefix(a, "1700000000-rnd-1001-") || !strings.HasPrefix(b, "1700000000-rnd-1001-") {
		t.Errorf("unexpected a/b auth keys: %s %s", a, b)
	}
	if !strings.HasPrefix(c, "6553f100-rnd-1001-") {
		t.Errorf("type c must use a hexadecimal timestamp: %s", c)
	}
	if a == b || a == c || b == c {
		t.Errorf("schemes must differ")
	}
	if strings.Split(a, "-")[3] == strings.Split(b, "-")[3] {
		t.Errorf("digest must differ between a and b")
	}
}

func TestIsPrivateIP(t *testing.T) {
	s := &Service{}
	isPrivateIP := func(ip net.IP) bool {
		_, err := s.checkURL(context.Background(), "SourceURL", "http://"+net.JoinHostPort(ip.String(), "80"))
		return openapi.IsCode(err, "Forbidden")
	}
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "172.16.0.1", "169.254.1.1", "::1", "fc00::1", "0.0.0.0"} {
		if !isPrivateIP(net.ParseIP(s)) {
			t.Errorf("%s must be treated as private", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "2606:4700::1111"} {
		if isPrivateIP(net.ParseIP(s)) {
			t.Errorf("%s must be treated as public", s)
		}
	}
}
