// Package testenv provides shared helpers for the integration tests. Its
// only job today is resolving the S3 compatible object store the tests run
// against:
//
//   - default: the local filesystem backend in the test's temp dir;
//   - OPENVAAS_TEST_S3=1: an in-process S3 protocol server (gofakes3);
//   - OPENVAAS_TEST_S3_ENDPOINT=<host:port>: a real S3 compatible server
//     (MinIO, Ceph RGW, a cloud bucket, ...).
//
// The real-endpoint mode exists so the whole suite can be replayed against
// actual object storage (DESIGN-PLATFORM.md 5.3): the S3 protocol fake is
// convenient but proves nothing about a real deployment.
package testenv

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

// Database resolves the database configuration for a test: a fresh MySQL
// schema per call when OPENVAAS_TEST_MYSQL_DSN is set (server level DSN like
// root:pass@tcp(127.0.0.1:3306)/), otherwise a SQLite file at sqlitePath.
// The MySQL schema is dropped when the test ends. scripts/test-mysql.sh sets
// the variable against a locally started server.
func Database(t *testing.T, sqlitePath string) db.Config {
	t.Helper()
	serverDSN := strings.TrimSpace(os.Getenv("OPENVAAS_TEST_MYSQL_DSN"))
	if serverDSN == "" {
		return db.Config{Path: sqlitePath}
	}
	cfg, err := mysql.ParseDSN(serverDSN)
	if err != nil {
		t.Fatalf("parse OPENVAAS_TEST_MYSQL_DSN: %v", err)
	}
	schema := fmt.Sprintf("test_%s_%d", schemaSafe(t.Name()), time.Now().UnixNano()%1e6)
	admin, err := sql.Open("mysql", serverDSN)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("CREATE DATABASE `" + schema + "` COLLATE utf8mb4_bin"); err != nil {
		admin.Close()
		t.Fatalf("create schema %s: %v", schema, err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP DATABASE IF EXISTS `" + schema + "`")
		admin.Close()
	})
	cfg.DBName = schema
	return db.Config{Driver: db.DriverMySQL, DSN: cfg.FormatDSN()}
}

func schemaSafe(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := strings.TrimLeft(b.String(), "_")
	if len(out) > 40 {
		out = out[:40]
	}
	if out == "" {
		out = "t"
	}
	return out
}

// RealS3Config returns the configuration of the real S3 compatible endpoint
// the tests should run against, or nil when none is configured.
//
// OPENVAAS_TEST_S3_ENDPOINT     host:port (required to enable the mode)
// OPENVAAS_TEST_S3_ACCESS_KEY   defaults to minioadmin
// OPENVAAS_TEST_S3_SECRET_KEY   defaults to minioadmin
// OPENVAAS_TEST_S3_REGION       defaults to us-east-1
// OPENVAAS_TEST_S3_USE_SSL      defaults to false
// OPENVAAS_TEST_S3_PATH_STYLE   defaults to true (set 0 for virtual hosting)
func RealS3Config() *storage.S3Config {
	endpoint := strings.TrimSpace(os.Getenv("OPENVAAS_TEST_S3_ENDPOINT"))
	if endpoint == "" {
		return nil
	}
	ak := os.Getenv("OPENVAAS_TEST_S3_ACCESS_KEY")
	if ak == "" {
		ak = "minioadmin"
	}
	sk := os.Getenv("OPENVAAS_TEST_S3_SECRET_KEY")
	if sk == "" {
		sk = "minioadmin"
	}
	region := os.Getenv("OPENVAAS_TEST_S3_REGION")
	if region == "" {
		region = "us-east-1"
	}
	pathStyle := true
	if v := strings.TrimSpace(os.Getenv("OPENVAAS_TEST_S3_PATH_STYLE")); v == "0" || strings.EqualFold(v, "false") {
		pathStyle = false
	}
	return &storage.S3Config{
		Endpoint:  endpoint,
		Region:    region,
		AccessKey: ak,
		SecretKey: sk,
		UseSSL:    isTruthy("OPENVAAS_TEST_S3_USE_SSL"),
		PathStyle: &pathStyle,
	}
}

func isTruthy(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// FakeS3Server serves the S3 protocol in-process with gofakes3 and returns
// the store configuration for it. The server is closed when the test ends.
func FakeS3Server(t *testing.T) storage.S3Config {
	t.Helper()
	fake := gofakes3.New(s3mem.New(), gofakes3.WithLogger(gofakes3.DiscardLog())).Server()
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)
	pathStyle := true
	return storage.S3Config{
		Endpoint: strings.TrimPrefix(ts.URL, "http://"), Region: "us-east-1",
		AccessKey: "test", SecretKey: "test", PathStyle: &pathStyle,
	}
}

// RedisAddr returns the address of the Redis server the queue dispatch
// tests run against (OPENVAAS_TEST_REDIS_ADDR), or "" when none is
// configured — those tests skip. scripts/test-redis.sh sets it against a
// scratch server. OPENVAAS_TEST_REDIS_PASSWORD is passed on when set.
func RedisAddr() string { return strings.TrimSpace(os.Getenv("OPENVAAS_TEST_REDIS_ADDR")) }

// RedisPassword returns the password for the test Redis server, if any.
func RedisPassword() string { return os.Getenv("OPENVAAS_TEST_REDIS_PASSWORD") }

// StoreConfig resolves the object store configuration for a test:
// a real S3 endpoint when configured, the protocol fake when OPENVAAS_TEST_S3
// is set, otherwise the filesystem backend under dir.
func StoreConfig(t *testing.T, dir string) storage.StoreConfig {
	t.Helper()
	if cfg := RealS3Config(); cfg != nil {
		return storage.StoreConfig{Type: "s3", S3Config: *cfg}
	}
	if os.Getenv("OPENVAAS_TEST_S3") != "" {
		return storage.StoreConfig{Type: "s3", S3Config: FakeS3Server(t)}
	}
	return storage.StoreConfig{Type: "fs", Root: dir}
}

// WaitForS3 polls the endpoint until it answers or the deadline passes.
// The smoke script uses it right after starting a server.
func WaitForS3(cfg storage.S3Config, timeout time.Duration) error {
	s, err := storage.NewS3Store("probe", cfg)
	if err != nil {
		return err
	}
	var lastErr error
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, lastErr = s.BucketExists(ctx, "probe-bucket")
		cancel()
		if lastErr == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return lastErr
}
