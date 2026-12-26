// Package deploy_test loads the container configurations shipped in
// deploy/config into the service configuration types. yaml.Unmarshal ignores
// unknown keys, so a typo in the files ("identiy:", "databse:") would
// silently fall back to defaults; decoding with KnownFields turns that into a
// test failure.
package deploy_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/internal/vod"
	"github.com/grootgordon/OpenVaaS/pkg/config"
	"gopkg.in/yaml.v3"
)

func loadStrict(t *testing.T, name string, dst any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("config", name))
	if err != nil {
		t.Fatal(err)
	}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(config.ExpandEnv(string(raw)))))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func TestContainerConfigs(t *testing.T) {
	t.Setenv("OPENVAAS_S3_ENDPOINT", "minio:9000")
	t.Setenv("OPENVAAS_S3_ACCESS_KEY", "minioadmin")
	t.Setenv("OPENVAAS_S3_SECRET_KEY", "minioadmin")
	t.Setenv("OPENVAAS_MASTER_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("OPENVAAS_ROOT_SK", "root-secret")
	t.Setenv("OPENMPS_SERVICE_SK", "service-secret")
	t.Setenv("OPENVAAS_INTERNAL_TOKEN", "internal")
	t.Setenv("OPENMPS_CALLBACK_SECRET", "callback")

	// Default: SQLite files, the shared identity file in its own directory.
	var mc mps.Config
	loadStrict(t, "mps.yaml", &mc)
	if mc.Database.Driver != "sqlite" || mc.Database.Path != "/var/lib/openvaas/mps.db" || mc.Database.DSN != "" {
		t.Errorf("mps database = %+v", mc.Database)
	}
	if mc.Identity.Database.Path != "/var/lib/openvaas/identity/identity.db" || mc.Identity.Database.Driver != "sqlite" {
		t.Errorf("mps identity database = %+v", mc.Identity.Database)
	}
	if mc.Storage.Stores["s3"].Endpoint != "minio:9000" || mc.Storage.Default != "s3" {
		t.Errorf("mps storage = %+v", mc.Storage)
	}
	if mc.Worker.Enabled {
		t.Error("the mps container must not run the worker: mps-worker does")
	}
	if mc.Dispatch.Mode != "db" || !mc.Dispatch.Redis.IsZero() {
		t.Errorf("mps dispatch default = %+v", mc.Dispatch)
	}
	if got := mc.Roles; len(got) != 5 {
		t.Errorf("mps roles = %v", got)
	}
	if mc.Worker.Capability.LabelEnv == "" || mc.Worker.Capability.DefaultClass != "default" {
		t.Errorf("mps worker capability = %+v", mc.Worker.Capability)
	}
	if !mc.RateLimit.Enabled || mc.RateLimit.User.QPS <= 0 || mc.RateLimit.Service.QPS <= 0 {
		t.Errorf("mps ratelimit = %+v", mc.RateLimit)
	}
	if !mc.Audit.Enabled || mc.Audit.Retention <= 0 {
		t.Errorf("mps audit = %+v", mc.Audit)
	}

	// Queue dispatch is one variable, and the Redis address is injected.
	t.Setenv("OPENVAAS_DISPATCH_MODE", "queue")
	t.Setenv("OPENVAAS_REDIS_ADDR", "redis:6379")
	var mcq mps.Config
	loadStrict(t, "mps.yaml", &mcq)
	if mcq.Dispatch.Mode != "queue" || mcq.Dispatch.Redis.Addr != "redis:6379" || mcq.Dispatch.QueuePrefix == "" {
		t.Errorf("mps dispatch on queue = %+v", mcq.Dispatch)
	}
	t.Setenv("OPENVAAS_DISPATCH_MODE", "db")
	t.Setenv("OPENVAAS_REDIS_ADDR", "")

	var vc vod.Config
	loadStrict(t, "vod.yaml", &vc)
	if vc.Database.Driver != "sqlite" || vc.Identity.Database.Path != mc.Identity.Database.Path {
		t.Errorf("vod database = %+v, identity = %+v", vc.Database, vc.Identity.Database)
	}
	if vc.MPS.Endpoint == "" || vc.MPS.CallbackURL == "" {
		t.Errorf("vod mps client = %+v", vc.MPS)
	}

	// The switch: one variable moves every database, identity included, to
	// the MySQL container.
	t.Setenv("OPENVAAS_DB_DRIVER", "mysql")
	t.Setenv("OPENVAAS_MYSQL_DSN", "root:pw@tcp(mysql:3306)/openvaas")
	var mc2 mps.Config
	loadStrict(t, "mps.yaml", &mc2)
	t.Setenv("OPENVOD_REDIS_ADDR", "redis:6379")
	var vc2 vod.Config
	loadStrict(t, "vod.yaml", &vc2)
	if vc2.Security.Redis.Addr != "redis:6379" {
		t.Error("missing shared VOD Redis endpoint")
	}
	const dsn = "root:pw@tcp(mysql:3306)/openvaas"
	if mc2.Database.Driver != "mysql" || mc2.Database.DSN != dsn || mc2.Identity.Database.DSN != dsn {
		t.Errorf("mps on mysql: database = %+v, identity = %+v", mc2.Database, mc2.Identity.Database)
	}
	if vc2.Database.Driver != "mysql" || vc2.Database.DSN != dsn || vc2.Identity.Database.DSN != dsn {
		t.Errorf("vod on mysql: database = %+v, identity = %+v", vc2.Database, vc2.Identity.Database)
	}
}

func TestProductionBootstrap(t *testing.T) {
	// Start with the same development defaults as the service binaries.
	for _, enabled := range []bool{false, true} {
		t.Setenv("OPENVAAS_DEMO_ENABLED", "")
		if enabled {
			t.Setenv("OPENVAAS_DEMO_ENABLED", "true")
		}
		t.Setenv("OPENVAAS_DEMO_AK", "temporary-test")
		t.Setenv("OPENVAAS_DEMO_SK", "private-test-value")
		mc, vc := mps.DefaultConfig(t.TempDir()), vod.DefaultConfig(t.TempDir())
		loadStrict(t, "mps.yaml", &mc)
		loadStrict(t, "vod.yaml", &vc)
		m, v := mc.Bootstrap.DemoTenant, vc.Bootstrap.DemoTenant
		if m.Enabled != enabled || v.Enabled != enabled || m.AccessKeyID != "temporary-test" || m.AccessKeySecret != "private-test-value" || m.AccessKeyID != v.AccessKeyID || m.AccessKeySecret != v.AccessKeySecret {
			t.Fatalf("demo bootstrap settings disagree, enabled=%v", enabled)
		}
		if vc.Upload.AllowPrivateURLs {
			t.Fatal("deployment inherited development private network access")
		}
	}
}

func TestEdgeContainerConfig(t *testing.T) {
	t.Setenv("OPENVAAS_S3_ENDPOINT", "minio:9000")
	t.Setenv("OPENVAAS_S3_ACCESS_KEY", "minioadmin")
	t.Setenv("OPENVAAS_S3_SECRET_KEY", "minioadmin")
	t.Setenv("OPENVAAS_INTERNAL_TOKEN", "internal")

	var ec edge.Config
	loadStrict(t, "edge.yaml", &ec)
	// The image ships OpenResty, so the container runs the openresty
	// engine; embedded stays available as a rollback path.
	if ec.Engine != edge.EngineOpenresty {
		t.Errorf("edge engine = %q, want openresty", ec.Engine)
	}
	if ec.NodeID != "" {
		t.Errorf("edge node_id = %q, want the OPENVAAS_EDGE_NODE_ID default (empty = host name)", ec.NodeID)
	}
	if ec.Server.Listen != ":8080" || ec.Server.Openresty != "" || ec.Server.Workers != 0 || ec.Server.Connections != 65535 {
		t.Errorf("edge server = %+v", ec.Server)
	}
	if ec.Server.Limits.RequestsPerSecond != 0 || ec.Server.Limits.Burst != 0 || ec.Server.Limits.ConnectionsPerIP != 0 {
		t.Errorf("edge limits must be off by default = %+v", ec.Server.Limits)
	}
	if ec.Cache.Dir != "/var/lib/openvaas/cache" || ec.Cache.MaxBytes != 2147483648 ||
		ec.Cache.MaxObjectBytes != 1073741824 || ec.Cache.DefaultTTL != 86400 ||
		ec.Cache.KeysZone != "32m" || ec.Cache.Inactive != 168*time.Hour {
		t.Errorf("edge cache = %+v", ec.Cache)
	}
	if ec.Cache.ServeStale == nil || !*ec.Cache.ServeStale {
		t.Error("edge cache.serve_stale must default to true in the container file")
	}
	if ec.Storage.Default != "s3" || ec.Storage.Stores["s3"].Endpoint != "minio:9000" {
		t.Errorf("edge storage = %+v", ec.Storage)
	}
	if ec.ControlPlane.Endpoint != "http://vod:8080" || ec.ControlPlane.InternalToken != "internal" {
		t.Errorf("edge control plane = %+v", ec.ControlPlane)
	}
	if ec.Log.AccessLog != "" {
		t.Errorf("edge access log = %q, want stdout", ec.Log.AccessLog)
	}

	// The node identity comes from the container environment; compose
	// passes OPENVAAS_EDGE_NODE_ID through with an empty default.
	t.Setenv("OPENVAAS_EDGE_NODE_ID", "edge-1")
	var named edge.Config
	loadStrict(t, "edge.yaml", &named)
	if named.NodeID != "edge-1" {
		t.Errorf("edge node_id = %q, want edge-1 from OPENVAAS_EDGE_NODE_ID", named.NodeID)
	}
}
