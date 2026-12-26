package vod

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/identity"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// clientForKeys builds a signed API client for an account from the key pair
// a CreateUser response carried.
func clientForKeys(e *vodEnv, ak, sk string) *openapi.Client {
	return openapi.NewClient(e.baseURL, ak, sk, APIVersion)
}

// TestEdgeMigrationUpgradesExistingUsage applies migration 0007 on top of a
// database that still has the schema of 0006: existing hourly usage rows must
// survive the table rebuild as the legacy node, and the new acknowledgement
// table must take one row per task and node.
func TestEdgeMigrationUpgradesExistingUsage(t *testing.T) {
	ctx := context.Background()
	// The migration scripts in a mutable file system, laid out like the
	// embedded FS so db.Migrate can apply them in name order.
	scripts := map[string]*fstest.MapFile{}
	add := func(name string) {
		t.Helper()
		body, err := fs.ReadFile(migrationFS, "migrations/"+name)
		if err != nil {
			t.Fatal(err)
		}
		scripts["migrations/"+name] = &fstest.MapFile{Data: body}
	}
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".sql") && !strings.HasPrefix(name, "0007_") {
			add(name)
		}
	}
	d, err := db.Open(db.Config{Path: filepath.Join(t.TempDir(), "vod.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := db.Migrate(ctx, d, fstest.MapFS(scripts), "migrations"); err != nil {
		t.Fatal(err)
	}

	// Data as the one node era wrote it.
	if _, err := d.Exec(`INSERT INTO vod_domain_usage(domain_name,hour_ts,traffic_bytes,hit_bytes,requests)
		VALUES('play-1.example', 1700000000, 100, 40, 2)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO vod_edge_tasks(refresh_task_id,task_type,domain_name,object_path,acked,created_at)
		VALUES('t1','Refresh','play-1.example','/a.ts',0,?)`, db.Now()); err != nil {
		t.Fatal(err)
	}

	// The upgrade: 0007 arrives while data is already there.
	add("0007_vod_edge_nodes.sql")
	if err := db.Migrate(ctx, d, fstest.MapFS(scripts), "migrations"); err != nil {
		t.Fatal(err)
	}

	var node string
	var traffic int64
	if err := d.QueryRow(`SELECT node_id, traffic_bytes FROM vod_domain_usage WHERE domain_name = 'play-1.example'`).
		Scan(&node, &traffic); err != nil {
		t.Fatal(err)
	}
	if node != "" || traffic != 100 {
		t.Fatalf("usage row after the upgrade: node %q traffic %d, want legacy node 100", node, traffic)
	}

	insert := `INSERT OR IGNORE INTO vod_edge_task_acks(edge_task_id,node_id,acked_at) VALUES(1, ?, ?)`
	if _, err := d.Exec(insert, "node-a", db.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(insert, "node-a", db.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(insert, "node-b", db.Now()); err != nil {
		t.Fatal(err)
	}
	var acks int
	if err := d.QueryRow(`SELECT COUNT(1) FROM vod_edge_task_acks WHERE edge_task_id = 1`).Scan(&acks); err != nil {
		t.Fatal(err)
	}
	if acks != 2 {
		t.Fatalf("ack rows for task 1 = %d, want 2 (one per node)", acks)
	}
}

// The internal sync API is signed with the shared token of the default
// configuration (see vod_test.go for the same constant inlined there).
const edgeInternalToken = "openvaas-internal-token"

// edgeRequest performs one internal edge sync call. node is the optional
// X-OpenVaaS-Node header value; body is JSON encoded when non-nil. The raw
// body comes back too, so a test can assert an empty 304 body.
func edgeRequest(t *testing.T, e *vodEnv, method, path string, body any, node string) (int, map[string]any, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.baseURL+path, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Internal-Token", edgeInternalToken)
	if node != "" {
		req.Header.Set(edgeNodeHeader, node)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out, raw
}

// edgeTaskIDs lists the task ids of an edge tasks response.
func edgeTaskIDs(t *testing.T, body map[string]any) []int64 {
	t.Helper()
	var out []int64
	for _, raw := range arr(body["Tasks"]) {
		out = append(out, int64(obj(raw)["Id"].(float64)))
	}
	return out
}

func assertEdgeTasks(t *testing.T, got, want []int64, what string) {
	t.Helper()
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if len(got) != len(want) {
		t.Fatalf("%s: task ids %v, want %v", what, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: task ids %v, want %v", what, got, want)
		}
	}
}

func ackEdgeTasks(t *testing.T, e *vodEnv, node string, ids []int64) {
	t.Helper()
	status, _, _ := edgeRequest(t, e, "POST", "/internal/edge/tasks/ack", map[string]any{"Ids": ids}, node)
	if status != http.StatusOK {
		t.Fatalf("ack as %q: http %d", node, status)
	}
}

// TestEdgeNodeTaskDelivery walks the multi node contract: every node receives
// and acknowledges the same task independently, a node registered after work
// exists starts with an empty backlog, and a known node receives whatever was
// created after its last poll.
func TestEdgeNodeTaskDelivery(t *testing.T) {
	e := newTestVOD(t)
	poll := func(node string) []int64 {
		t.Helper()
		status, body, _ := edgeRequest(t, e, "GET", "/internal/edge/tasks?since=0&limit=10", nil, node)
		if status != http.StatusOK {
			t.Fatalf("poll as %q: http %d body %v", node, status, body)
		}
		return edgeTaskIDs(t, body)
	}

	// The first poll of each node registers it: both start empty even though
	// work already exists — history is not replayed to a new node.
	e.do(t, e.client, "RefreshVodObjectCaches", map[string]any{"ObjectPath": "/video/x/a.ts"})
	assertEdgeTasks(t, poll("node-a"), nil, "node-a first poll")
	assertEdgeTasks(t, poll("node-b"), nil, "node-b first poll")

	// Work created after the registration reaches every known node, and one
	// node's acknowledgement never hides a task from the other.
	e.do(t, e.client, "RefreshVodObjectCaches", map[string]any{"ObjectPath": "/video/x/b.ts"})
	first := poll("node-a")
	if len(first) != 1 {
		t.Fatalf("node-a poll: %v", first)
	}
	assertEdgeTasks(t, poll("node-b"), first, "node-b sees the same task")
	ackEdgeTasks(t, e, "node-a", first)
	assertEdgeTasks(t, poll("node-a"), nil, "node-a after its ack")
	seenByB := poll("node-b")
	assertEdgeTasks(t, seenByB, first, "node-b unaffected by node-a's ack")

	// The refresh task became Success once acknowledged.
	tasks := arr(e.do(t, e.client, "DescribeVodRefreshTasks", nil)["RefreshTaskList"])
	if len(tasks) != 2 || obj(tasks[0])["Status"] != "success" {
		t.Fatalf("refresh tasks after node acks: %v", tasks)
	}

	// A node registered after everything happened receives nothing old, while
	// node-a — which never acknowledged the preload — is offered it now.
	e.do(t, e.client, "PreloadVodObjectCaches", map[string]any{"ObjectPath": "/video/x/c.ts"})
	assertEdgeTasks(t, poll("node-c"), nil, "new node first poll")
	behind := poll("node-a")
	if len(behind) != 1 {
		t.Fatalf("node-a behind poll: %v", behind)
	}

	// Work created afterwards reaches the known nodes: node-c receives only
	// the new task, node-a catches up on both, and node-b still sees the
	// tasks even though node-a has acknowledged them.
	e.do(t, e.client, "RefreshVodObjectCaches", map[string]any{"ObjectPath": "/video/x/d.ts"})
	missed := poll("node-c")
	if len(missed) != 1 {
		t.Fatalf("node-c missed task poll: %v", missed)
	}
	both := poll("node-a")
	assertEdgeTasks(t, both, append(behind, missed...), "node-a catching up")
	ackEdgeTasks(t, e, "node-a", both)
	rest := poll("node-b")
	assertEdgeTasks(t, rest, append(seenByB, both...), "node-b still sees the tasks")
	ackEdgeTasks(t, e, "node-b", rest)
	ackEdgeTasks(t, e, "node-c", missed)

	// A caller without the node header keeps the legacy global flag: the
	// nodes' acknowledgements never set it, so the legacy poll still lists
	// every task.
	legacy := poll("")
	if len(legacy) != 4 {
		t.Fatalf("legacy poll after node acks: %v", legacy)
	}
	ackEdgeTasks(t, e, "", legacy[:1])
	if legacy = poll(""); len(legacy) != 3 {
		t.Fatalf("legacy poll after legacy ack: %v", legacy)
	}
}

// TestEdgeDeleteDomainRemovesAcks checks that a deleted domain takes its per
// node acknowledgements with it, while the node itself stays known: the next
// task must reach it without a replay of history.
func TestEdgeDeleteDomainRemovesAcks(t *testing.T) {
	e := newTestVOD(t)
	ctx := context.Background()
	// Register the node before any task exists, so the acknowledgement rows
	// below are all attributable to real tasks.
	status, empty, _ := edgeRequest(t, e, "GET", "/internal/edge/tasks?since=0&limit=10", nil, "node-a")
	if status != http.StatusOK || len(edgeTaskIDs(t, empty)) != 0 {
		t.Fatalf("node-a registration poll: http %d body %v", status, empty)
	}
	host := "purge.me.example"
	e.do(t, e.client, "AddVodDomain", map[string]any{"DomainName": host, "OriginAddress": ""})
	e.do(t, e.client, "RefreshVodObjectCaches", map[string]any{"ObjectPath": "https://" + host + "/a.ts"})

	status, first, _ := edgeRequest(t, e, "GET", "/internal/edge/tasks?since=0&limit=10", nil, "node-a")
	if status != http.StatusOK || len(edgeTaskIDs(t, first)) != 1 {
		t.Fatalf("node-a poll: http %d body %v", status, first)
	}
	ackEdgeTasks(t, e, "node-a", edgeTaskIDs(t, first))

	var acks int
	if err := e.srv.store.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM vod_edge_task_acks WHERE node_id = 'node-a'`).Scan(&acks); err != nil {
		t.Fatal(err)
	}
	if acks < 2 { // the registration marker plus the task acknowledgement
		t.Fatalf("node-a has %d ack rows, want at least 2", acks)
	}

	e.do(t, e.client, "DeleteVodDomain", map[string]any{"DomainName": host})
	if err := e.srv.store.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM vod_edge_task_acks WHERE node_id = 'node-a'`).Scan(&acks); err != nil {
		t.Fatal(err)
	}
	if acks != 1 { // only the marker survives
		t.Fatalf("node-a has %d ack rows after the domain was deleted, want 1", acks)
	}

	// The node is still known: a task on another domain reaches it, without
	// the replay a freshly registered node would get.
	e.do(t, e.client, "RefreshVodObjectCaches", map[string]any{"ObjectPath": "/video/x/z.ts"})
	status, next, _ := edgeRequest(t, e, "GET", "/internal/edge/tasks?since=0&limit=10", nil, "node-a")
	if status != http.StatusOK || len(edgeTaskIDs(t, next)) != 1 {
		t.Fatalf("node-a poll after domain deletion: http %d body %v", status, next)
	}
}

// TestEdgeInvalidNodeHeader checks the validation of the node identity: bad
// values are rejected with 400 on every internal edge route, before anything
// touches the per node tables.
func TestEdgeInvalidNodeHeader(t *testing.T) {
	e := newTestVOD(t)
	bad := []string{"bad node!", "node+1", "node/1", "node:1"}
	long := make([]byte, 65)
	for i := range long {
		long[i] = 'a'
	}
	bad = append(bad, string(long))
	for _, node := range bad {
		if status, _, _ := edgeRequest(t, e, "GET", "/internal/edge/domains", nil, node); status != http.StatusBadRequest {
			t.Errorf("domains with node %q: http %d, want 400", node, status)
		}
		if status, _, _ := edgeRequest(t, e, "GET", "/internal/edge/tasks?since=0", nil, node); status != http.StatusBadRequest {
			t.Errorf("tasks with node %q: http %d, want 400", node, status)
		}
		if status, _, _ := edgeRequest(t, e, "POST", "/internal/edge/tasks/ack", map[string]any{"Ids": []int64{1}}, node); status != http.StatusBadRequest {
			t.Errorf("ack with node %q: http %d, want 400", node, status)
		}
		if status, _, _ := edgeRequest(t, e, "POST", "/internal/edge/usage", map[string]any{"Usage": []map[string]any{
			{"DomainName": "play-1001.openvod.local", "HourTs": time.Now().Unix(), "TrafficBytes": 1},
		}}, node); status != http.StatusBadRequest {
			t.Errorf("usage with node %q: http %d, want 400", node, status)
		}
	}
	// A NodeId inside a usage record is held to the same rule.
	if status, _, _ := edgeRequest(t, e, "POST", "/internal/edge/usage", map[string]any{"Usage": []map[string]any{
		{"DomainName": "play-1001.openvod.local", "HourTs": time.Now().Unix(), "TrafficBytes": 1, "NodeId": "bad id"},
	}}, ""); status != http.StatusBadRequest {
		t.Errorf("usage with bad record NodeId: http %d, want 400", status)
	}
	// After all the rejected calls, a valid node behaves like a new node.
	status, body, _ := edgeRequest(t, e, "GET", "/internal/edge/tasks?since=0", nil, "node-ok")
	if status != http.StatusOK || len(edgeTaskIDs(t, body)) != 0 {
		t.Fatalf("valid node after rejected calls: http %d body %v", status, body)
	}
}

// TestEdgeUsagePerNode checks that counters of different nodes accumulate
// instead of overwriting each other, that a node overwrites only its own
// absolute counters, and that reports without a NodeId (older nodes) keep
// working.
func TestEdgeUsagePerNode(t *testing.T) {
	e := newTestVOD(t)
	ctx := context.Background()
	domain := "play-1001.openvod.local"
	hour := time.Now().UTC().Truncate(time.Hour)
	report := func(node string, traffic, hit, requests int64) {
		t.Helper()
		record := map[string]any{
			"DomainName": domain, "HourTs": hour.Unix(),
			"TrafficBytes": traffic, "HitBytes": hit, "Requests": requests,
		}
		if status, _, _ := edgeRequest(t, e, "POST", "/internal/edge/usage", map[string]any{"Usage": []any{record}}, node); status != http.StatusOK {
			t.Fatalf("usage report as %q: http %d", node, status)
		}
	}

	report("node-a", 1000, 800, 5)
	// Absolute counters: node-a's second report replaces its own row only.
	report("node-a", 2000, 1000, 8)
	report("node-b", 500, 0, 2)
	report("", 100, 50, 1) // legacy report without a node identity

	rows := map[string]int64{}
	nodeRows, err := e.srv.store.db.QueryContext(ctx,
		`SELECT node_id, traffic_bytes FROM vod_domain_usage WHERE domain_name = ? AND hour_ts = ?`, domain, hour.Unix())
	if err != nil {
		t.Fatal(err)
	}
	for nodeRows.Next() {
		var node string
		var traffic int64
		if err := nodeRows.Scan(&node, &traffic); err != nil {
			t.Fatal(err)
		}
		rows[node] = traffic
	}
	nodeRows.Close()
	if err := nodeRows.Err(); err != nil {
		t.Fatal(err)
	}
	if rows["node-a"] != 2000 || rows["node-b"] != 500 || rows[""] != 100 || len(rows) != 3 {
		t.Fatalf("per node rows = %v, want node-a:2000 node-b:500 legacy:100", rows)
	}

	// The API sums the nodes per hour and keeps the DTO unchanged.
	usage := arr(e.do(t, e.client, "DescribeVodDomainUsageData", map[string]any{
		"DomainName": domain, "StartTime": hour.Add(-time.Hour), "EndTime": hour.Add(time.Hour),
	})["DomainUsageDataList"])
	if len(usage) != 1 {
		t.Fatalf("usage samples: %v", usage)
	}
	sample := obj(usage[0])
	if sample["Flow"].(float64) != 2600 || sample["HitBytes"].(float64) != 1050 || sample["Count"].(float64) != 11 {
		t.Fatalf("summed usage: %v", sample)
	}
	if rate := sample["HitRate"].(float64); rate != 1050.0/2600.0 {
		t.Fatalf("hit rate %v, want %v", rate, 1050.0/2600.0)
	}
	if got, err := e.srv.store.ListDomainUsage(ctx, 1001, domain, hour.Add(-time.Hour), hour.Add(time.Hour)); err != nil || len(got) != 1 ||
		got[0].TrafficBytes != 2600 || got[0].HitBytes != 1050 || got[0].Requests != 11 {
		t.Fatalf("store level summing: %+v %v", got, err)
	}

	// The daily tenant metering still sums every row of the day.
	if err := e.srv.store.RollUpCDNUsage(ctx); err != nil {
		t.Fatal(err)
	}
	daily, err := e.srv.store.ListUsage(ctx, 1001, hour, hour.Add(24*time.Hour))
	if err != nil || len(daily) != 1 {
		t.Fatalf("daily usage after rollup: %+v %v", daily, err)
	}
	if daily[0].CDNTrafficBytes != 2600 || daily[0].CDNRequests != 11 {
		t.Fatalf("rolled up CDN counters: %+v", daily[0])
	}
}

// TestEdgeDomainsVersionAnd304 walks the configuration version contract: a
// node that sends its version back gets an empty 304 while nothing changed,
// and a full body (new version) after every input of the configuration
// changes. A caller without the node header always gets the full body.
func TestEdgeDomainsVersionAnd304(t *testing.T) {
	e := newTestVOD(t)
	poll := func(version string) (int, map[string]any, []byte) {
		t.Helper()
		path := "/internal/edge/domains"
		if version != "" {
			path += "?version=" + version
		}
		return edgeRequest(t, e, "GET", path, nil, "node-a")
	}
	// versionOf formats the Version field of a 200 body as the ?version=
	// string the next poll sends back.
	versionOf := func(status int, body map[string]any) string {
		t.Helper()
		if status != http.StatusOK {
			t.Fatalf("domains poll: http %d body %v", status, body)
		}
		v, ok := body["Version"].(float64)
		if !ok || v == 0 {
			t.Fatalf("domains poll without a version: %v", body)
		}
		return strconv.FormatInt(int64(v), 10)
	}
	// pollVersion polls as node-a and returns the version of the answer.
	pollVersion := func(version string) string {
		status, body, _ := poll(version)
		return versionOf(status, body)
	}

	v1 := pollVersion("")
	status, body, raw := poll(v1)
	if status != http.StatusNotModified || len(raw) != 0 {
		t.Fatalf("unchanged version: http %d body %q", status, raw)
	}
	// Without the node header the same request still gets the full body.
	if status, _, _ := edgeRequest(t, e, "GET", "/internal/edge/domains?version="+v1, nil, ""); status != http.StatusOK {
		t.Fatalf("legacy caller with version: http %d", status)
	}
	// Garbage versions never produce a 304.
	if status, _, _ := poll("not-a-number"); status != http.StatusOK {
		t.Fatalf("garbage version: http %d", status)
	}

	// A new domain changes the configuration.
	e.do(t, e.client, "AddVodDomain", map[string]any{"DomainName": "version.one.example"})
	v2 := pollVersion(v1)
	if v2 == v1 {
		t.Fatal("version unchanged after a domain was added")
	}
	if status, _, _ := poll(v2); status != http.StatusNotModified {
		t.Fatalf("poll with fresh version: http %d", status)
	}

	// A configuration function changes it too.
	e.do(t, e.client, "BatchSetVodDomainConfigs", map[string]any{
		"DomainNames": []string{"version.one.example"},
		"Functions": []map[string]any{
			{"functionArgs": []map[string]any{{"argName": "url_auth", "argValue": `{"type":"b","ttl":600}`}}},
		},
	})
	v3 := pollVersion(v2)
	if v3 == v2 {
		t.Fatal("version unchanged after a config change")
	}

	// A second account and its domain change it, and disabling that account
	// changes it once more — with the domain disabled in the new body.
	user := e.do(t, e.root, "CreateUser", map[string]any{"UserName": "edge-status"})
	key := obj(user["AccessKey"])
	second := clientForKeys(e, str(key["AccessKeyId"]), str(key["AccessKeySecret"]))
	e.do(t, second, "AddVodDomain", map[string]any{"DomainName": "status.two.example"})
	v4 := pollVersion(v3)
	e.do(t, e.root, "UpdateUser", map[string]any{"UserId": int64(obj(user["User"])["UserId"].(float64)), "Status": "Disabled"})
	status, body, _ = poll(v4)
	v5 := versionOf(status, body)
	if v5 == v4 {
		t.Fatal("version unchanged after an account was disabled")
	}
	found := false
	for _, raw := range arr(body["Domains"]) {
		d := obj(raw)
		if d["DomainName"] == "status.two.example" {
			found = true
			if d["Status"] != "Disabled" {
				t.Fatalf("disabled account domain: %v", d)
			}
		}
	}
	if !found {
		t.Fatal("disabled account domain missing from the body")
	}
	if status, _, _ := poll(v5); status != http.StatusNotModified {
		t.Fatalf("poll with fresh version after disable: http %d", status)
	}

	// Deleting a domain changes the version as well.
	e.do(t, e.client, "DeleteVodDomain", map[string]any{"DomainName": "version.one.example"})
	v6 := pollVersion(v5)
	if v6 == v5 {
		t.Fatal("version unchanged after a domain was deleted")
	}
}

// TestEdgeDomainsMatchesReference pins the bulk implementation of EdgeDomains
// to the output of the per domain implementation it replaced, for the same
// database: identical bytes, richer data.
func TestEdgeDomainsMatchesReference(t *testing.T) {
	e := newTestVOD(t)
	e.do(t, e.client, "AddVodDomain", map[string]any{"DomainName": "cache.rules.example"})
	e.do(t, e.client, "AddVodDomain", map[string]any{"DomainName": "plain.example"})
	e.do(t, e.client, "BatchSetVodDomainConfigs", map[string]any{
		"DomainNames": []string{"cache.rules.example"},
		"Functions": []map[string]any{
			{"functionArgs": []map[string]any{{"argName": "url_auth", "argValue": `{"type":"b","ttl":600}`}}},
			{"functionArgs": []map[string]any{{"argName": "referer_white_list", "argValue": `{"allow_empty":"true","refer_list":["*.example.com"]}`}}},
			{"functionArgs": []map[string]any{{"argName": "referer_black_list", "argValue": `{"refer_list":["bad.example"]}`}}},
			{"functionArgs": []map[string]any{{"argName": "cache_expired", "argValue": `[{"type":"suffix","content":"ts","ttl":60}]`}}},
			{"functionArgs": []map[string]any{{"argName": "ignore_query_string", "argValue": "on"}}},
			{"functionArgs": []map[string]any{{"argName": "cors", "argValue": "on"}}},
			{"functionArgs": []map[string]any{{"argName": "set_resp_header", "argValue": `{"X-Edge-Test":"1","X-Another":"2"}`}}},
		},
	})
	// A second account with a domain of its own, and a deleted account whose
	// domain must vanish from both implementations.
	user := e.do(t, e.root, "CreateUser", map[string]any{"UserName": "edge-ref"})
	key := obj(user["AccessKey"])
	second := clientForKeys(e, str(key["AccessKeyId"]), str(key["AccessKeySecret"]))
	e.do(t, second, "AddVodDomain", map[string]any{"DomainName": "second.example"})
	orphan := e.do(t, e.root, "CreateUser", map[string]any{"UserName": "edge-orphan"})
	okey := obj(orphan["AccessKey"])
	orphanClient := clientForKeys(e, str(okey["AccessKeyId"]), str(okey["AccessKeySecret"]))
	e.do(t, orphanClient, "AddVodDomain", map[string]any{"DomainName": "orphan.example"})
	e.do(t, e.root, "DeleteUser", map[string]any{"UserId": int64(obj(orphan["User"])["UserId"].(float64))})

	ctx := context.Background()
	got, version, err := e.srv.svc.EdgeDomains(ctx, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	want := referenceEdgeDomains(t, ctx, e.srv.svc)
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("EdgeDomains differs from the reference implementation:\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
	// The deleted account's domain is skipped by both.
	for _, d := range got {
		if d.DomainName == "orphan.example" {
			t.Fatalf("deleted account domain delivered: %+v", d)
		}
	}
	if len(got) != 5 {
		t.Fatalf("delivered %d domains, want 5: %s", len(got), gotJSON)
	}

	// The version is stable for unchanged data and refuses a stale one.
	again, version2, err := e.srv.svc.EdgeDomains(ctx, 0, false)
	if err != nil || version2 != version {
		t.Fatalf("version not stable: %d vs %d (%v)", version2, version, err)
	}
	if _, _, err := e.srv.svc.EdgeDomains(ctx, version, true); !errors.Is(err, errEdgeNotModified) {
		t.Fatalf("matching version: want errEdgeNotModified, got %v", err)
	}
	body, v, err := e.srv.svc.EdgeDomains(ctx, version-1, true)
	if err != nil || v != version {
		t.Fatalf("stale version did not return the body: %v", err)
	}
	bodyJSON, _ := json.Marshal(body)
	againJSON, _ := json.Marshal(again)
	if !bytes.Equal(bodyJSON, againJSON) {
		t.Fatal("stale version returned a different body")
	}
}

// referenceEdgeDomains is the one node implementation of EdgeDomains: three
// queries per domain, in domain order. The equivalence test compares the
// bulk implementation against it byte for byte.
func referenceEdgeDomains(t *testing.T, ctx context.Context, s *Service) []EdgeDomain {
	t.Helper()
	domains, err := s.store.ListAllDomains(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]EdgeDomain, 0, len(domains))
	for i := range domains {
		d := &domains[i]
		ed := EdgeDomain{
			DomainName: d.DomainName, TenantID: d.TenantID, Status: d.Status, OriginType: d.SourceType,
			OriginAddress: d.OriginAddress, CacheExpired: []edgeCacheRule{}, ResponseHeaders: map[string]string{},
			URLAuth: edgeURLAuth{Type: AuthTypeA},
		}
		account, err := s.ident.GetTenant(ctx, d.TenantID)
		if openapi.IsCode(err, "EntityNotExists.User") {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if account.Status != identity.StatusActive || account.Role != identity.RoleUser {
			ed.Status = "Disabled"
		}
		st, err := s.store.GetSettings(ctx, d.TenantID)
		if err != nil {
			t.Fatal(err)
		}
		ed.Bucket, ed.Store = st.Bucket, st.Store
		configs, err := s.store.ListDomainConfigs(ctx, d.TenantID, d.DomainName)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range configs {
			switch c.FunctionName {
			case FnCacheExpired:
				var rules []edgeCacheRule
				if json.Unmarshal([]byte(c.Config), &rules) == nil {
					ed.CacheExpired = rules
				}
			case FnURLAuth:
				ed.URLAuth, err = decodeURLAuth(c.Config, st.PlayKey)
				if err != nil {
					t.Fatal(err)
				}
			case FnRefererWhiteList:
				var v struct {
					AllowEmpty any      `json:"allow_empty"`
					ReferList  []string `json:"refer_list"`
				}
				if json.Unmarshal([]byte(c.Config), &v) == nil {
					ed.Referer.WhiteList, ed.Referer.AllowEmpty = v.ReferList, truthy(v.AllowEmpty)
				}
			case FnRefererBlackList:
				var v struct {
					ReferList []string `json:"refer_list"`
				}
				if json.Unmarshal([]byte(c.Config), &v) == nil {
					ed.Referer.BlackList = v.ReferList
				}
			case FnIgnoreQueryString:
				ed.IgnoreQueryString = c.Config == "on"
			case FnCORS:
				ed.CORS = c.Config == "on"
			case FnSetResponseHeader:
				var m map[string]string
				if json.Unmarshal([]byte(c.Config), &m) == nil {
					for k, v := range m {
						ed.ResponseHeaders[k] = v
					}
				}
			}
		}
		out = append(out, ed)
	}
	return out
}
