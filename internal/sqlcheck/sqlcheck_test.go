// Package sqlcheck enforces the production database rules at build time
// (DESIGN-PLATFORM.md 8.1, G-45): the SQL in migration scripts and in the
// Go sources may use plain CRUD, transactions and indexes only — never
// foreign keys, locking reads, named locks, triggers, stored procedures or
// scheduled events. The check runs as part of `go test ./...`, so every
// `make test` (and thus every commit rule of GOAL-MPS.md) fails when a
// forbidden construct sneaks in.
package sqlcheck

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// forbidden lists the banned constructs with the rule they belong to.
// goSafe marks rules that are also applied to Go sources; single common
// words like "references" or "call" would flag ordinary prose, so those
// rules only run against migration scripts (pure SQL).
var forbidden = []struct {
	rule   string
	re     *regexp.Regexp
	goSafe bool
}{
	{"foreign key", regexp.MustCompile(`(?i)\bFOREIGN\s+KEY\b`), true},
	{"foreign key (references)", regexp.MustCompile(`(?i)\bREFERENCES\s+[A-Za-z_"]`), false},
	{"locking read", regexp.MustCompile(`(?i)\bFOR\s+UPDATE\b`), true},
	{"locking read", regexp.MustCompile(`(?i)\bLOCK\s+IN\s+SHARE\s+MODE\b`), true},
	{"locking read (skip locked)", regexp.MustCompile(`(?i)\bSKIP\s+LOCKED\b`), true},
	{"named lock", regexp.MustCompile(`(?i)\bGET_LOCK\s*\(`), true},
	{"named lock", regexp.MustCompile(`(?i)\bRELEASE_LOCK\s*\(`), true},
	{"trigger", regexp.MustCompile(`(?i)\bCREATE\s+TRIGGER\b`), true},
	{"stored procedure", regexp.MustCompile(`(?i)\bCREATE\s+PROCEDURE\b`), true},
	{"stored procedure call", regexp.MustCompile(`(?i)\bCALL\s+[A-Za-z_"]`), false},
	{"scheduled event", regexp.MustCompile(`(?i)\bCREATE\s+EVENT\b`), true},
}

var allowedException = regexp.MustCompile(`(?i)^\s*(--|/\*|\*)`)

// repoRoot walks up from this package to the directory holding go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func TestNoForbiddenSQL(t *testing.T) {
	root := repoRoot(t)

	// 1. Migration scripts are checked in full: they are pure SQL.
	var files []string
	for _, pattern := range []string{"internal/*/migrations*/*.sql", "pkg/*/migrations*/*.sql"} {
		m, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 6 { // mps + vod + identity, two dialects each
		t.Fatalf("expected the migration directories to be found, got %d files", len(files))
	}
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		checkLines(t, rel(root, f), string(body), false)
	}

	// 2. Go sources: string literals and backtick SQL are covered by
	// scanning the file line by line; comment lines are skipped so that a
	// note like "no FOR UPDATE" does not trip the check. This package's own
	// test fixtures are exempt.
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "bin", "data", "web", "node_modules", "sqlcheck":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checkLines(t, rel(root, path), string(body), true)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// checkLines reports any forbidden construct on a non-comment line. goFiles
// restricts the rule set to the goSafe ones.
func checkLines(t *testing.T, name, body string, goFile bool) {
	t.Helper()
	for i, line := range strings.Split(body, "\n") {
		if allowedException.MatchString(line) {
			continue
		}
		for _, f := range forbidden {
			if goFile && !f.goSafe {
				continue
			}
			if f.re.MatchString(line) {
				t.Errorf("%s:%d: forbidden database construct (%s): %s",
					name, i+1, f.rule, strings.TrimSpace(line))
			}
		}
	}
}

func rel(root, path string) string {
	r, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return r
}

// TestRulesThemselves makes sure the patterns catch what they claim to (so a
// broken regex cannot silently disable the check).
func TestRulesThemselves(t *testing.T) {
	bad := []string{
		"CREATE TABLE t (a INT, FOREIGN KEY (a) REFERENCES u(b))",
		"SELECT * FROM jobs WHERE id = ? FOR UPDATE",
		"SELECT * FROM jobs LOCK IN SHARE MODE",
		"SELECT id FROM jobs ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED",
		"SELECT GET_LOCK('lock', 10)",
		"CREATE TRIGGER trg AFTER INSERT ON jobs BEGIN SELECT 1; END",
		"CREATE PROCEDURE p() BEGIN SELECT 1; END",
		"CALL p()",
		"CREATE EVENT e ON SCHEDULE EVERY 1 DAY DO SELECT 1",
	}
	for _, sql := range bad {
		hit := false
		for _, f := range forbidden {
			if f.re.MatchString(sql) {
				hit = true
				break
			}
		}
		if !hit {
			t.Errorf("pattern set does not catch: %s", sql)
		}
	}
	good := []string{
		"UPDATE mps_jobs SET state = ? WHERE id = ? AND state = ?",
		"-- no locking reads here: plain conditional updates only",
		"SELECT COALESCE(MAX(id), 1000) + 1 FROM tenants",
		"CREATE INDEX idx ON jobs(state, priority DESC, created_at)",
	}
	for _, sql := range good {
		for _, f := range forbidden {
			if f.re.MatchString(sql) {
				t.Errorf("false positive on: %s", sql)
			}
		}
	}
}
