package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestOpenAndMigrate(t *testing.T) {
	ctx := context.Background()
	d, err := Open(Config{Path: filepath.Join(t.TempDir(), "sub", "test.db")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	fsys := fstest.MapFS{
		"migrations/0001_init.sql": &fstest.MapFile{Data: []byte(`CREATE TABLE items(id INTEGER PRIMARY KEY, name TEXT);`)},
		"migrations/0002_add.sql":  &fstest.MapFile{Data: []byte(`ALTER TABLE items ADD COLUMN size INTEGER NOT NULL DEFAULT 0;`)},
		"migrations/README.md":     &fstest.MapFile{Data: []byte("ignored")},
	}
	if err := Migrate(ctx, d, fsys, "migrations"); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Re-applying is a no-op.
	if err := Migrate(ctx, d, fsys, "migrations"); err != nil {
		t.Fatalf("Migrate (again): %v", err)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO items(name, size) VALUES('a', 1)`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	var applied int
	if err := d.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations`).Scan(&applied); err != nil || applied != 2 {
		t.Errorf("applied migrations = %d, %v", applied, err)
	}
}

func TestMigrateFailsAtomically(t *testing.T) {
	ctx := context.Background()
	d, _ := Open(Config{Path: filepath.Join(t.TempDir(), "test.db")})
	defer d.Close()
	fsys := fstest.MapFS{
		"migrations/0001_ok.sql":  &fstest.MapFile{Data: []byte(`CREATE TABLE a(id INTEGER);`)},
		"migrations/0002_bad.sql": &fstest.MapFile{Data: []byte(`CREATE TABLE b(id INTEGER); THIS IS NOT SQL;`)},
	}
	if err := Migrate(ctx, d, fsys, "migrations"); err == nil {
		t.Fatal("expected a migration error")
	}
	var n int
	if err := d.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE name = 'a'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("first migration must have been applied: n=%d err=%v", n, err)
	}
	if err := d.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE name = 'b'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("failed migration must have been rolled back: n=%d err=%v", n, err)
	}
}

func TestInTx(t *testing.T) {
	ctx := context.Background()
	d, _ := Open(Config{Path: filepath.Join(t.TempDir(), "test.db")})
	defer d.Close()
	if _, err := d.ExecContext(ctx, `CREATE TABLE t(id INTEGER PRIMARY KEY, v TEXT)`); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if err := InTx(ctx, d, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO t(v) VALUES('x')`); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("InTx = %v", err)
	}
	var n int
	_ = d.QueryRowContext(ctx, `SELECT COUNT(1) FROM t`).Scan(&n)
	if n != 0 {
		t.Errorf("failed transaction was not rolled back: %d rows", n)
	}
	if err := InTx(ctx, d, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO t(v) VALUES('y')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = d.QueryRowContext(ctx, `SELECT COUNT(1) FROM t`).Scan(&n)
	if n != 1 {
		t.Errorf("committed transaction lost: %d rows", n)
	}
}
