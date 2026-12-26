package vod

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

func TestUploadLifecycle(t *testing.T) {
	e := newTestVOD(t)
	ctx := context.Background()
	ticket := e.do(t, e.client, "CreateUploadVideo", map[string]any{"FileName": "movie.mp4", "FileSize": 5})
	id := str(ticket["VideoId"])
	old := str(decodeB64JSON(t, str(ticket["UploadAuth"]))["UploadToken"])
	fresh := e.do(t, e.client, "RefreshUploadVideo", map[string]any{"VideoId": id})
	token := str(decodeB64JSON(t, str(fresh["UploadAuth"]))["UploadToken"])
	upload := func(method, path, token, ct string, data io.Reader) int {
		r := httptest.NewRequest(method, "/upload/video/"+id+path, data)
		r.Header.Set("X-Upload-Token", token)
		r.Header.Set("Content-Type", ct)
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		return w.Code
	}
	check := func(got, want int) {
		t.Helper()
		if got != want {
			t.Fatalf("upload returned HTTP %d, want %d", got, want)
		}
	}
	check(upload("PUT", "", old, "", strings.NewReader("video")), 403)
	check(upload("PUT", "", token, "", strings.NewReader("no")), 400)
	check(upload("PUT", "?part=1&parts=2", token, "", strings.NewReader("abc")), 200)
	check(upload("POST", "/complete?parts=2", token, "", nil), 404)
	check(upload("PUT", "?part=2&parts=2", token, "", strings.NewReader("def")), 200)
	e.srv.cfg.Upload.MaxSize = 5
	check(upload("POST", "/complete?parts=2", token, "", nil), 413)
	check(upload("PUT", "?part=2&parts=2", token, "", strings.NewReader("de")), 200)
	check(upload("POST", "/complete?parts=2", token, "", nil), 200)
	check(upload("PUT", "", token, "", strings.NewReader("again")), 409)
	if err := e.doErr(t, e.client, "RefreshUploadVideo", map[string]any{"VideoId": id}); !openapi.IsCode(err, "InvalidUpload.Status") {
		t.Fatal(err)
	}
	v, err := e.srv.store.GetVideo(ctx, 1001, id)
	if err != nil || v.SourceSize != 5 {
		t.Fatalf("video size: %#v %v", v, err)
	}
	r, _, err := e.store.Get(ctx, v.Bucket, v.SourceKey, storage.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(b) != "abcde" {
		t.Fatalf("unexpected assembled data %q %v", b, err)
	}

	// Without an expected size the final quota check still applies.
	if _, err := e.srv.db.ExecContext(ctx, "UPDATE vod_tenant_settings SET quota_storage_bytes=9 WHERE tenant_id=1001"); err != nil {
		t.Fatal(err)
	}
	next := e.do(t, e.client, "CreateUploadVideo", map[string]any{"FileName": "second.mp4"})
	id = str(next["VideoId"])
	token = str(decodeB64JSON(t, str(next["UploadAuth"]))["UploadToken"])
	check(upload("PUT", "", token, "", strings.NewReader("abcde")), 403)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "second.mp4")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(file, "abcd")
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	check(upload("POST", "", token, form.FormDataContentType(), &body), 200)
}

func TestVODReadOnlyAuditAndRevocation(t *testing.T) {
	e := newTestVOD(t)
	key := obj(e.do(t, e.client, "CreateAccessKey", map[string]any{"Name": "analytics", "Scope": "readonly"})["AccessKey"])
	reader := openapi.NewClient(e.baseURL, str(key["AccessKeyId"]), str(key["AccessKeySecret"]), APIVersion)
	e.do(t, reader, "ListVideos", nil)
	for _, action := range []string{"CreateAccessKey", "RefreshUploadVideo", "DeleteVideo", "SetMessageCallback", "SubmitTranscodeJobs", "DescribeVodPlayerAccessKey"} {
		if err := e.doErr(t, reader, action, nil); !openapi.IsCode(err, "Forbidden") {
			t.Errorf("readonly %s: %v", action, err)
		}
	}
	const sensitive = "do-not-expose-this-value"
	e.do(t, e.client, "SetVodPlayerAccessKey", map[string]any{"AccessKey": sensitive})
	e.do(t, e.client, "BatchSetVodDomainConfigs", map[string]any{"DomainNames": []string{"play-1001.openvod.local"}, "Functions": []FunctionSpec{{FunctionArgs: []FunctionArg{{ArgName: FnURLAuth, ArgValue: `{"type":"a","ttl":60,"key":"` + sensitive + `"}`}}}}})
	cfg := e.do(t, reader, "DescribeVodDomainConfigs", map[string]any{"DomainName": "play-1001.openvod.local"})
	if strings.Contains(jsonString(cfg), sensitive) {
		t.Fatal("read-only response included the domain signing key")
	}
	e.wait(t, "operation logs", 5*time.Second, func() bool {
		out := e.do(t, reader, "DescribeOperationLogs", map[string]any{"PageSize": 100})
		if strings.Contains(jsonString(out), sensitive) {
			t.Fatal("audit included a signing key")
		}
		found := false
		for _, item := range arr(out["OperationLogs"]) {
			log := obj(item)
			if log["UserId"] != float64(1001) {
				t.Fatal("another user's log was visible")
			}
			if log["Action"] == "BatchSetVodDomainConfigs" {
				found = true
			}
		}
		return found
	})
	e.do(t, e.client, "UpdateAccessKey", map[string]any{"TargetAccessKeyId": key["AccessKeyId"], "Status": "Disabled"})
	if err := e.doErr(t, reader, "ListVideos", nil); !openapi.IsCode(err, "InvalidAccessKeyId.Disabled") {
		t.Fatal(err)
	}
}

func TestConcurrentMPSResults(t *testing.T) {
	e := newTestVOD(t)
	ctx := context.Background()
	stop := make(chan struct{})
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-stop }))
	defer receiver.Close()
	defer close(stop)
	e.do(t, e.client, "SetMessageCallback", map[string]any{"CallbackURL": receiver.URL, "AuthKey": "test"})
	video := &Video{TenantID: 1001, VideoID: "video1", Status: StatusTranscoding, Bucket: "ovod-1001", SourceKey: "video/video1/source.mp4"}
	if err := e.srv.store.CreateVideo(ctx, video); err != nil {
		t.Fatal(err)
	}
	task := &TranscodeTask{TenantID: 1001, TaskID: "task1", VideoID: "video1", MPSJobID: "job1", Status: TaskSubmitted, Streams: []ExpectedStream{{Definition: "SD", Format: "mp4", ObjectKey: "video/video1/SD.mp4"}}}
	if err := e.srv.store.CreateTranscodeTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	job := mpsJob{JobID: "job1", UserID: 1001, State: "Success", UserData: `{"vod":{"kind":"transcode","taskId":"task1","videoId":"video1"}}`, Outputs: []mpsOutput{{Format: "mp4", Duration: 12.5, OutputObject: "video/video1/SD.mp4", State: "Success"}}}
	other := job
	other.UserID = 2002
	if err := e.srv.svc.ApplyMPSJob(ctx, other); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.srv.store.GetTranscodeTask(ctx, 1001, "task1"); got.Status != TaskSubmitted {
		t.Fatal("wrong tenant finished task")
	}
	processing := job
	processing.State = "Processing"
	if err := e.srv.svc.ApplyMPSJob(ctx, processing); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.srv.svc.ApplyMPSJob(ctx, job); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := e.srv.svc.ApplyMPSJob(ctx, processing); err != nil {
		t.Fatal(err)
	}
	if n, err := e.srv.store.MonthTranscodeSeconds(ctx, 1001); err != nil || n != 12.5 {
		t.Fatalf("usage %v %v", n, err)
	}
	var count int
	if err := e.srv.db.QueryRowContext(ctx, "SELECT count(*) FROM vod_callbacks WHERE event_type=?", EventTranscodeComplete).Scan(&count); err != nil || count != 1 {
		t.Fatalf("got %d notifications: %v", count, err)
	}
	tasks := arr(e.do(t, e.client, "ListTranscodeTask", nil)["TranscodeTaskList"])
	if len(tasks) != 1 || obj(tasks[0])["Status"] != "success" {
		t.Fatal("terminal status was overwritten")
	}
	if v, err := e.srv.store.GetVideo(ctx, 1001, "video1"); err != nil || v.Status != StatusNormal {
		t.Fatal("video was not settled")
	}
}

func TestVODConsole(t *testing.T) {
	e := newTestVOD(t)
	mux := e.srv.Handler()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/console/", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `data-service="VOD"`) {
		t.Fatal("wrong console service")
	}
	var cookie *http.Cookie
	call := func(op string, body map[string]any, status int) map[string]any {
		t.Helper()
		r := httptest.NewRequest("POST", "/console/api/"+op, strings.NewReader(jsonString(body)))
		r.Header.Set("X-OpenVaaS-Console", "1")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), demoSK) {
			t.Fatalf("%s: http %d", op, w.Code)
		}
		if cookies := w.Result().Cookies(); len(cookies) > 0 {
			cookie = cookies[0]
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	call("session", nil, 401)
	call("login", map[string]any{"AccessKeyId": demoAK, "AccessKeySecret": demoSK}, 200)
	if cookie == nil || cookie.Name != "openvaas_vod" || !cookie.HttpOnly {
		t.Fatal("missing service-specific cookie")
	}
	call("call", map[string]any{"Action": "ListVideos"}, 200)
	call("call", map[string]any{"Action": "ListJobs"}, 404)
	call("call", map[string]any{"Action": "ListVideos", "Params": map[string]any{"UserId": 1002}}, 400)
	call("logout", nil, 200)
	call("session", nil, 401)
}

func TestAccountBoundaries(t *testing.T) {
	e := newTestVOD(t)
	ctx := context.Background()
	create := func(name string) (int64, *openapi.Client) {
		user := e.do(t, e.root, "CreateUser", map[string]any{"UserName": name})
		if warning := user["ProvisioningWarning"]; warning != nil {
			t.Fatalf("provisioning: %v", warning)
		}
		key := obj(user["AccessKey"])
		return int64(obj(user["User"])["UserId"].(float64)), openapi.NewClient(e.baseURL, str(key["AccessKeyId"]), str(key["AccessKeySecret"]), APIVersion)
	}
	if err := e.doErr(t, e.client, "AddVodDomain", map[string]any{"DomainName": "play-1002.openvod.local"}); !openapi.IsCode(err, "Forbidden") {
		t.Fatalf("reserved hostname: %v", err)
	}
	id, second := create("second")
	data := e.do(t, second, "GetVodOverview", nil)
	if data["EnabledDomains"] != float64(1) || data["VideoCount"] != float64(0) {
		t.Fatalf("new account overview: %v", data)
	}
	const host = "video.broadcast.example"
	e.do(t, e.client, "AddVodDomain", map[string]any{"DomainName": host})
	if err := e.doErr(t, second, "PreloadVodObjectCaches", map[string]any{"ObjectPath": "https://" + host + "/content.mp4"}); !openapi.IsCode(err, "InvalidDomainName.NotFound") {
		t.Fatalf("foreign maintenance task: %v", err)
	}
	e.do(t, second, "RefreshVodObjectCaches", map[string]any{"ObjectPath": "/video/test/index.m3u8"})
	tasks, _, err := e.srv.svc.EdgeTasks(ctx, 0, 100, "")
	if err != nil || len(tasks) != 1 || tasks[0].TenantID != id || tasks[0].DomainName != "play-1002.openvod.local" {
		t.Fatalf("path-only task: %+v %v", tasks, err)
	}
	defaultHost := "play-1001.openvod.local"
	// A failure on the last domain must roll the entire batch back.
	err = e.doErr(t, e.client, "BatchSetVodDomainConfigs", map[string]any{
		"DomainNames": []string{defaultHost, "play-1002.openvod.local"},
		"Functions":   []FunctionSpec{{FunctionArgs: []FunctionArg{{ArgName: FnURLAuth, ArgValue: "off"}}}},
	})
	if !openapi.IsCode(err, "InvalidDomainName.NotFound") {
		t.Fatal(err)
	}
	play, err := e.srv.svc.playDomain(ctx, 1001, defaultHost)
	if err != nil || !play.auth.Enabled {
		t.Fatalf("partial domain config update: %v", err)
	}
	e.do(t, e.client, "BatchSetVodDomainConfigs", map[string]any{
		"DomainNames": []string{host},
		"Functions": []FunctionSpec{
			{FunctionArgs: []FunctionArg{{ArgName: FnHTTPS, ArgValue: "on"}}},
			{FunctionArgs: []FunctionArg{{ArgName: FnURLAuth, ArgValue: `{"type":"b"}`}}},
		},
	})
	play, err = e.srv.svc.playDomain(ctx, 1001, host)
	if err != nil || play.scheme != "https" || play.auth.Timeout <= 0 {
		t.Fatalf("invalid protocol or default TTL: %v", err)
	}
	traffic := DomainUsage{TenantID: 1001, DomainName: host, HourTs: time.Now().UTC().Truncate(time.Hour).Unix(), Requests: 7}
	if err = e.srv.svc.ReportEdgeUsage(ctx, []DomainUsage{traffic}); err != nil {
		t.Fatal(err)
	}
	e.do(t, e.client, "PreloadVodObjectCaches", map[string]any{"ObjectPath": "https://" + host + "/content.mp4"})
	e.do(t, e.client, "DeleteVodDomain", map[string]any{"DomainName": host})
	e.do(t, second, "AddVodDomain", map[string]any{"DomainName": host})
	if err = e.srv.svc.ReportEdgeUsage(ctx, []DomainUsage{traffic}); err != nil {
		t.Fatal(err)
	}
	if rows, err := e.srv.store.ListDomainUsage(ctx, id, host, time.Unix(0, 0), time.Now()); err != nil || len(rows) != 0 {
		t.Fatalf("previous usage %v %v", rows, err)
	}
	if tasks, _, err := e.srv.svc.EdgeTasks(ctx, 0, 100, ""); err != nil || len(tasks) != 1 {
		t.Fatalf("stale maintenance task: %+v %v", tasks, err)
	}
	play, err = e.srv.svc.playDomain(ctx, id, host)
	if err != nil || play.scheme != "http" || play.auth.Type != "a" {
		t.Fatalf("previous settings persisted: %v", err)
	}
	e.do(t, second, "CreateUploadVideo", map[string]any{"FileName": "second.mp4"})
	e.do(t, e.root, "UpdateUser", map[string]any{"UserId": id, "Status": "Disabled"})
	domains, _, err := e.srv.svc.EdgeDomains(ctx, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range domains {
		if d.TenantID == id && d.Status == "Enabled" {
			t.Error("disabled account retained playback")
		}
	}
	e.do(t, e.root, "DeleteUser", map[string]any{"UserId": id})
	if err = e.doErr(t, e.root, "CreateUser", map[string]any{"UserName": "reuse", "UserId": id}); !openapi.IsCode(err, "EntityAlreadyExists.User") {
		t.Fatalf("retired account was reused: %v", err)
	}
	nextID, next := create("second")
	if nextID <= id || e.do(t, next, "GetVodOverview", nil)["VideoCount"] != float64(0) {
		t.Fatal("new account inherited old media")
	}
}

func TestVideoPatchAndDefaultTemplate(t *testing.T) {
	e := newTestVOD(t)
	ticket := e.do(t, e.client, "CreateUploadVideo", map[string]any{"FileName": "edit.mp4", "Description": "original", "Tags": "first,second"})
	id := str(ticket["VideoId"])
	e.do(t, e.client, "UpdateVideoInfo", map[string]any{"VideoId": id, "Title": "renamed"})
	v := obj(e.do(t, e.client, "GetVideoInfo", map[string]any{"VideoId": id})["Video"])
	if v["Description"] != "original" || v["Tags"] != "first,second" {
		t.Fatal("metadata omitted from a patch was cleared")
	}
	v = obj(e.do(t, e.client, "UpdateVideoInfo", map[string]any{"VideoId": id, "Description": "", "Tags": ""})["Video"])
	if v["Description"] != "" || v["Tags"] != "" || v["Title"] != "renamed" {
		t.Fatalf("metadata clear failed: %+v", v)
	}
	groups, _, err := e.srv.store.ListTemplateGroups(context.Background(), 1001, 1, 10)
	if err != nil || len(groups) != 1 {
		t.Fatal("missing default transcode group")
	}
	for _, r := range groups[0].Templates {
		m, err := toMPSTemplate(r)
		if err != nil || m.TransConfig == nil || m.TransConfig.AdjDarMethod != "none" {
			t.Fatalf("VOD aspect ratio: %v", err)
		}
	}
}
