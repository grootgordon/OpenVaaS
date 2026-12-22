package e2e

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/db"
)

// The deploy topology points MPS, VOD and the identity store at one
// database (deploy/config/*.yaml) and at one schema_migrations table, in
// the order below. Every service must end up with its own tables, whichever
// service applied first.
func TestSharedDatabaseMigrations(t *testing.T) {
	d, err := db.Open(testenv.Database(t, filepath.Join(t.TempDir(), "shared.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := t.Context()
	services := []struct{ name, base, dir string }{
		{"mps", "../mps", "migrations"},
		{"vod", "../vod", "migrations"},
		{"identity", "../../pkg/identity", "migrations"},
	}
	for _, svc := range services {
		base, dir := svc.base, svc.dir
		if db.DriverOf(d) == db.DriverMySQL {
			dir += "-mysql"
		}
		if err := db.Migrate(ctx, d, os.DirFS(base), dir); err != nil {
			t.Fatalf("%s: migrate: %v", svc.name, err)
		}
	}
	for _, table := range []string{"mps_jobs", "vod_videos", "access_keys"} {
		var n int
		if err := d.QueryRowContext(ctx, "SELECT COUNT(1) FROM "+table).Scan(&n); err != nil {
			t.Errorf("table %s is missing after the shared migration: %v", table, err)
		}
	}
}

// The API and its workers start at the same time and each applies the
// migrations (deploy/docker-compose.yaml starts them together). Two
// concurrent runs can collide on the version row only — the files are
// written to be re-runnable — so the replica that records a version second
// must not fail.
func TestConcurrentMigrations(t *testing.T) {
	cfg := testenv.Database(t, filepath.Join(t.TempDir(), "shared.db"))
	const replicas = 6
	ctx := t.Context()
	handles := make([]*sql.DB, replicas)
	for i := range handles {
		d, err := db.Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		handles[i] = d
	}
	start := make(chan struct{})
	errs := make(chan error, replicas)
	var wg sync.WaitGroup
	for _, d := range handles {
		wg.Add(1)
		go func(d *sql.DB) {
			defer wg.Done()
			dir := "migrations"
			if db.DriverOf(d) == db.DriverMySQL {
				dir = "migrations-mysql"
			}
			<-start
			errs <- db.Migrate(ctx, d, os.DirFS("../mps"), dir)
		}(d)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent migrate: %v", err)
		}
	}
	var n int
	if err := handles[0].QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Errorf("schema_migrations has %d rows, want 6", n)
	}
}
