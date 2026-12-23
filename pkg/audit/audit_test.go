package audit

import (
	"context"
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

const testDDL = `CREATE TABLE IF NOT EXISTS test_operation_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	tenant_id INTEGER NOT NULL DEFAULT 0,
	access_key_id TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL DEFAULT '',
	action TEXT NOT NULL,
	request_id TEXT NOT NULL DEFAULT '',
	client_ip TEXT NOT NULL DEFAULT '',
	status INTEGER NOT NULL DEFAULT 0,
	code TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	params TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
)`

func newSink(t *testing.T) *SQLSink {
	t.Helper()
	d, err := db.Open(db.Config{Path: filepath.Join(t.TempDir(), "audit.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if _, err := d.ExecContext(context.Background(), testDDL); err != nil {
		t.Fatal(err)
	}
	return NewSQLSink(d, "test_")
}

func TestSummarizeParams(t *testing.T) {
	params := url.Values{
		// protocol parameters: never logged
		"Action": {"ListJobs"}, "AccessKeyId": {"ak"}, "Signature": {"sig"}, "SignatureNonce": {"n"},
		"Timestamp": {"ts"}, "Version": {"v"}, "TenantId": {"1001"},
		// ordinary parameters
		"PageNo": {"1"}, "Input.Bucket": {"media"},
		// credentials: masked by name
		"SecretKey": {"top-secret"}, "AccessKeySecret": {"x"}, "PlayAuth": {"y"},
		"UploadURLs.1.SourceURL":              {"https://store.example/path?sig=private"},
		"Functions.1.functionArgs.1.argValue": {"private"},
		"OriginAddress":                       {"private"}, "ObjectPath": {"private"},
		"UserData": {"private"}, "NotifyConfig": {"private"},
		"Description": {"https://store.example/media?sig=private"},
		"Nested":      {`{"signature":"private"}`},
		// credentials inside a JSON blob: masked by content
		"Outputs.1.Encryption": {`{"Type":"AES128","Key":"abc"}`},
		"Name":                 {strings.Repeat("x", 500)},
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(SummarizeParams(params)), &got); err != nil {
		t.Fatalf("summary is not JSON: %v", err)
	}
	for _, k := range []string{"Action", "AccessKeyId", "Signature", "SignatureNonce", "Timestamp", "Version", "TenantId"} {
		if _, ok := got[k]; ok {
			t.Errorf("protocol parameter %s must not be logged", k)
		}
	}
	if got["PageNo"] != "1" || got["Input.Bucket"] != "media" {
		t.Errorf("ordinary parameters = %v", got)
	}
	for _, k := range []string{"SecretKey", "AccessKeySecret", "PlayAuth", "Outputs.1.Encryption",
		"UploadURLs.1.SourceURL", "Functions.1.functionArgs.1.argValue", "OriginAddress", "ObjectPath", "UserData", "NotifyConfig", "Description", "Nested"} {
		if got[k] != "***" {
			t.Errorf("%s = %q, want ***", k, got[k])
		}
	}
	if raw := SummarizeParams(params); strings.Contains(raw, "top-secret") || strings.Contains(raw, "abc") {
		t.Errorf("a credential leaked into the summary: %s", raw)
	}
	if len(got["Name"]) != maxParamValue+3 {
		t.Errorf("long value not cut: %d characters", len(got["Name"]))
	}
}

func TestSinkQueryAndRetention(t *testing.T) {
	ctx := context.Background()
	sink := newSink(t)
	base := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	entries := []Entry{
		{TenantID: 1001, AccessKeyID: "ak1", Role: "user", Action: "SubmitJobs", RequestID: "r1", ClientIP: "10.0.0.1", Status: 200, DurationMs: 12, Params: `{"Input.Bucket":"media"}`, CreatedAt: base},
		{TenantID: 1001, AccessKeyID: "ak1", Role: "user", Action: "QueryJob", RequestID: "r2", ClientIP: "10.0.0.1", Status: 404, Code: "InvalidJobId.NotFound", DurationMs: 3, CreatedAt: base.Add(time.Minute)},
		{TenantID: 1001, AccessKeyID: "ak1", Role: "user", Action: "ListJobs", RequestID: "r3", ClientIP: "10.0.0.1", Status: 200, DurationMs: 5, CreatedAt: base.Add(2 * time.Minute)},
		{TenantID: 1002, AccessKeyID: "ak2", Role: "user", Action: "ListJobs", RequestID: "r4", ClientIP: "10.0.0.2", Status: 200, DurationMs: 4, CreatedAt: base.Add(3 * time.Minute)},
	}
	if err := sink.Write(ctx, entries); err != nil {
		t.Fatal(err)
	}
	if err := sink.Write(ctx, nil); err != nil {
		t.Fatalf("writing nothing must be a no-op: %v", err)
	}

	got, total, err := sink.Query(ctx, Filter{TenantID: 1001})
	if err != nil || total != 3 || len(got) != 3 {
		t.Fatalf("tenant 1001: %d/%d %v", len(got), total, err)
	}
	if got[0].RequestID != "r3" {
		t.Errorf("newest first: %s", got[0].RequestID)
	}
	if got, total, err := sink.Query(ctx, Filter{TenantID: 1001, Succeeded: true}); err != nil || total != 2 || len(got) != 2 || got[0].Code != "" || got[1].Code != "" {
		t.Fatalf("success filter: %v %v", got, err)
	}
	if got, total, _ := sink.Query(ctx, Filter{TenantID: 1001, Failed: true}); total != 1 || len(got) != 1 || got[0].Code != "InvalidJobId.NotFound" {
		t.Errorf("failed filter: %+v", got)
	}
	if _, total, _ := sink.Query(ctx, Filter{}); total != 4 {
		t.Errorf("all tenants: %d", total)
	}
	if got, total, _ := sink.Query(ctx, Filter{TenantID: 1002, Action: "ListJobs"}); total != 1 || len(got) != 1 {
		t.Errorf("action filter: %+v", got)
	}
	if got, _, _ := sink.Query(ctx, Filter{TenantID: 1001, PageSize: 2}); len(got) != 2 {
		t.Errorf("page size: %d", len(got))
	}
	if got, _, _ := sink.Query(ctx, Filter{TenantID: 1001, Start: base.Add(time.Minute)}); len(got) != 2 {
		t.Errorf("start filter: %d", len(got))
	}
	if got, _, _ := sink.Query(ctx, Filter{TenantID: 1001, End: base.Add(time.Minute)}); len(got) != 2 {
		t.Errorf("end filter: %d", len(got))
	}
	// Times are serialized as yyyy-MM-ddTHH:mm:ssZ.
	raw, _ := json.Marshal(got[0])
	if !strings.Contains(string(raw), `"CreateTime":"`+base.Add(2*time.Minute).Format("2006-01-02T15:04:05")+`Z"`) {
		t.Errorf("CreateTime = %s", raw)
	}

	// Retention.
	n, err := sink.DeleteBefore(ctx, base.Add(90*time.Second))
	if err != nil || n != 2 {
		t.Fatalf("DeleteBefore = %d, %v; want 2", n, err)
	}
	if _, total, _ := sink.Query(ctx, Filter{}); total != 2 {
		t.Errorf("after retention: %d", total)
	}
}

func TestLogger(t *testing.T) {
	ctx := context.Background()
	sink := newSink(t)
	rec := func(id string) openapi.AuditRecord {
		return openapi.AuditRecord{
			Time: time.Now(), RequestID: id, Action: "ListJobs", TenantID: 1001, AccessKeyID: "ak",
			Role: openapi.RoleUser, ClientIP: "127.0.0.1", Status: 200, Duration: 1500 * time.Millisecond,
			Params: url.Values{"PageNo": {"1"}},
		}
	}

	// A full buffer drops entries instead of blocking the caller.
	l := NewLogger(sink, 2, time.Hour, 10, nil)
	for i := 0; i < 3; i++ {
		l.Record(rec("r" + string(rune('0'+i))))
	}
	if l.Dropped() != 1 {
		t.Errorf("dropped = %d, want 1", l.Dropped())
	}

	// Run writes in batches and drains what is left when the context ends.
	l2 := NewLogger(sink, 16, time.Millisecond, 2, nil)
	runCtx, cancel := context.WithCancel(ctx)
	l2.Start(runCtx)
	for i := 0; i < 5; i++ {
		l2.Record(rec("x"))
	}
	cancel()
	l2.Wait()
	got, total, err := sink.Query(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(got) != 5 {
		t.Fatalf("after Run drained: %d entries, want 5", total)
	}
	if got[0].DurationMs != 1500 || got[0].Params != `{"PageNo":"1"}` || got[0].Action != "ListJobs" {
		t.Errorf("entry = %+v", got[0])
	}
}
