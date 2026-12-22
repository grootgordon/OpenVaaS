package mps

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/ratelimit"
)

// ---------------------------------------------------------------- rate limit

func TestRateLimitThrottling(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) {
		c.RateLimit.User = ratelimit.Limit{QPS: 1, Burst: 2}
	})
	svc := e.newServiceClient(t)

	// Two calls pass, the third is throttled with 429 and a Retry-After.
	e.do(t, e.client, "ListBuckets", nil)
	e.do(t, e.client, "ListBuckets", nil)
	err := e.doErr(t, e.client, "ListBuckets", nil)
	var apiErr *openapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "Throttling" || apiErr.HTTPStatus != http.StatusTooManyRequests {
		t.Fatalf("third call = %v", err)
	}
	if apiErr.RetryAfter < 1 {
		t.Errorf("Retry-After = %d, want at least 1 second", apiErr.RetryAfter)
	}
	if !apiErr.Retryable {
		t.Error("a throttled call must be marked retryable")
	}

	// Another action has its own bucket.
	e.do(t, e.client, "ListPipeline", nil)
	// The service account's tier is separate from the tenant's quota.
	e.do(t, svc, "ListBuckets", map[string]any{"TenantId": e.tenant})
	e.do(t, svc, "ListBuckets", map[string]any{"TenantId": e.tenant})
	e.do(t, svc, "ListBuckets", map[string]any{"TenantId": e.tenant})
	// Root is not limited.
	for i := 0; i < 10; i++ {
		e.do(t, e.root, "ListBuckets", map[string]any{"TenantId": e.tenant})
	}
	// The tenant is still throttled: the service account did not spend its
	// quota, and nobody refilled it within the test.
	if err := e.doErr(t, e.client, "ListBuckets", nil); !openapi.IsCode(err, "Throttling") {
		t.Errorf("tenant after service calls = %v", err)
	}
}

func TestRateLimitDisabled(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) { c.RateLimit.Enabled = false })
	for i := 0; i < 20; i++ {
		e.do(t, e.client, "ListBuckets", nil)
	}
}

// ---------------------------------------------------------------- audit

var timeFormat = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$`)

func TestOperationLogs(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) { c.Audit.FlushInterval = 20 * time.Millisecond })

	e.do(t, e.client, "ListBuckets", nil)
	e.doErr(t, e.client, "QueryJob", map[string]any{"JobId": "does-not-exist"})
	e.doErr(t, e.client, "RegisterBucket", map[string]any{
		"Bucket": "x", "Endpoint": "minio:9000", "AccessKey": "AKIAEXAMPLE", "SecretKey": "very-secret-value",
	})

	// The logger writes in the background.
	var out map[string]any
	waitFor(t, "the three calls to be logged", func() bool {
		out = e.do(t, e.client, "DescribeOperationLogs", map[string]any{"PageSize": 50})
		for _, l := range out["OperationLogs"].([]any) {
			if l.(map[string]any)["Action"] == "RegisterBucket" {
				return true
			}
		}
		return false
	})
	logs := out["OperationLogs"].([]any)
	byAction := map[string]map[string]any{}
	for _, l := range logs {
		entry := l.(map[string]any)
		byAction[entry["Action"].(string)] = entry
	}
	for _, action := range []string{"ListBuckets", "QueryJob", "RegisterBucket"} {
		if _, ok := byAction[action]; !ok {
			t.Fatalf("no log entry for %s: %v", action, logs)
		}
	}
	if got := byAction["ListBuckets"]; got["Status"].(float64) != 200 {
		t.Errorf("ListBuckets entry = %v", got)
	} else if code, _ := got["Code"].(string); code != "" {
		t.Errorf("a successful call must have no error code: %v", got)
	}
	if got := byAction["QueryJob"]; got["Code"] != "InvalidJobId.NotFound" || got["Status"].(float64) != 404 {
		t.Errorf("QueryJob entry = %v", got)
	}
	reg := byAction["RegisterBucket"]
	if got, _ := reg["Params"].(string); !strings.Contains(got, `"SecretKey":"***"`) {
		t.Errorf("RegisterBucket params = %q: the secret must be masked", got)
	}
	for _, l := range logs {
		entry := l.(map[string]any)
		if raw, _ := entry["Params"].(string); strings.Contains(raw, "very-secret-value") || strings.Contains(raw, "Signature") {
			t.Errorf("entry leaks a credential or a protocol parameter: %v", entry)
		}
		if ct, _ := entry["CreateTime"].(string); !timeFormat.MatchString(ct) {
			t.Errorf("CreateTime = %q, want yyyy-MM-ddTHH:mm:ssZ", ct)
		}
		if entry["UserId"].(float64) != float64(e.tenant) || entry["AccessKeyId"] != demoAK || entry["Role"] != "user" {
			t.Errorf("entry identity = %v", entry)
		}
		if entry["RequestId"] == "" || entry["ClientIp"] == "" {
			t.Errorf("entry lacks request id or client ip: %v", entry)
		}
	}
	if total := out["Total"].(float64); total < 3 {
		t.Errorf("Total = %v", total)
	}

	// Filters.
	if got := e.do(t, e.client, "DescribeOperationLogs", map[string]any{"ActionName": "QueryJob"})["OperationLogs"].([]any); len(got) != 1 {
		t.Errorf("ActionName filter: %v", got)
	}
	failed := e.do(t, e.client, "DescribeOperationLogs", map[string]any{"Status": "Fail"})["OperationLogs"].([]any)
	if len(failed) != 2 {
		t.Errorf("Status=Fail: %d entries", len(failed))
	}
	if got := e.do(t, e.client, "DescribeOperationLogs", map[string]any{"Status": "Success", "ActionName": "ListBuckets"})["OperationLogs"].([]any); len(got) != 1 {
		t.Errorf("Status=Success: %v", got)
	}
	if err := e.doErr(t, e.client, "DescribeOperationLogs", map[string]any{"Status": "Maybe"}); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("bad Status = %v", err)
	}

	// Another tenant sees none of it; root sees everything. (The queries
	// themselves are logged too, so the other tenant's own log grows
	// while this waits.)
	other, otherID := e.newTenant(t, "other")
	e.do(t, other, "ListBuckets", nil)
	waitFor(t, "the other tenant's call to be logged", func() bool {
		for _, l := range e.do(t, other, "DescribeOperationLogs", map[string]any{"PageSize": 100})["OperationLogs"].([]any) {
			if l.(map[string]any)["Action"] == "ListBuckets" {
				return true
			}
		}
		return false
	})
	for _, l := range e.do(t, other, "DescribeOperationLogs", map[string]any{"PageSize": 100})["OperationLogs"].([]any) {
		if l.(map[string]any)["UserId"].(float64) != float64(otherID) {
			t.Errorf("the other tenant sees a foreign entry: %v", l)
		}
	}
	rootAll := e.do(t, e.root, "DescribeOperationLogs", map[string]any{"PageSize": 100})
	if total := rootAll["Total"].(float64); total < 4 {
		t.Errorf("root Total = %v", total)
	}
	for _, param := range []string{"UserId", "TenantId"} {
		rootOne := e.do(t, e.root, "DescribeOperationLogs", map[string]any{param: e.tenant, "PageSize": 100})
		for _, l := range rootOne["OperationLogs"].([]any) {
			if l.(map[string]any)["UserId"].(float64) != float64(e.tenant) {
				t.Errorf("root with %s sees %v", param, l)
			}
		}
	}
	for _, params := range []map[string]any{{"UserId": ""}, {"TenantId": 0}, {"UserId": e.tenant, "TenantId": otherID}} {
		if err := e.doErr(t, e.root, "DescribeOperationLogs", params); !openapi.IsCode(err, "InvalidParameter") {
			t.Errorf("invalid audit filter %v = %v", params, err)
		}
	}
	// A regular tenant cannot ask for another tenant's logs: TenantId is
	// ignored, as for every other action.
	for _, l := range e.do(t, e.client, "DescribeOperationLogs", map[string]any{"TenantId": 1002, "PageSize": 100})["OperationLogs"].([]any) {
		if l.(map[string]any)["UserId"].(float64) != float64(e.tenant) {
			t.Errorf("a regular tenant reached another tenant's log: %v", l)
		}
	}
}

func TestOperationLogsDisabled(t *testing.T) {
	e := newTunedMPS(t, func(c *Config) { c.Audit.Enabled = false })
	if err := e.doErr(t, e.client, "DescribeOperationLogs", nil); !openapi.IsCode(err, "InvalidAction.NotFound") {
		t.Errorf("DescribeOperationLogs without audit = %v", err)
	}
}

// ---------------------------------------------------------------- replicas

// twoReplicas starts two MPS API processes against the same database and
// the same Redis, as two replicas of one deployment.
func twoReplicas(t *testing.T, tune func(*Config)) (*testEnv, *testEnv) {
	t.Helper()
	addr := requireRedis(t)
	dir := t.TempDir()
	build := func() *testEnv {
		cfg := DefaultConfig(dir)
		cfg.Database = testenv.Database(t, filepath.Join(dir, "mps.db"))
		cfg.Storage.Stores["local"] = testStoreConfig(t, dir)
		cfg.Server.Listen = "127.0.0.1:0"
		cfg.Worker.Enabled = false
		cfg.Roles = []string{RoleAPI}
		cfg.Dispatch.Mode = DispatchModeQueue
		cfg.Dispatch.Redis.Addr = addr
		cfg.Dispatch.Redis.Password = testenv.RedisPassword()
		cfg.Dispatch.QueuePrefix = "openvaas:test:replicas:" + t.Name() + ":"
		cfg.Dispatch.NoncePrefix = cfg.Dispatch.QueuePrefix + "nonce:"
		cfg.Dispatch.RateLimitPrefix = cfg.Dispatch.QueuePrefix + "ratelimit:"
		if tune != nil {
			tune(&cfg)
		}
		srv, err := New(cfg, testLogger())
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ts := httptest.NewServer(srv.Handler())
		t.Cleanup(func() { ts.Close(); srv.Close() })
		return &testEnv{
			srv: srv, ts: ts,
			client: openapi.NewClient(ts.URL, demoAK, demoSK, APIVersion),
			root:   openapi.NewClient(ts.URL, rootAK, rootSK, APIVersion),
			store:  srv.stores.Default(), bucket: "mps-1001", tenant: 1001,
		}
	}
	return build(), build()
}

func post(values url.Values, endpoint string) (int, map[string]any) {
	resp, err := http.PostForm(endpoint+"/", values)
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestNonceIsSharedAcrossReplicas(t *testing.T) {
	a, b := twoReplicas(t, nil)
	values, err := a.client.BuildParams("ListBuckets", nil)
	if err != nil {
		t.Fatal(err)
	}
	if status, out := post(values, a.ts.URL); status != 200 {
		t.Fatalf("first replica: %d %v", status, out)
	}
	// The very same signed request replayed against another replica.
	if status, out := post(values, b.ts.URL); status == 200 || out["Code"] != "SignatureNonceUsed" {
		t.Errorf("replay on the second replica: %d %v", status, out)
	}
}

func TestRateLimitIsSharedAcrossReplicas(t *testing.T) {
	a, b := twoReplicas(t, func(c *Config) {
		c.RateLimit.User = ratelimit.Limit{QPS: 1, Burst: 2}
	})
	a.do(t, a.client, "ListBuckets", nil)
	a.do(t, a.client, "ListBuckets", nil)
	if err := a.doErr(t, a.client, "ListBuckets", nil); !openapi.IsCode(err, "Throttling") {
		t.Fatalf("third call on the first replica = %v", err)
	}
	if err := b.doErr(t, b.client, "ListBuckets", nil); !openapi.IsCode(err, "Throttling") {
		t.Errorf("the second replica must see the exhausted bucket: %v", err)
	}
}
