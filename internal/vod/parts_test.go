package vod

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

type pausedBody struct {
	data            io.Reader
	started, resume chan struct{}
	once            sync.Once
}

func (b *pausedBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.started); <-b.resume })
	return b.data.Read(p)
}

func (e *vodEnv) uploadRequest(id, token, path string, body io.Reader, size int64) int {
	method := http.MethodPut
	if strings.HasPrefix(path, "/complete") {
		method = http.MethodPost
	}
	req := httptest.NewRequest(method, "/upload/video/"+id+path, body)
	req.ContentLength = size
	req.Header.Set("X-Upload-Token", token)
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, req)
	return w.Code
}

func (e *vodEnv) pausedUpload(t *testing.T, id, token, path string) func() int {
	t.Helper()
	b := &pausedBody{data: strings.NewReader("old"), started: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan int, 1)
	finish := sync.OnceValue(func() int {
		close(b.resume)
		select {
		case code := <-done:
			return code
		case <-time.After(15 * time.Second):
			t.Fatal("upload did not finish")
			return 0
		}
	})
	t.Cleanup(func() { finish() })
	go func() { done <- e.uploadRequest(id, token, path, b, 3) }()
	select {
	case <-b.started:
	case <-time.After(15 * time.Second):
		t.Fatal("storage did not start reading the body")
	}
	return finish
}

func (e *vodEnv) ticketForTest(t *testing.T, id string, expected ...string) (*UploadSession, string) {
	t.Helper()
	action, params := "CreateUploadVideo", map[string]any{"FileName": "ingest.mp4"}
	if id != "" {
		action, params = "RefreshUploadVideo", map[string]any{"VideoId": id}
	}
	ticket := e.do(t, e.client, action, params)
	parts, _ := ticket["UploadedParts"].([]any)
	if len(parts) != len(expected) {
		t.Fatalf("got %d confirmed parts, expected %d", len(parts), len(expected))
	}
	for i, content := range expected {
		stored := obj(parts[i])
		sum := sha256.Sum256([]byte(content))
		if stored["PartNumber"] != float64(i+1) || stored["Size"] != float64(len(content)) || stored["SHA256"] != hex.EncodeToString(sum[:]) || len(stored) != 3 {
			t.Fatalf("unexpected part receipt: %v", stored)
		}
	}
	token := str(decodeB64JSON(t, str(ticket["UploadAuth"]))["UploadToken"])
	sess, err := e.srv.svc.AuthorizeUpload(context.Background(), KindVideo, str(ticket["VideoId"]), token)
	if err != nil {
		t.Fatal(err)
	}
	return sess, token
}

func (e *vodEnv) checkSource(t *testing.T, session *UploadSession, want string) {
	t.Helper()
	ctx := context.Background()
	v, err := e.srv.store.GetVideo(ctx, session.TenantID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.SourceKey != session.ObjectKey || v.SourceSize != int64(len(want)) {
		t.Fatal("unexpected source metadata")
	}
	r, _, err := e.store.Get(ctx, v.Bucket, v.SourceKey, storage.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil || string(data) != want {
		t.Fatalf("source contents %q, error %v", data, err)
	}
}

func TestUploadPartRefresh(t *testing.T) {
	e := newTestVOD(t)
	ctx := context.Background()
	sess, token := e.ticketForTest(t, "")
	if code := e.uploadRequest(sess.ID, token, "?part=1&parts=2", strings.NewReader("one"), 3); code != 200 {
		t.Fatal(code)
	}
	finish := e.pausedUpload(t, sess.ID, token, "?part=2&parts=2")
	fresh, newToken := e.ticketForTest(t, sess.ID, "one")
	if code := e.uploadRequest(sess.ID, newToken, "?part=2&parts=2", strings.NewReader("two"), 3); code != 200 {
		t.Fatal(code)
	}
	if code := finish(); code != 409 {
		t.Fatalf("stale writer returned %d", code)
	}
	if code := e.uploadRequest(sess.ID, newToken, "/complete?parts=2", nil, 0); code != 200 {
		t.Fatal(code)
	}
	// A client may see an error even after a successful COMMIT.
	e.srv.discardUncommitted(ctx, e.store, fresh)
	for i := 0; i < 2; i++ {
		if err := e.srv.svc.collectUploadParts(ctx); err != nil {
			t.Fatal(err)
		}
	}
	objects, err := e.store.List(ctx, sess.Bucket, sess.ObjectKey+".part.", 0)
	if err != nil || len(objects) != 0 {
		t.Fatalf("%d uncollected parts, error %v", len(objects), err)
	}
	e.checkSource(t, fresh, "onetwo")
}

func TestExpiredUploadWriter(t *testing.T) {
	e := newTestVOD(t)
	ctx := context.Background()
	sess, token := e.ticketForTest(t, "")
	finish := e.pausedUpload(t, sess.ID, token, "")
	if _, err := e.srv.db.ExecContext(ctx, `UPDATE vod_upload_sessions SET expires_at=? WHERE id=?`, time.Now().Add(-time.Minute).UnixMilli(), sess.ID); err != nil {
		t.Fatal(err)
	}
	fresh, newToken := e.ticketForTest(t, sess.ID)
	if fresh.ObjectKey == sess.ObjectKey {
		t.Fatal("expired request still owns the replacement key")
	}
	if code := e.uploadRequest(sess.ID, newToken, "", strings.NewReader("new"), 3); code != 200 {
		t.Fatal(code)
	}
	if code := finish(); code != 409 {
		t.Fatalf("expired writer returned %d", code)
	}
	e.checkSource(t, fresh, "new")
}

func TestPartCleanupAndLegacyUpload(t *testing.T) {
	e := newTestVOD(t)
	ctx := context.Background()
	sess, token := e.ticketForTest(t, "")
	for _, content := range []string{"one", "two"} {
		if code := e.uploadRequest(sess.ID, token, "?part=1&parts=2", strings.NewReader(content), 3); code != 200 {
			t.Fatal(code)
		}
	}
	if err := e.srv.svc.collectUploadParts(ctx); err != nil {
		t.Fatal(err)
	}
	objects, err := e.store.List(ctx, sess.Bucket, sess.ObjectKey+".part.", 0)
	if err != nil || len(objects) != 1 {
		t.Fatalf("expected one live part, got %d, error %v", len(objects), err)
	}
	// Older versions stored parts at a fixed key without a manifest.
	if _, err := e.store.Put(ctx, sess.Bucket, partKey(sess.ObjectKey, 2), strings.NewReader("end"), 3, storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if code := e.uploadRequest(sess.ID, token, "/complete?parts=2", nil, 0); code != 200 {
		t.Fatal(code)
	}
	e.checkSource(t, sess, "twoend")
	expired, token := e.ticketForTest(t, "")
	if code := e.uploadRequest(expired.ID, token, "?part=1&parts=2", strings.NewReader("abc"), 3); code != 200 {
		t.Fatal(code)
	}
	if _, err := e.srv.db.ExecContext(ctx, `UPDATE vod_upload_sessions SET expires_at=? WHERE id=?`, time.Now().Add(-25*time.Hour).UnixMilli(), expired.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.srv.svc.collectUploadParts(ctx); err != nil {
		t.Fatal(err)
	}
	objects, err = e.store.List(ctx, expired.Bucket, expired.ObjectKey+".part.", 0)
	if err != nil || len(objects) != 0 {
		t.Fatalf("expired upload left %d parts, error %v", len(objects), err)
	}
}
