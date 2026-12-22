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
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/storage"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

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
