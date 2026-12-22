package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-sql-driver/mysql"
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

func TestSplitStatements(t *testing.T) {
	body := `-- header comment; with a semicolon
CREATE TABLE a (
    id   BIGINT NOT NULL, -- trailing comment
    name VARCHAR(64) NOT NULL DEFAULT 'x;y'
);
CREATE INDEX idx_a_name ON a(name);

/* block comments are not used, but a quoted ';' must not split */
INSERT INTO a(id, name) VALUES (1, 'it''s; fine');
`
	got := SplitStatements(body)
	if len(got) != 3 {
		t.Fatalf("got %d statements: %#v", len(got), got)
	}
	if !strings.HasPrefix(got[0], "CREATE TABLE a") || strings.Contains(got[0], "header comment") || strings.Contains(got[0], "trailing comment") {
		t.Errorf("statement 0 = %q", got[0])
	}
	if !strings.Contains(got[0], "'x;y'") {
		t.Errorf("a semicolon inside a literal must not end the statement: %q", got[0])
	}
	if !strings.HasPrefix(got[1], "CREATE INDEX idx_a_name") {
		t.Errorf("statement 1 = %q", got[1])
	}
	if !strings.HasSuffix(got[2], "'it''s; fine')") {
		t.Errorf("statement 2 = %q", got[2])
	}
}

func TestNormalizeMySQLDSN(t *testing.T) {
	dsn, err := normalizeMySQLDSN("user:pass@tcp(127.0.0.1:3306)/openvaas")
	if err != nil {
		t.Fatal(err)
	}
	// Nothing may be injected: the driver turns every unknown DSN parameter
	// into "SET <name> = <value>" and the server would reject it.
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Params) != 0 {
		t.Errorf("DSN parameters must stay empty, got %v", cfg.Params)
	}
	if cfg.MultiStatements {
		t.Error("multiStatements must stay off")
	}
	// RowsAffected must count matched rows, not changed rows (see
	// normalizeMySQLDSN).
	if !cfg.ClientFoundRows {
		t.Error("clientFoundRows must be on")
	}
	if cfg.Collation != "" && cfg.Collation != "utf8mb4_general_ci" {
		t.Errorf("connection collation = %q", cfg.Collation)
	}
	// Options the operator set are preserved.
	dsn, err = normalizeMySQLDSN("user:pass@tcp(127.0.0.1:3306)/openvaas?parseTime=true&timeout=5s")
	if err != nil {
		t.Fatal(err)
	}
	if cfg, _ := mysql.ParseDSN(dsn); !cfg.ParseTime || cfg.Timeout != 5*time.Second {
		t.Errorf("operator options lost: %s", dsn)
	}
	if _, err := normalizeMySQLDSN("not a dsn"); err == nil {
		t.Error("an invalid DSN must be rejected")
	}
}

func TestOpenRejectsBadConfig(t *testing.T) {
	if _, err := Open(Config{}); err == nil {
		t.Error("sqlite without path must fail")
	}
	if _, err := Open(Config{Driver: DriverMySQL}); err == nil {
		t.Error("mysql without dsn must fail")
	}
	if _, err := Open(Config{Driver: "postgres", DSN: "x"}); err == nil {
		t.Error("unknown driver must fail")
	}
	// The explicit sqlite driver is the same as the default.
	d, err := Open(Config{Driver: DriverSQLite, Path: filepath.Join(t.TempDir(), "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if DriverOf(d) != DriverSQLite {
		t.Errorf("DriverOf = %s", DriverOf(d))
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
