package mps

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// newTenant creates a second tenant and returns a client for it.
func (e *testEnv) newTenant(t *testing.T, name string) (*openapi.Client, int64) {
	t.Helper()
	created := e.do(t, e.root, "CreateUser", map[string]any{"UserName": name})
	user := created["User"].(map[string]any)
	ak := created["AccessKey"].(map[string]any)
	c := openapi.NewClient(e.ts.URL, ak["AccessKeyId"].(string), ak["AccessKeySecret"].(string), APIVersion)
	return c, int64(user["UserId"].(float64))
}

func (e *testEnv) serviceClient() *openapi.Client {
	return openapi.NewClient(e.ts.URL, "openmps-service", "openmps-service-secret", APIVersion)
}

func (e *testEnv) newServiceClient(t *testing.T) *openapi.Client {
	t.Helper()
	created := e.do(t, e.root, "CreateUser", map[string]any{"UserName": "delegate-service", "Role": "service"})
	key := created["AccessKey"].(map[string]any)
	return openapi.NewClient(e.ts.URL, key["AccessKeyId"].(string), key["AccessKeySecret"].(string), APIVersion)
}

// putObject writes a small object into a bucket of the test store.
func (e *testEnv) putObject(t *testing.T, bucket, key, body string) {
	t.Helper()
	if _, err := e.store.Put(context.Background(), bucket, key, strings.NewReader(body), int64(len(body)), storage.PutOptions{}); err != nil {
		t.Fatalf("put %s/%s: %v", bucket, key, err)
	}
}

func (e *testEnv) getObject(t *testing.T, bucket, key string) string {
	t.Helper()
	rc, _, err := e.store.Get(context.Background(), bucket, key, storage.GetOptions{})
	if err != nil {
		t.Fatalf("get %s/%s: %v", bucket, key, err)
	}
	defer rc.Close()
	b := make([]byte, 4096)
	n, _ := rc.Read(b)
	return string(b[:n])
}

// ------------------------------------------------------------ namespace

func TestBucketNamespaceIsolation(t *testing.T) {
	e := newTestMPS(t)
	svc := e.serviceClient()
	other, otherID := e.newTenant(t, "other")

	// Each tenant has its own platform bucket; names resolve inside the
	// calling tenant.
	e.do(t, svc, "CreateBucket", map[string]any{"TenantId": e.tenant, "Bucket": "media-a"})
	e.do(t, svc, "CreateBucket", map[string]any{"TenantId": otherID, "Bucket": "media-b"})
	e.putObject(t, "media-a", "secret.txt", "first tenant's data")

	if buckets := e.do(t, other, "ListBuckets", nil)["BucketList"].([]any); len(buckets) != 1 ||
		buckets[0].(map[string]any)["Bucket"] != "media-b" {
		t.Fatalf("the other tenant sees %v", buckets)
	}
	// A name of the first tenant does not exist for the second one: every
	// way to reach it answers NotFound.
	for _, action := range []string{"ValidateBucket", "DeleteBucket", "DisableBucket"} {
		if err := e.doErr(t, other, action, map[string]any{"Bucket": "media-a"}); !openapi.IsCode(err, "InvalidBucket.NotFound") {
			t.Errorf("cross-tenant %s = %v", action, err)
		}
	}
	if err := e.doErr(t, other, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": "media-a", "Object": "secret.txt"},
	}); !openapi.IsCode(err, "InvalidBucket.NotFound") {
		t.Errorf("cross-tenant job = %v", err)
	}
	if got := e.getObject(t, "media-a", "secret.txt"); got != "first tenant's data" {
		t.Errorf("object = %q", got)
	}

	// G-30: a regular tenant could register any name in the platform
	// storage, so it could capture "ovod-1005" before tenant 1005 exists
	// and later read that tenant's media. Now it cannot create platform
	// buckets at all, and its own namespace never contains the name.
	if err := e.doErr(t, e.client, "CreateBucket", map[string]any{"Bucket": "ovod-1005"}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("regular tenant registering ovod-1005 = %v", err)
	}
	created := e.do(t, e.root, "CreateUser", map[string]any{"UserName": "future", "UserId": 1005})
	ak := created["AccessKey"].(map[string]any)
	future := openapi.NewClient(e.ts.URL, ak["AccessKeyId"].(string), ak["AccessKeySecret"].(string), APIVersion)
	if buckets := e.do(t, future, "ListBuckets", nil)["BucketList"].([]any); len(buckets) != 0 {
		t.Fatalf("tenant 1005 sees buckets it never registered: %v", buckets)
	}
	// VOD's service account registers ovod-1005 for tenant 1005 later on.
	e.do(t, svc, "CreateBucket", map[string]any{"TenantId": 1005, "Bucket": "ovod-1005"})
	if buckets := e.do(t, future, "ListBuckets", nil)["BucketList"].([]any); len(buckets) != 1 {
		t.Fatalf("tenant 1005 buckets = %v", buckets)
	}
	// The first tenant neither sees nor reaches it.
	for _, b := range e.do(t, e.client, "ListBuckets", nil)["BucketList"].([]any) {
		if b.(map[string]any)["Bucket"] == "ovod-1005" {
			t.Fatal("ovod-1005 shows up in the first tenant's buckets")
		}
	}
	if err := e.doErr(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": "ovod-1005", "Object": "x.mp4"},
	}); !openapi.IsCode(err, "InvalidBucket.NotFound") {
		t.Errorf("first tenant reading ovod-1005 = %v", err)
	}
}

func TestPlatformBucketPermissions(t *testing.T) {
	e := newTestMPS(t)
	svc := e.serviceClient()
	other, otherID := e.newTenant(t, "other")

	// Only the platform administrator and service accounts create
	// platform buckets.
	if err := e.doErr(t, e.client, "CreateBucket", map[string]any{"Bucket": "mine"}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("regular tenant CreateBucket = %v", err)
	}
	if err := e.doErr(t, other, "CreateBucket", map[string]any{"Bucket": "mine", "TenantId": e.tenant}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("regular tenant with TenantId = %v", err)
	}
	if err := e.doErr(t, svc, "CreateBucket", map[string]any{"Bucket": "mine"}); !openapi.IsCode(err, "MissingParameter") {
		t.Errorf("service account without TenantId = %v", err)
	}
	b := e.do(t, svc, "CreateBucket", map[string]any{"TenantId": otherID, "Bucket": "mine"})["Bucket"].(map[string]any)
	if b["Kind"] != BucketKindPlatform || b["Status"] != BucketActive {
		t.Errorf("bucket = %v", b)
	}
	if err := e.doErr(t, svc, "CreateBucket", map[string]any{"TenantId": otherID, "Bucket": "mine"}); !openapi.IsCode(err, "EntityAlreadyExists.Bucket") {
		t.Errorf("duplicate registration = %v", err)
	}
	// The same name for another tenant is a different bucket.
	e.do(t, e.root, "CreateBucket", map[string]any{"UserId": e.tenant, "Bucket": "mine"})

	// A regular tenant can neither disable nor unregister a platform bucket.
	if err := e.doErr(t, other, "DisableBucket", map[string]any{"Bucket": "mine"}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("DisableBucket on a platform bucket = %v", err)
	}
	if err := e.doErr(t, other, "DeleteBucket", map[string]any{"Bucket": "mine"}); !openapi.IsCode(err, "Forbidden") {
		t.Errorf("DeleteBucket on a platform bucket = %v", err)
	}
	// A service account unregisters the other tenant's platform bucket;
	// the first tenant's bucket of the same name stays.
	e.do(t, e.newServiceClient(t), "DeleteBucket", map[string]any{"TenantId": otherID, "Bucket": "mine"})
	if buckets := e.do(t, other, "ListBuckets", nil)["BucketList"].([]any); len(buckets) != 0 {
		t.Errorf("other tenant buckets = %v", buckets)
	}
	if buckets := e.do(t, e.client, "ListBuckets", nil)["BucketList"].([]any); len(buckets) != 2 { // mps-1001 and mine
		t.Errorf("first tenant buckets = %v", buckets)
	}
}

// ------------------------------------------------------------ own buckets

// requireS3 skips a test that needs an S3 compatible backend behind the
// store (run with OPENVAAS_TEST_S3=1, OPENVAAS_TEST_S3_ENDPOINT=... or
// scripts/test-minio.sh).
func requireS3(t *testing.T, e *testEnv) *storage.S3Config {
	t.Helper()
	if e.s3 == nil {
		t.Skip("needs an S3 compatible test store (OPENVAAS_TEST_S3=1 or OPENVAAS_TEST_S3_ENDPOINT)")
	}
	return e.s3
}

func TestRegisterBucket(t *testing.T) {
	ctx := context.Background()
	e := newTestMPS(t)
	s3 := requireS3(t, e)

	// The tenant creates the bucket in its own storage; MPS never creates it.
	if err := e.store.EnsureBucket(ctx, "own-media"); err != nil {
		t.Fatal(err)
	}
	reg := map[string]any{
		"Bucket": "own-media", "Endpoint": s3.Endpoint,
		"AccessKey": s3.AccessKey, "SecretKey": s3.SecretKey,
	}

	// Endpoints outside the allowlist are refused.
	bad := map[string]any{"Bucket": "own-media", "Endpoint": "evil.example.com:9000", "AccessKey": "a", "SecretKey": "b"}
	if err := e.doErr(t, e.client, "RegisterBucket", bad); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("endpoint outside the allowlist = %v", err)
	}
	// A bucket that does not exist on the endpoint, and wrong credentials.
	missing := map[string]any{"Bucket": "never-created", "Endpoint": s3.Endpoint, "AccessKey": s3.AccessKey, "SecretKey": s3.SecretKey}
	if err := e.doErr(t, e.client, "RegisterBucket", missing); !openapi.IsCode(err, "InvalidBucket.NotAccessible") {
		t.Errorf("missing bucket = %v", err)
	}
	if !e.fakeS3 { // the in-process S3 fake accepts any credentials
		wrong := map[string]any{"Bucket": "own-media", "Endpoint": s3.Endpoint, "AccessKey": s3.AccessKey, "SecretKey": "not-the-secret"}
		if err := e.doErr(t, e.client, "RegisterBucket", wrong); !openapi.IsCode(err, "InvalidBucket.NotAccessible") {
			t.Errorf("wrong credentials = %v", err)
		}
	}
	if buckets := e.do(t, e.client, "ListBuckets", nil)["BucketList"].([]any); len(buckets) != 1 { // only mps-1001
		t.Fatalf("failed registrations must leave nothing behind: %v", buckets)
	}

	out := e.do(t, e.client, "RegisterBucket", reg)
	b := out["Bucket"].(map[string]any)
	if b["Kind"] != BucketKindOwn || b["Status"] != BucketActive || b["Endpoint"] != s3.Endpoint || b["AccessKeyId"] != s3.AccessKey {
		t.Fatalf("registered bucket = %v", b)
	}
	if b["LastValidateTime"] == nil {
		t.Error("LastValidateTime must be set after a successful probe")
	}
	for k, v := range b {
		if strings.Contains(strings.ToLower(k), "secret") && v != "" {
			t.Errorf("response exposes %s", k)
		}
	}
	// The probe cleaned up after itself.
	if objs, err := e.store.List(ctx, "own-media", ".openvaas-probe/", 10); err != nil || len(objs) != 0 {
		t.Errorf("probe objects left behind: %v, %v", objs, err)
	}
	// The secret is encrypted at rest.
	var cipher string
	if err := e.srv.db.QueryRowContext(ctx, `SELECT secret_cipher FROM mps_buckets WHERE tenant_id = ? AND name = ?`, e.tenant, "own-media").Scan(&cipher); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cipher, "v1:") || strings.Contains(cipher, s3.SecretKey) {
		t.Errorf("secret is not encrypted at rest: %q", cipher)
	}
	if err := e.doErr(t, e.client, "RegisterBucket", reg); !openapi.IsCode(err, "EntityAlreadyExists.Bucket") {
		t.Errorf("second registration = %v", err)
	}

	// A job reads from and writes to the own bucket.
	e.uploadSample(t, "input/sample.mp4")
	if err := e.store.Copy(ctx, e.bucket, "input/sample.mp4", "own-media", "input/sample.mp4"); err != nil {
		t.Fatal(err)
	}
	job := e.do(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": "own-media", "Object": "input/sample.mp4"},
	})
	e.waitJob(t, e.client, job["Job"].(map[string]any)["JobId"].(string))

	// Validate again: the timestamp moves.
	before := b["LastValidateTime"]
	time.Sleep(1100 * time.Millisecond)
	v := e.do(t, e.client, "ValidateBucket", map[string]any{"Bucket": "own-media"})["Bucket"].(map[string]any)
	if v["LastValidateTime"] == before {
		t.Errorf("LastValidateTime did not change: %v", v["LastValidateTime"])
	}

	// Credentials: a wrong secret is rejected and nothing changes; the
	// right one is stored.
	if !e.fakeS3 {
		if err := e.doErr(t, e.client, "UpdateBucketCredentials", map[string]any{
			"Bucket": "own-media", "AccessKey": s3.AccessKey, "SecretKey": "wrong",
		}); !openapi.IsCode(err, "InvalidBucket.NotAccessible") {
			t.Errorf("wrong credentials = %v", err)
		}
		if got := e.do(t, e.client, "ValidateBucket", map[string]any{"Bucket": "own-media"})["Bucket"].(map[string]any); got["AccessKeyId"] != s3.AccessKey {
			t.Errorf("failed update changed the key: %v", got)
		}
	}
	e.do(t, e.client, "UpdateBucketCredentials", map[string]any{
		"Bucket": "own-media", "AccessKey": s3.AccessKey, "SecretKey": s3.SecretKey,
	})

	// Disable: new jobs are refused; enable: they work again.
	d := e.do(t, e.client, "DisableBucket", map[string]any{"Bucket": "own-media"})["Bucket"].(map[string]any)
	if d["Status"] != BucketDisabled {
		t.Fatalf("disabled bucket = %v", d)
	}
	if err := e.doErr(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": "own-media", "Object": "input/sample.mp4"},
	}); !openapi.IsCode(err, "InvalidBucket.Disabled") {
		t.Errorf("job on a disabled bucket = %v", err)
	}
	e.do(t, e.client, "EnableBucket", map[string]any{"Bucket": "own-media"})
	job = e.do(t, e.client, "SubmitMediaInfoJob", map[string]any{
		"Input": map[string]any{"Bucket": "own-media", "Object": "input/sample.mp4"},
	})
	e.waitJob(t, e.client, job["Job"].(map[string]any)["JobId"].(string))

	// Another tenant cannot see the own bucket at all.
	other, _ := e.newTenant(t, "other")
	if err := e.doErr(t, other, "ValidateBucket", map[string]any{"Bucket": "own-media"}); !openapi.IsCode(err, "InvalidBucket.NotFound") {
		t.Errorf("cross-tenant own bucket = %v", err)
	}
	if err := e.doErr(t, other, "DeleteBucket", map[string]any{"Bucket": "own-media"}); !openapi.IsCode(err, "InvalidBucket.NotFound") {
		t.Errorf("cross-tenant DeleteBucket = %v", err)
	}
	// A service account acting for the tenant is bound by the same probe.
	if !e.fakeS3 {
		if err := e.doErr(t, e.newServiceClient(t), "UpdateBucketCredentials", map[string]any{
			"TenantId": e.tenant, "Bucket": "own-media", "AccessKey": "x", "SecretKey": "y",
		}); !openapi.IsCode(err, "InvalidBucket.NotAccessible") {
			t.Errorf("service account with credentials that cannot be probed = %v", err)
		}
	}
	// A platform bucket cannot be given tenant credentials.
	if err := e.doErr(t, e.client, "UpdateBucketCredentials", map[string]any{
		"Bucket": e.bucket, "AccessKey": s3.AccessKey, "SecretKey": s3.SecretKey,
	}); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("credentials on a platform bucket = %v", err)
	}
}

func TestRegisterBucketNeedsMasterKey(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.Database = testenv.Database(t, filepath.Join(dir, "mps.db"))
	cfg.Storage.Stores["local"] = testStoreConfig(t, dir)
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Worker.Enabled = false
	cfg.Security.MasterKey = "" // no master key: secrets would be stored in plaintext
	cfg.Storage.EndpointAllowlist = []EndpointPolicy{{Endpoint: "minio.example:9000"}}
	srv, err := New(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	c := openapi.NewClient(ts.URL, demoAK, demoSK, APIVersion)
	_, err = c.Do(context.Background(), "RegisterBucket", map[string]any{
		"Bucket": "own", "Endpoint": "minio.example:9000", "AccessKey": "a", "SecretKey": "b",
	})
	if !openapi.IsCode(err, "Forbidden") {
		t.Errorf("registration without a master key = %v", err)
	}
}

func TestRegisterBucketWithoutAllowlist(t *testing.T) {
	e := newTestMPS(t)
	// The filesystem test store has no S3 endpoint, so the platform has
	// no allowlist: own buckets cannot be registered at all.
	if err := e.doErr(t, e.client, "RegisterBucket", map[string]any{
		"Bucket": "own", "Endpoint": "minio.example:9000", "AccessKey": "a", "SecretKey": "b",
	}); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("registration without an allowlist = %v", err)
	}
	for _, tc := range []struct{ name, params string }{
		{"no endpoint", `{"Bucket":"own","AccessKey":"a","SecretKey":"b"}`},
		{"no key id", `{"Bucket":"own","Endpoint":"minio.example:9000","SecretKey":"b"}`},
		{"no secret", `{"Bucket":"own","Endpoint":"minio.example:9000","AccessKey":"a"}`},
		{"bad bucket name", `{"Bucket":"Own_Media","Endpoint":"minio.example:9000","AccessKey":"a","SecretKey":"b"}`},
	} {
		var params map[string]any
		if err := json.Unmarshal([]byte(tc.params), &params); err != nil {
			t.Fatal(err)
		}
		if err := e.doErr(t, e.client, "RegisterBucket", params); err == nil {
			t.Errorf("%s: expected an error", tc.name)
		}
	}
}

// TestOwnBucketOnSeparateStorage runs a whole job against a bucket that
// lives in a different S3 service than the platform's store: the input is
// read from the tenant's storage, the output is written back there, and
// nothing touches the platform's storage.
func TestOwnBucketOnSeparateStorage(t *testing.T) {
	ctx := context.Background()
	e := newTestMPS(t)

	own := testenv.FakeS3Server(t)
	ownStore, err := storage.NewS3Store("own", own)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.svc.EndpointAllowlist = append(e.srv.svc.EndpointAllowlist, EndpointPolicy{
		Endpoint: own.Endpoint, Region: own.Region, UseSSL: own.UseSSL,
		PathStyle: own.PathStyle == nil || *own.PathStyle,
	})
	if err := ownStore.EnsureBucket(ctx, "elsewhere"); err != nil {
		t.Fatal(err)
	}
	e.do(t, e.client, "RegisterBucket", map[string]any{
		"Bucket": "elsewhere", "Endpoint": own.Endpoint, "AccessKey": own.AccessKey, "SecretKey": own.SecretKey,
	})

	// The input exists only in the tenant's storage.
	e.uploadSample(t, "input/sample.mp4")
	rc, info, err := e.store.Get(ctx, e.bucket, "input/sample.mp4", storage.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ownStore.Put(ctx, "elsewhere", "input/sample.mp4", rc, info.Size, storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	rc.Close()
	// The platform's store has no such bucket at all.
	if ok, err := e.store.BucketExists(ctx, "elsewhere"); err != nil || ok {
		t.Fatalf("the platform store must not know the bucket: %v, %v", ok, err)
	}

	tplID := e.addTranscodeTemplate(t, "mp4", ffmpeg.TranscodeTemplate{
		Container: ffmpeg.Container{Format: "mp4"},
		Video:     ffmpeg.Video{Codec: "H.264", Width: 320, Height: 240, Preset: "ultrafast"},
		Audio:     ffmpeg.Audio{Codec: "AAC", Bitrate: "64"},
	})
	out := e.do(t, e.client, "SubmitJobs", map[string]any{
		"Input":   map[string]any{"Bucket": "elsewhere", "Object": "input/sample.mp4"},
		"Outputs": []map[string]any{{"OutputObject": "out/result.mp4", "TemplateId": tplID}},
	})
	jobID := out["JobList"].([]any)[0].(map[string]any)["JobId"].(string)
	e.waitJob(t, e.client, jobID)

	if _, err := ownStore.Head(ctx, "elsewhere", "out/result.mp4"); err != nil {
		t.Fatalf("the output is missing from the tenant's storage: %v", err)
	}
	if e.exists("out/result.mp4") {
		t.Error("the output was written to the platform's bucket")
	}
}
