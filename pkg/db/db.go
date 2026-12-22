// Package db opens the SQL database used by each service and applies
// embedded SQL migrations. Two drivers are supported:
//
//   - sqlite (default): single file, used by the all-in-one process and
//     single machine development. The connection string enables WAL, a busy
//     timeout and immediate transactions so several processes can share the
//     file; MaxOpenConns stays at 1 because SQLite serializes writers.
//   - mysql: production backend (5.7 compatible SQL). The DSN is taken from
//     configuration. DDL is not transactional on MySQL, so migrations run
//     statement by statement and are written to be re-runnable.
//
// All application SQL sticks to portable constructs (? placeholders, INTEGER
// unix-millisecond timestamps, TEXT for JSON) and to the production database
// rules: plain CRUD, transactions and indexes only — no foreign keys, no
// locking reads, no triggers, stored procedures or events (enforced by
// internal/sqlcheck at test time).
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"
)

// Driver names.
const (
	DriverSQLite = "sqlite"
	DriverMySQL  = "mysql"
)

// MySQL error numbers the package reacts to.
const (
	mysqlErrDupEntry     = 1062 // unique constraint violation
	mysqlErrDupKeyName   = 1061 // CREATE INDEX on an index that already exists
	mysqlErrDupFieldName = 1060 // ALTER TABLE ADD COLUMN on a column that already exists
	mysqlErrTableExists  = 1050 // CREATE TABLE IF NOT EXISTS lost a race against a concurrent run
)

// Config configures the database.
type Config struct {
	// Driver selects sqlite (default) or mysql.
	Driver string `yaml:"driver"`
	// Path is the SQLite file path. Parent directories are created.
	Path string `yaml:"path"`
	// DSN overrides Path for full control (driver specific).
	DSN string `yaml:"dsn"`
	// MaxOpenConns defaults to 1 for SQLite (writers serialize anyway) and
	// 16 for MySQL.
	MaxOpenConns int           `yaml:"max_open_conns"`
	BusyTimeout  time.Duration `yaml:"busy_timeout"` // SQLite only
}

// IsZero reports whether no database is configured at all.
func (c Config) IsZero() bool { return c.Path == "" && c.DSN == "" }

// dsn resolves the connection string for the configured driver.
func (c Config) dsn() string {
	if c.DSN != "" {
		return c.DSN
	}
	busy := c.BusyTimeout
	if busy <= 0 {
		busy = 10 * time.Second
	}
	return fmt.Sprintf("file:%s?_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate",
		c.Path, busy.Milliseconds())
}

// Open opens the database and applies the driver specific setup.
func Open(cfg Config) (*sql.DB, error) {
	driver := strings.ToLower(strings.TrimSpace(cfg.Driver))
	switch driver {
	case "", DriverSQLite:
		if cfg.DSN == "" && cfg.Path == "" {
			return nil, fmt.Errorf("db: path or dsn is required")
		}
		if cfg.DSN == "" {
			if err := ensureDir(cfg.Path); err != nil {
				return nil, err
			}
		}
		return openDB(DriverSQLite, cfg.dsn(), cfg)
	case DriverMySQL:
		if cfg.DSN == "" {
			return nil, fmt.Errorf("db: dsn is required for mysql")
		}
		dsn, err := normalizeMySQLDSN(cfg.DSN)
		if err != nil {
			return nil, err
		}
		return openDB(DriverMySQL, dsn, cfg)
	default:
		return nil, fmt.Errorf("db: unknown driver %q", cfg.Driver)
	}
}

func openDB(driver, dsn string, cfg Config) (*sql.DB, error) {
	d, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	n := cfg.MaxOpenConns
	if n <= 0 {
		if driver == DriverMySQL {
			n = 16
		} else {
			n = 1
		}
	}
	d.SetMaxOpenConns(n)
	d.SetMaxIdleConns(n)
	d.SetConnMaxLifetime(0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.PingContext(ctx); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// normalizeMySQLDSN validates the DSN and returns its canonical form.
//
// It sets exactly one option: clientFoundRows. Without it MySQL reports the
// number of rows an UPDATE *changed*, so an UPDATE that writes the values a
// row already has affects 0 rows — and the code that reads "0 rows" as "no
// such row" (idempotent upserts, "enable an already enabled key") would
// go on to insert or to answer NotFound. With it the server reports the
// rows that matched, which is what SQLite does and what the code expects.
//
// Nothing else is injected. The driver already negotiates utf8mb4 in the
// handshake (defaultCollation), and every DSN parameter that is not a known
// option is sent to the server as "SET <name> = <value>" — so injecting
// something like charset=utf8mb4 would fail every connection with "Unknown
// system variable". multiStatements likewise stays off: each Exec carries
// exactly one statement, so nothing can ever be stacked onto another.
func normalizeMySQLDSN(dsn string) (string, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return "", fmt.Errorf("db: parse mysql dsn: %w", err)
	}
	cfg.ClientFoundRows = true
	return cfg.FormatDSN(), nil
}

// DriverOf reports which driver a database was opened with ("sqlite" or
// "mysql"). Code that must branch per dialect (id allocation, migrations)
// uses it instead of plumbing a flag through every layer.
func DriverOf(d *sql.DB) string {
	name := fmt.Sprintf("%T", d.Driver())
	if strings.Contains(name, "mysql") {
		return DriverMySQL
	}
	return DriverSQLite
}

// IsUniqueViolation reports whether err is a unique constraint violation,
// for either driver (SQLite message text, MySQL error 1062).
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == mysqlErrDupEntry
	}
	return strings.Contains(strings.ToLower(err.Error()), "unique")
}

func isMySQLError(err error, number uint16) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == number
}

func ensureDir(path string) error {
	dir := filepath.Dir(path)
	if dir == "" || dir == "." {
		return nil
	}
	return os.MkdirAll(dir, 0o755)
}

// Migrate applies every *.sql file in dir (sorted by name) exactly once.
// The migrations of one database share the schema_migrations table, so
// version file names must be unique across everything applied to the same
// database (service schema and identity schema for example).
//
// SQLite runs each file in a transaction. MySQL commits DDL implicitly, so
// there the statements run one by one; a CREATE INDEX that an interrupted
// earlier run already created is skipped, which makes a half-applied file
// safe to re-run.
//
// Several replicas of a service may start at once and each calls Migrate
// (the API and its workers start together). On SQLite the version is
// checked again under the write lock. On MySQL every file is written to be
// re-runnable, so two runs can only collide on the version row: the replica
// that records a version second treats the duplicate key as "already
// applied" instead of failing to start.
func Migrate(ctx context.Context, d *sql.DB, fsys fs.FS, dir string) error {
	isMySQL := DriverOf(d) == DriverMySQL
	if err := ensureMigrationsTable(ctx, d, isMySQL); err != nil {
		return err
	}
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		var exists int
		if err := d.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, name).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		body, err := fs.ReadFile(fsys, dir+"/"+name)
		if err != nil {
			return err
		}
		if isMySQL {
			if err := applyMySQL(ctx, d, name, string(body)); err != nil {
				return err
			}
			continue
		}
		if err := applySQLite(ctx, d, name, string(body)); err != nil {
			return err
		}
	}
	return nil
}

func ensureMigrationsTable(ctx context.Context, d *sql.DB, isMySQL bool) error {
	// MySQL cannot index a TEXT column without a prefix length, so the
	// version column needs a bounded type there.
	ddl := `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at INTEGER NOT NULL
	)`
	if isMySQL {
		ddl = `CREATE TABLE IF NOT EXISTS schema_migrations (
			version VARCHAR(255) NOT NULL,
			applied_at BIGINT NOT NULL,
			PRIMARY KEY (version)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`
	}
	_, err := d.ExecContext(ctx, ddl)
	// MySQL 5.7 checks "IF NOT EXISTS" before taking the lock, so two
	// replicas creating the table together can make one of them fail here.
	if isMySQLError(err, mysqlErrTableExists) {
		return nil
	}
	return err
}

func applySQLite(ctx context.Context, d *sql.DB, name, body string) error {
	// The transaction starts IMMEDIATE (see Config.dsn), so it holds the
	// write lock: no other process can be applying a migration meanwhile.
	// The version is therefore checked again inside the transaction — a
	// replica that started at the same time may have applied the file
	// between the check in Migrate and the lock, and the files are not all
	// re-runnable on SQLite (ALTER TABLE ADD COLUMN fails on a second run).
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, name).Scan(&exists); err != nil {
		tx.Rollback()
		return err
	}
	if exists > 0 {
		tx.Rollback()
		return nil
	}
	if _, err := tx.ExecContext(ctx, body); err != nil {
		tx.Rollback()
		return fmt.Errorf("db: migration %s failed: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, name, Now()); err != nil {
		tx.Rollback()
		return fmt.Errorf("db: migration %s failed: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

func applyMySQL(ctx context.Context, d *sql.DB, name, body string) error {
	for _, stmt := range SplitStatements(body) {
		if _, err := d.ExecContext(ctx, stmt); err != nil {
			// An interrupted earlier run — or a replica that started at the
			// same time — may have applied part of the file: the table, the
			// index or the column already exists, the rest still runs.
			if isMySQLError(err, mysqlErrDupKeyName) || isMySQLError(err, mysqlErrDupFieldName) ||
				isMySQLError(err, mysqlErrTableExists) {
				continue
			}
			return fmt.Errorf("db: migration %s failed: %w\nstatement: %s", name, err, stmt)
		}
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, name, Now()); err != nil {
		if IsUniqueViolation(err) {
			return nil // a replica that started at the same time recorded it first
		}
		return fmt.Errorf("db: migration %s failed: %w", name, err)
	}
	return nil
}

// SplitStatements splits a migration script into individual statements. It
// skips -- line comments and respects quoted strings, so a ';' inside a
// literal does not end a statement.
func SplitStatements(body string) []string {
	var out []string
	var cur strings.Builder
	var quote byte // 0 when not inside a quoted run
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case quote != 0:
			cur.WriteByte(c)
			if c == quote {
				if i+1 < len(body) && body[i+1] == quote { // doubled quote
					cur.WriteByte(body[i+1])
					i++
					continue
				}
				quote = 0
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
			cur.WriteByte(c)
		case c == '-' && i+1 < len(body) && body[i+1] == '-':
			for i < len(body) && body[i] != '\n' {
				i++
			}
			cur.WriteByte('\n')
		case c == ';':
			if s := strings.TrimSpace(cur.String()); s != "" {
				out = append(out, s)
			}
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

// Now returns the current time as unix milliseconds.
func Now() int64 { return time.Now().UnixMilli() }

// Time converts unix milliseconds to a UTC time.
func Time(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// NullInt64 converts an optional integer for SQL.
func NullInt64(v int64, valid bool) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: valid} }

// NullString converts an optional string for SQL.
func NullString(v string, valid bool) sql.NullString { return sql.NullString{String: v, Valid: valid} }

// InTx runs fn inside a transaction, rolling back on error or panic.
func InTx(ctx context.Context, d *sql.DB, fn func(tx *sql.Tx) error) (err error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if rec := recover(); rec != nil {
			tx.Rollback()
			panic(rec)
		}
		if err != nil {
			tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
