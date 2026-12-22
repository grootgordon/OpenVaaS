package sqlcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// MySQL runs in strict mode, so a NOT NULL column without a DEFAULT must be
// present in every INSERT. The SQLite scripts give most text columns a
// DEFAULT, which hides an omitted column from the SQLite tests; the MySQL
// scripts do not. This test reads the INSERT statements straight from the Go
// sources and checks them against the MySQL schema, so the two dialects
// cannot drift into "works on SQLite only".

var (
	reColumnConst = regexp.MustCompile("(?s)(?:const|var)\\s+(\\w+)\\s*=\\s*`([^`]*)`")
	// The table may be a literal name, the "%s" of a fmt.Sprintf, or a
	// backtick expression such as `+s.table+`.
	reInsert    = regexp.MustCompile("(?is)INSERT\\s+INTO\\s+([A-Za-z_]\\w*|%s|`[^`]*`)\\s*\\(([^)]*)\\)\\s*(?:VALUES|SELECT\\b)")
	reInsertAny = regexp.MustCompile(`(?i)INSERT\s+INTO\s`)
	reConstRef  = regexp.MustCompile("^`\\s*\\+\\s*(\\w+)\\s*\\+\\s*`$")
)

// insertSources maps a package directory to the MySQL schema its INSERT
// statements write to.
var insertSources = []struct{ dir, schema string }{
	// The audit sink builds its table name with a prefix ("%s").
	{"pkg/audit", "internal/mps/migrations-mysql"},
	{"internal/mps", "internal/mps/migrations-mysql"},
	{"internal/vod", "internal/vod/migrations-mysql"},
	{"pkg/identity", "pkg/identity/migrations-mysql"},
}

func TestMySQLInsertsCoverRequiredColumns(t *testing.T) {
	root := repoRoot(t)
	for _, src := range insertSources {
		t.Run(filepath.Base(src.dir), func(t *testing.T) {
			s := loadSchema(t, root, src.schema)
			consts := map[string][]string{}

			entries, err := os.ReadDir(filepath.Join(root, src.dir))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
					continue
				}
				body, err := os.ReadFile(filepath.Join(root, src.dir, name))
				if err != nil {
					t.Fatal(err)
				}
				text := string(body)
				for _, m := range reColumnConst.FindAllStringSubmatch(text, -1) {
					consts[m[1]] = splitColumns(m[2])
				}
				loc := name
				if total := len(reInsertAny.FindAllStringIndex(text, -1)); total != len(reInsert.FindAllStringIndex(text, -1)) {
					t.Errorf("%s: %d INSERT statements, %d with an explicit column list; MySQL needs the column list", loc, total, len(reInsert.FindAllStringIndex(text, -1)))
				}
				for _, m := range reInsert.FindAllStringSubmatchIndex(text, -1) {
					tableName := strings.ToLower(text[m[2]:m[3]])
					if strings.HasPrefix(tableName, "`") {
						tableName = "%s" // built in code: resolve by the columns
					}
					cols, err := expandColumns(text[m[4]:m[5]], consts)
					if err != nil {
						t.Errorf("%s: INSERT INTO %s: %v", loc, tableName, err)
						continue
					}
					for _, tbl := range resolveTables(t, loc, s, tableName, cols) {
						have := map[string]bool{}
						for _, c := range cols {
							have[c] = true
						}
						known := map[string]column{}
						for _, c := range tbl.Columns {
							known[c.Name] = c
							if c.NotNull && !c.HasDefault && !c.AutoInc && !have[c.Name] {
								t.Errorf("%s: INSERT INTO %s does not provide NOT NULL column %s (no DEFAULT on MySQL)", loc, tbl.Name, c.Name)
							}
						}
						for _, c := range cols {
							if _, ok := known[c]; !ok {
								t.Errorf("%s: INSERT INTO %s names unknown column %s", loc, tbl.Name, c)
							}
						}
					}
				}
			}
		})
	}
}

// expandColumns resolves a column list that may be built from a column
// constant, e.g. "`+videoCols+`, deleted_at".
func expandColumns(raw string, consts map[string][]string) ([]string, error) {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if m := reConstRef.FindStringSubmatch(part); m != nil {
			cols, ok := consts[m[1]]
			if !ok {
				return nil, fmt.Errorf("column constant %s not found", m[1])
			}
			out = append(out, cols...)
			continue
		}
		out = append(out, splitColumns(part)...)
	}
	return out, nil
}

func splitColumns(s string) []string {
	var out []string
	for _, c := range strings.Split(s, ",") {
		c = strings.ToLower(strings.Trim(strings.TrimSpace(c), "`"))
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

// resolveTables finds the tables an INSERT may write to. Stores that keep
// one table per kind build the name with fmt.Sprintf ("%s"); those tables
// share the same columns, so every table whose columns are a superset of
// the inserted ones is returned and checked.
func resolveTables(t *testing.T, loc string, s *schema, name string, cols []string) []*table {
	t.Helper()
	if name != "%s" {
		tbl, ok := s.Tables[name]
		if !ok {
			t.Errorf("%s: INSERT INTO unknown table %s", loc, name)
			return nil
		}
		return []*table{tbl}
	}
	var candidates []*table
	for _, n := range s.Order {
		tbl := s.Tables[n]
		have := map[string]bool{}
		for _, c := range tbl.Columns {
			have[c.Name] = true
		}
		ok := true
		for _, c := range cols {
			if !have[c] {
				ok = false
				break
			}
		}
		if ok {
			candidates = append(candidates, tbl)
		}
	}
	if len(candidates) == 0 {
		t.Errorf("%s: INSERT INTO %%s (%s) matches no table", loc, strings.Join(cols, ", "))
	}
	return candidates
}
