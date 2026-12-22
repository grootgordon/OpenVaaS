package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

// The same conformance suite runs against every backend so that the local
// filesystem store and the S3 store cannot drift apart.

func newFSTestStore(t *testing.T) Store {
	t.Helper()
	s, err := NewFSStore("local", t.TempDir())
	if err != nil {
		t.Fatalf("NewFSStore: %v", err)
	}
	return s
}

// newS3TestStore serves the S3 protocol in-process with gofakes3.
func newS3TestStore(t *testing.T) Store {
	t.Helper()
	fake := gofakes3.New(s3mem.New(), gofakes3.WithLogger(gofakes3.DiscardLog())).Server()
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)
	pathStyle := true
	s, err := NewS3Store("s3", S3Config{
		Endpoint: strings.TrimPrefix(ts.URL, "http://"), Region: "us-east-1",
		AccessKey: "test", SecretKey: "test", PathStyle: &pathStyle,
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}
	return s
}

// newRealS3TestStore connects to a real S3 compatible server configured
// through the environment (the same variables as internal/testenv; they are
// read here directly because testenv imports this package). It is only
// added to the suite when OPENVAAS_TEST_S3_ENDPOINT is set;
// scripts/test-minio.sh does that against a fresh MinIO.
func newRealS3TestStore(t *testing.T) Store {
	t.Helper()
	endpoint := strings.TrimSpace(os.Getenv("OPENVAAS_TEST_S3_ENDPOINT"))
	if endpoint == "" {
		t.Skip("OPENVAAS_TEST_S3_ENDPOINT not set")
	}
	ak := os.Getenv("OPENVAAS_TEST_S3_ACCESS_KEY")
	if ak == "" {
		ak = "minioadmin"
	}
	sk := os.Getenv("OPENVAAS_TEST_S3_SECRET_KEY")
	if sk == "" {
		sk = "minioadmin"
	}
	pathStyle := true
	s, err := NewS3Store("reals3", S3Config{
		Endpoint: endpoint, Region: "us-east-1",
		AccessKey: ak, SecretKey: sk, PathStyle: &pathStyle,
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}
	return s
}

func TestStoreConformance(t *testing.T) {
	backends := []struct {
		name  string
		build func(*testing.T) Store
	}{
		{"fs", newFSTestStore},
		{"s3", newS3TestStore},
		{"reals3", newRealS3TestStore},
	}
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			runStoreSuite(t, b.build(t))
		})
	}
}

func readAll(t *testing.T, rc io.ReadCloser) string {
	t.Helper()
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read object: %v", err)
	}
	return string(b)
}

func runStoreSuite(t *testing.T, s Store) {
	ctx := context.Background()
	const bucket = "test-bucket"
	if err := s.EnsureBucket(ctx, bucket); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	if err := s.EnsureBucket(ctx, bucket); err != nil {
		t.Fatalf("EnsureBucket (idempotent): %v", err)
	}
	if ok, err := s.BucketExists(ctx, bucket); err != nil || !ok {
		t.Fatalf("BucketExists = %v, %v", ok, err)
	}
	if ok, err := s.BucketExists(ctx, "missing-bucket"); err != nil || ok {
		t.Fatalf("BucketExists(missing) = %v, %v", ok, err)
	}

	// Put / Head / Get.
	body := "0123456789abcdefghij"
	info, err := s.Put(ctx, bucket, "a/b/one.txt", strings.NewReader(body), int64(len(body)), PutOptions{ContentType: "text/plain"})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if info.Size != int64(len(body)) || info.ETag == "" {
		t.Errorf("Put info = %+v", info)
	}
	head, err := s.Head(ctx, bucket, "a/b/one.txt")
	if err != nil {
		t.Fatalf("Head: %v", err)
	}
	if head.Size != int64(len(body)) || head.ContentType != "text/plain" {
		t.Errorf("Head = %+v", head)
	}
	rc, _, err := s.Get(ctx, bucket, "a/b/one.txt", GetOptions{})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != body {
		t.Errorf("Get = %q, want %q", got, body)
	}

	// Unknown size and content type by extension.
	if _, err := s.Put(ctx, bucket, "a/b/two.m3u8", strings.NewReader("#EXTM3U\n"), -1, PutOptions{}); err != nil {
		t.Fatalf("Put (unknown size): %v", err)
	}
	if h, err := s.Head(ctx, bucket, "a/b/two.m3u8"); err != nil || h.ContentType != "application/vnd.apple.mpegurl" {
		t.Errorf("Head two.m3u8 = %+v, %v", h, err)
	}

	// A declared size that does not match the body is rejected.
	if _, err := s.Put(ctx, bucket, "a/b/bad.txt", strings.NewReader("abc"), 10, PutOptions{}); err == nil {
		t.Errorf("Put with a wrong size must fail")
	}

	// Missing objects.
	if _, _, err := s.Get(ctx, bucket, "a/b/nope.txt", GetOptions{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(missing) = %v, want ErrNotFound", err)
	}
	if _, err := s.Head(ctx, bucket, "a/b/nope.txt"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Head(missing) = %v, want ErrNotFound", err)
	}

	// Ranges.
	rc, _, err = s.Get(ctx, bucket, "a/b/one.txt", GetOptions{Range: &ByteRange{Start: 2, End: 5}})
	if err != nil {
		t.Fatalf("Get range: %v", err)
	}
	if got := readAll(t, rc); got != "2345" {
		t.Errorf("range [2,5] = %q", got)
	}
	rc, _, err = s.Get(ctx, bucket, "a/b/one.txt", GetOptions{Range: &ByteRange{Start: -3, End: -1}})
	if err != nil {
		t.Fatalf("Get suffix range: %v", err)
	}
	if got := readAll(t, rc); got != "hij" {
		t.Errorf("suffix range = %q", got)
	}
	rc, _, err = s.Get(ctx, bucket, "a/b/one.txt", GetOptions{Range: &ByteRange{Start: 15, End: -1}})
	if err != nil {
		t.Fatalf("Get open range: %v", err)
	}
	if got := readAll(t, rc); got != "fghij" {
		t.Errorf("open range = %q", got)
	}
	if _, _, err := s.Get(ctx, bucket, "a/b/one.txt", GetOptions{Range: &ByteRange{Start: 100, End: 200}}); !errors.Is(err, ErrInvalidRange) {
		t.Errorf("out of range = %v, want ErrInvalidRange", err)
	}

	// Conditional get.
	if _, _, err := s.Get(ctx, bucket, "a/b/one.txt", GetOptions{IfNoneMatch: head.ETag}); !errors.Is(err, ErrNotModified) {
		t.Errorf("IfNoneMatch = %v, want ErrNotModified", err)
	}
	if _, _, err := s.Get(ctx, bucket, "a/b/one.txt", GetOptions{IfNoneMatch: `"other"`}); err != nil {
		t.Errorf("IfNoneMatch with another etag: %v", err)
	}

	// List.
	for i := 0; i < 5; i++ {
		if _, err := s.Put(ctx, bucket, fmt.Sprintf("c/%02d.txt", i), strings.NewReader("x"), 1, PutOptions{}); err != nil {
			t.Fatalf("Put c/%02d: %v", i, err)
		}
	}
	objs, err := s.List(ctx, bucket, "c/", 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(objs) != 5 || objs[0].Key != "c/00.txt" || objs[4].Key != "c/04.txt" {
		t.Errorf("List = %+v", objs)
	}
	if objs, _ := s.List(ctx, bucket, "c/", 2); len(objs) != 2 {
		t.Errorf("List with limit = %d objects", len(objs))
	}
	all, err := s.List(ctx, bucket, "", 0)
	if err != nil || len(all) != 7 {
		t.Errorf("List all = %d objects, %v", len(all), err)
	}

	// Copy (same and different bucket).
	if err := s.Copy(ctx, bucket, "a/b/one.txt", bucket, "a/b/copy.txt"); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	rc, _, err = s.Get(ctx, bucket, "a/b/copy.txt", GetOptions{})
	if err != nil || readAll(t, rc) != body {
		t.Errorf("copied object differs: %v", err)
	}
	if err := s.EnsureBucket(ctx, "other-bucket"); err != nil {
		t.Fatalf("EnsureBucket other: %v", err)
	}
	if err := s.Copy(ctx, bucket, "a/b/one.txt", "other-bucket", "x/one.txt"); err != nil {
		t.Fatalf("Copy across buckets: %v", err)
	}
	if h, err := s.Head(ctx, "other-bucket", "x/one.txt"); err != nil || h.Size != int64(len(body)) {
		t.Errorf("cross-bucket copy = %+v, %v", h, err)
	}

	// Delete.
	if err := s.Delete(ctx, bucket, "a/b/copy.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Head(ctx, bucket, "a/b/copy.txt"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Head after delete = %v", err)
	}
	if err := s.Delete(ctx, bucket, "a/b/copy.txt"); err != nil {
		t.Errorf("Delete (idempotent): %v", err)
	}

	// Invalid keys never escape the bucket.
	for _, key := range []string{"", "/abs", "../up", "a/../../up", "a//b", "a/./b", "back\\slash"} {
		if _, err := s.Put(ctx, bucket, key, strings.NewReader("x"), 1, PutOptions{}); err == nil {
			t.Errorf("Put with key %q must be rejected", key)
		}
	}

	// Concurrent writes to distinct keys.
	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("p/%02d.bin", i)
			payload := bytes.Repeat([]byte{byte(i)}, 1024)
			if _, err := s.Put(ctx, bucket, key, bytes.NewReader(payload), int64(len(payload)), PutOptions{}); err != nil {
				errCh <- err
				return
			}
			rc, _, err := s.Get(ctx, bucket, key, GetOptions{})
			if err != nil {
				errCh <- err
				return
			}
			defer rc.Close()
			got, _ := io.ReadAll(rc)
			if !bytes.Equal(got, payload) {
				errCh <- fmt.Errorf("key %s: content mismatch", key)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent write: %v", err)
	}

	// Presigned URLs: only the S3 backend supports them.
	if s.Kind() == "s3" {
		u, err := s.PresignGet(ctx, bucket, "a/b/one.txt", time.Minute)
		if err != nil || !strings.Contains(u, "X-Amz-Signature=") {
			t.Errorf("PresignGet = %q, %v", u, err)
		}
		u, err = s.PresignPut(ctx, bucket, "a/b/new.txt", time.Minute)
		if err != nil || !strings.Contains(u, "X-Amz-Signature=") {
			t.Errorf("PresignPut = %q, %v", u, err)
		}
	} else {
		if _, err := s.PresignGet(ctx, bucket, "a/b/one.txt", time.Minute); !errors.Is(err, ErrNotSupported) {
			t.Errorf("PresignGet on fs = %v, want ErrNotSupported", err)
		}
	}
}

func TestFSStoreRecoversAfterRestart(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s, err := NewFSStore("local", dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureBucket(ctx, "bucket"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, "bucket", "k/v.txt", strings.NewReader("hello"), 5, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	// A new instance over the same directory sees the object.
	s2, err := NewFSStore("local", dir)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s2.Head(ctx, "bucket", "k/v.txt")
	if err != nil || h.Size != 5 {
		t.Fatalf("Head after restart = %+v, %v", h, err)
	}
	// Temporary files from interrupted writes are never listed.
	if err := os.WriteFile(filepath.Join(dir, "bucket", "k", ".put-123"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	objs, err := s2.List(ctx, "bucket", "", 0)
	if err != nil || len(objs) != 1 {
		t.Fatalf("List = %+v, %v", objs, err)
	}
}

func TestValidateBucketAndKey(t *testing.T) {
	for _, ok := range []string{"abc", "ovod-1001", "my.bucket.name"} {
		if err := ValidateBucket(ok); err != nil {
			t.Errorf("ValidateBucket(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"ab", "Abc", "has_underscore", "-lead", "trail-", "a b"} {
		if err := ValidateBucket(bad); err == nil {
			t.Errorf("ValidateBucket(%q) must fail", bad)
		}
	}
	if got := JoinKey("video/1/", "/source.mp4"); got != "video/1/source.mp4" {
		t.Errorf("JoinKey = %q", got)
	}
	if got := ContentTypeFor("a/b.M3U8"); got != "application/vnd.apple.mpegurl" {
		t.Errorf("ContentTypeFor = %q", got)
	}
}

func TestRegistry(t *testing.T) {
	fsStore, _ := NewFSStore("local", t.TempDir())
	r, err := NewRegistry(map[string]Store{"local": fsStore}, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Default().Name() != "local" {
		t.Errorf("default store = %s", r.Default().Name())
	}
	if _, err := r.Get("missing"); err == nil {
		t.Errorf("Get(missing) must fail")
	}
	if _, err := NewRegistry(map[string]Store{}, ""); err == nil {
		t.Errorf("empty registry must fail")
	}
}
