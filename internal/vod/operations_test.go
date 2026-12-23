package vod

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/webhook"
)

func TestPullRecoveryAndQuota(t *testing.T) {
	e := newTestVOD(t)
	e.srv.StopBackground()
	ctx := context.Background()
	svc := e.srv.svc
	store := e.srv.store
	// Other tests can leave their own media in a shared native MinIO bucket.
	objects := func() map[string]string {
		t.Helper()
		objs, err := e.store.List(ctx, "ovod-1001", "video/", 0)
		if err != nil {
			t.Fatal(err)
		}
		result := map[string]string{}
		for _, obj := range objs {
			result[obj.Key] = obj.ETag
		}
		return result
	}
	before := objects()
	var hits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/bad.mp4" {
			w.WriteHeader(503)
			return
		}
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "video")
	}))
	defer origin.Close()
	url := origin.URL + "/demo.mp4?signature=private-source"
	invalid := map[string]any{"UploadURLs": []UploadURL{{SourceURL: url}, {SourceURL: "file:///invalid"}}}
	if err := e.doErr(t, e.client, "UploadMediaByURL", invalid); !openapi.IsCode(err, "InvalidParameter") {
		t.Fatal(err)
	}
	if r := e.do(t, e.client, "ListURLUploadJobs", nil); r["Total"] != float64(0) {
		t.Fatal("invalid batch created a partial job")
	}
	if _, err := e.srv.db.ExecContext(ctx, "UPDATE vod_tenant_settings SET quota_storage_bytes=4 WHERE tenant_id=1001"); err != nil {
		t.Fatal(err)
	}
	ids, err := svc.UploadMediaByURL(ctx, 1001, []UploadURLItem{{SourceURL: url}}, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	job, err := store.GetURLUploadJob(ctx, 1001, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	job.ClaimID = "stopped"
	if ok, err := store.claimPull(ctx, *job); err != nil || !ok {
		t.Fatal("initial claim", err)
	}
	if err = svc.ProcessURLUploads(ctx); err != nil || hits.Load() != 0 {
		t.Fatal("live claim was stolen", err)
	}
	if _, err = e.srv.db.ExecContext(ctx, "UPDATE vod_url_upload_jobs SET updated_at=0 WHERE job_id=?", job.JobID); err != nil {
		t.Fatal(err)
	}
	if err = svc.ProcessURLUploads(ctx); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatal("expired claim was not reassigned")
	}
	if err = store.finishPull(ctx, *job, nil, 0, "", uploadEffects{}); !openapi.IsCode(err, "InvalidUpload.Status") {
		t.Fatal("stale claim committed", err)
	}
	info := e.do(t, e.client, "ListURLUploadJobs", map[string]any{"UploadJobId": job.JobID})
	if strings.Contains(jsonString(info), "private-source") {
		t.Fatal("source credentials in pull history")
	}
	entry := obj(arr(info["URLUploadInfoList"])[0])
	if entry["Status"] != "fail" || entry["ErrorCode"] != "QuotaExceeded.Storage" {
		t.Fatalf("unknown-length quota: %v", entry)
	}
	if r := e.do(t, e.client, "GetVodOverview", nil); r["VideoCount"] != float64(0) {
		t.Fatal("over-quota pull created a video")
	}
	if !maps.Equal(before, objects()) {
		t.Fatal("rejected upload changed stored objects")
	}
	if _, err := svc.UploadMediaByURL(ctx, 1001, []UploadURLItem{{SourceURL: origin.URL + "/bad.mp4?signature=private-source"}}, 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProcessURLUploads(ctx); err != nil {
		t.Fatal(err)
	}
	page := e.do(t, e.client, "ListURLUploadJobs", map[string]any{"PageSize": 1})
	if page["Total"] != float64(2) || len(arr(page["URLUploadInfoList"])) != 1 || strings.Contains(jsonString(page), "private-source") {
		t.Fatal("unexpected history pagination or redaction")
	}
}

func TestCallbackHistoryAndRedelivery(t *testing.T) {
	e := newTestVOD(t)
	e.srv.StopBackground()
	ctx := context.Background()
	s := e.srv.svc
	s.cfg.Callback.MaxAttempts = 1
	const callbackKey = "callback-test-secret"
	received := make(chan string, 4)
	var attempts atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || !webhook.Verify(callbackKey, r.Header.Get(webhook.HeaderTimestamp), raw, r.Header.Get(webhook.HeaderSignature), time.Now(), time.Minute) {
			t.Error("invalid signed event")
		}
		var event map[string]any
		if err = json.Unmarshal(raw, &event); err != nil {
			t.Error(err)
		}
		received <- r.Header.Get(webhook.HeaderDelivery) + "/" + str(event["RequestId"])
		if attempts.Add(1) == 1 {
			http.Error(w, "private-body", 503)
			return
		}
		w.WriteHeader(204)
	}))
	defer endpoint.Close()
	e.do(t, e.client, "SetMessageCallback", map[string]any{"CallbackURL": endpoint.URL + "?secret=private-query", "AuthKey": callbackKey})
	ticket := e.do(t, e.client, "CreateUploadVideo", map[string]any{"FileName": "example.mp4", "Title": "private-body"})
	e.uploadFile(t, "video", ticket, e.sample(t))
	if err := s.DeliverCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	report := e.do(t, e.client, "ListVodCallbacks", map[string]any{"Status": "Failed"})
	if report["Total"] != float64(1) || strings.Contains(jsonString(report), "private-") {
		t.Fatal("invalid callback summary")
	}
	entry := obj(arr(report["CallbackList"])[0])
	if entry["ErrorMessage"] != "HTTP 503" || entry["Attempts"] != float64(1) || entry["VideoId"] != ticket["VideoId"] {
		t.Fatal(entry)
	}
	id := str(entry["CallbackId"])
	args := map[string]any{"CallbackId": id}
	if err := e.srv.store.retryCallback(ctx, 2002, 1); !openapi.IsCode(err, "InvalidCallback.Status") {
		t.Fatalf("cross-account retry: %v", err)
	}
	key := obj(e.do(t, e.client, "CreateAccessKey", map[string]any{"Scope": "readonly"})["AccessKey"])
	reader := openapi.NewClient(e.baseURL, str(key["AccessKeyId"]), str(key["AccessKeySecret"]), APIVersion)
	e.do(t, reader, "ListVodCallbacks", nil)
	if r := e.do(t, reader, "GetMessageCallback", nil); strings.Contains(jsonString(r), "private-") {
		t.Fatal("private callback URL returned to read-only caller")
	}
	if err := e.doErr(t, reader, "RetryVodCallback", args); !openapi.IsCode(err, "Forbidden") {
		t.Fatalf("read-only retry: %v", err)
	}
	e.do(t, e.client, "RetryVodCallback", args)
	if err := e.doErr(t, e.client, "RetryVodCallback", args); !openapi.IsCode(err, "InvalidCallback.Status") {
		t.Fatalf("duplicate retry: %v", err)
	}
	if err := s.DeliverCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected two attempts, got %d", attempts.Load())
	}
	if first, second := <-received, <-received; first != second || first != "vod-"+id+"/"+str(entry["EventId"]) {
		t.Fatal("event or delivery ID changed across retries")
	}
	final := e.do(t, e.client, "ListVodCallbacks", map[string]any{"Status": "Success"})
	if final["Total"] != float64(1) {
		t.Fatal(final)
	}
}
