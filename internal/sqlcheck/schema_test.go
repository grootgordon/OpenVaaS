package sqlcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/grootgordon/OpenVaaS/pkg/db"
)

// The two migration dialects (SQLite for single machine, MySQL for
// production) must describe the same schema (DESIGN-PLATFORM.md 8.4: "两套
// 脚本，一套代码"). The parser below is deliberately small: it understands
// the subset of DDL the migration scripts use — CREATE TABLE with column
// definitions, PRIMARY KEY and UNIQUE, plus standalone CREATE INDEX.

type column struct {
	Name       string
	Type       string
	NotNull    bool
	HasDefault bool
	AutoInc    bool
}

type table struct {
	Name    string
	Columns []column
	PK      []string
	Unique  [][]string
	Tail    string // table options after the closing parenthesis
}

type index struct {
	Name    string
	Table   string
	Columns []string
}

type schema struct {
	Tables  map[string]*table
	Order   []string
	Indexes []index
}

func (s *schema) columnNames(t *table) []string {
	out := make([]string, 0, len(t.Columns))
	for _, c := range t.Columns {
		out = append(out, c.Name)
	}
	return out
}

var (
	reCreateTable = regexp.MustCompile(`(?is)^CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	reCreateIndex = regexp.MustCompile(`(?is)^CREATE\s+(UNIQUE\s+)?INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?([A-Za-z_][A-Za-z0-9_]*)\s+ON\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(([^)]*)\)`)
	reAlterTable  = regexp.MustCompile(`(?is)^ALTER\s+TABLE\s+([A-Za-z_][A-Za-z0-9_]*)\s+(.*)$`)
	reDropTable   = regexp.MustCompile(`(?is)^DROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*$`)
	reRenameTable = regexp.MustCompile(`(?is)^ALTER\s+TABLE\s+([A-Za-z_][A-Za-z0-9_]*)\s+RENAME\s+TO\s+([A-Za-z_][A-Za-z0-9_]*)\s*$`)
	reInsertSel   = regexp.MustCompile(`(?is)^INSERT\s+(?:(?:OR\s+)?IGNORE\s+)?INTO\s+[A-Za-z_][A-Za-z0-9_]*\s*\(.*\)\s*SELECT\b`)
)

// textTypes are the types MySQL cannot index without a prefix length and
// cannot give a DEFAULT to before 8.0.13.
var textTypes = map[string]bool{
	"TINYTEXT": true, "TEXT": true, "MEDIUMTEXT": true, "LONGTEXT": true,
	"TINYBLOB": true, "BLOB": true, "MEDIUMBLOB": true, "LONGBLOB": true,
}

func parseSchema(t *testing.T, name, body string) *schema {
	t.Helper()
	s := &schema{Tables: map[string]*table{}}
	for _, stmt := range db.SplitStatements(body) {
		switch {
		case reCreateTable.MatchString(stmt):
			m := reCreateTable.FindStringSubmatchIndex(stmt)
			tbl := &table{Name: strings.ToLower(stmt[m[2]:m[3]])}
			bodyStart := m[1] // just after the opening parenthesis
			depth := 1
			i := bodyStart
			for ; i < len(stmt) && depth > 0; i++ {
				switch stmt[i] {
				case '(':
					depth++
				case ')':
					depth--
				}
			}
			if depth != 0 {
				t.Fatalf("%s: unbalanced parentheses in CREATE TABLE %s", name, tbl.Name)
			}
			tbl.Tail = stmt[i:]
			for _, item := range splitTopLevel(stmt[bodyStart : i-1]) {
				up := strings.ToUpper(item)
				switch {
				case strings.HasPrefix(up, "PRIMARY KEY"):
					tbl.PK = keyColumns(item)
				case strings.HasPrefix(up, "UNIQUE"):
					tbl.Unique = append(tbl.Unique, keyColumns(item))
				case strings.HasPrefix(up, "KEY "), strings.HasPrefix(up, "INDEX "), strings.HasPrefix(up, "CONSTRAINT"):
					t.Fatalf("%s: %s: table level constraint other than PRIMARY KEY / UNIQUE: %s", name, tbl.Name, item)
				default:
					tbl.Columns = append(tbl.Columns, parseColumn(t, name, tbl.Name, item))
					c := tbl.Columns[len(tbl.Columns)-1]
					if strings.Contains(up, "PRIMARY KEY") {
						tbl.PK = append(tbl.PK, c.Name)
					}
					if strings.Contains(up, " UNIQUE") {
						tbl.Unique = append(tbl.Unique, []string{c.Name})
					}
				}
			}
			s.Tables[tbl.Name] = tbl
			s.Order = append(s.Order, tbl.Name)
		case reCreateIndex.MatchString(stmt):
			m := reCreateIndex.FindStringSubmatch(stmt)
			ix := index{Name: strings.ToLower(m[2]), Table: strings.ToLower(m[3]), Columns: keyColumns("(" + m[4] + ")")}
			tbl, ok := s.Tables[ix.Table]
			if !ok {
				t.Fatalf("%s: CREATE INDEX on unknown table %s", name, ix.Table)
			}
			if m[1] != "" {
				tbl.Unique = append(tbl.Unique, ix.Columns)
			}
			s.Indexes = append(s.Indexes, ix)
		case reRenameTable.MatchString(stmt):
			m := reRenameTable.FindStringSubmatch(stmt)
			from, to := strings.ToLower(m[1]), strings.ToLower(m[2])
			tbl, ok := s.Tables[from]
			if !ok {
				t.Fatalf("%s: RENAME TO on unknown table %s", name, from)
			}
			if _, exists := s.Tables[to]; exists {
				t.Fatalf("%s: RENAME TO %s, which already exists", name, to)
			}
			delete(s.Tables, from)
			tbl.Name = to
			s.Tables[to] = tbl
			for i, n := range s.Order {
				if n == from {
					s.Order[i] = to
				}
			}
			for i := range s.Indexes {
				if s.Indexes[i].Table == from {
					s.Indexes[i].Table = to
				}
			}
		case reAlterTable.MatchString(stmt):
			m := reAlterTable.FindStringSubmatch(stmt)
			tbl, ok := s.Tables[strings.ToLower(m[1])]
			if !ok {
				t.Fatalf("%s: ALTER TABLE on unknown table %s", name, m[1])
			}
			for _, item := range splitTopLevel(m[2]) {
				up := strings.ToUpper(item)
				switch {
				case strings.HasPrefix(up, "ADD COLUMN "):
					tbl.Columns = append(tbl.Columns, parseColumn(t, name, tbl.Name, strings.TrimSpace(item[len("ADD COLUMN "):])))
				case strings.HasPrefix(up, "MODIFY COLUMN "):
					c := parseColumn(t, name, tbl.Name, strings.TrimSpace(item[len("MODIFY COLUMN "):]))
					found := false
					for i, old := range tbl.Columns {
						if old.Name == c.Name {
							tbl.Columns[i] = c
							found = true
							break
						}
					}
					if !found {
						t.Fatalf("%s: %s: MODIFY COLUMN on unknown column %s", name, tbl.Name, c.Name)
					}
				case strings.HasPrefix(up, "ADD PRIMARY KEY"):
					tbl.PK = keyColumns(item)
				case strings.HasPrefix(up, "DROP PRIMARY KEY"):
					tbl.PK = nil
				default:
					t.Fatalf("%s: %s: unsupported ALTER TABLE item: %s", name, tbl.Name, item)
				}
			}
		case reDropTable.MatchString(stmt):
			// Part of rebuilding a table (SQLite cannot change a primary
			// key in place).
			dropped := strings.ToLower(reDropTable.FindStringSubmatch(stmt)[1])
			delete(s.Tables, dropped)
			for i, n := range s.Order {
				if n == dropped {
					s.Order = append(s.Order[:i], s.Order[i+1:]...)
					break
				}
			}
			kept := s.Indexes[:0]
			for _, ix := range s.Indexes {
				if ix.Table != dropped {
					kept = append(kept, ix)
				}
			}
			s.Indexes = kept
		case reInsertSel.MatchString(stmt):
			// Copying rows or backfilling a new table does not change its schema.
		default:
			t.Fatalf("%s: unsupported statement: %s", name, stmt)
		}
	}
	return s
}

// splitTopLevel splits on commas that are not inside parentheses or quotes.
func splitTopLevel(body string) []string {
	var out []string
	var cur strings.Builder
	depth := 0
	var quote byte
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth == 0:
			if s := strings.TrimSpace(cur.String()); s != "" {
				out = append(out, s)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

// keyColumns extracts the column list of a key definition such as
// "PRIMARY KEY (a, b)" or "UNIQUE KEY uq (a, b)".
func keyColumns(item string) []string {
	open := strings.Index(item, "(")
	close := strings.LastIndex(item, ")")
	if open < 0 || close < open {
		return nil
	}
	var out []string
	for _, c := range strings.Split(item[open+1:close], ",") {
		c = strings.ToLower(strings.TrimSpace(c))
		c = strings.Trim(c, "`")
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

func parseColumn(t *testing.T, file, tbl, item string) column {
	t.Helper()
	fields := strings.Fields(item)
	if len(fields) < 2 {
		t.Fatalf("%s: %s: column definition without a type: %s", file, tbl, item)
	}
	c := column{Name: strings.ToLower(strings.Trim(fields[0], "`"))}
	typ := fields[1]
	rest := fields[2:]
	if strings.Contains(typ, "(") && !strings.Contains(typ, ")") {
		for len(rest) > 0 && !strings.Contains(typ, ")") {
			typ += " " + rest[0]
			rest = rest[1:]
		}
	}
	if i := strings.Index(typ, "("); i >= 0 {
		c.Type = strings.ToUpper(typ[:i])
	} else {
		c.Type = strings.ToUpper(typ)
	}
	up := strings.ToUpper(strings.Join(rest, " "))
	c.NotNull = strings.Contains(up, "NOT NULL")
	c.HasDefault = strings.Contains(up, "DEFAULT ")
	c.AutoInc = strings.Contains(up, "AUTO_INCREMENT") || strings.Contains(up, "AUTOINCREMENT")
	return c
}

// dialectPairs are the SQLite / MySQL migration directories that must
// describe the same schema.
var dialectPairs = []struct{ name, sqlite, mysql string }{
	{"mps", "internal/mps/migrations", "internal/mps/migrations-mysql"},
	{"vod", "internal/vod/migrations", "internal/vod/migrations-mysql"},
	{"identity", "pkg/identity/migrations", "pkg/identity/migrations-mysql"},
}

// loadSchema applies every *.sql file of a migration directory in name
// order, the way the migration runner does.
func loadSchema(t *testing.T, root, rel string) *schema {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatalf("%s: no migration files", rel)
	}
	var scripts strings.Builder
	for _, n := range names {
		body, err := os.ReadFile(filepath.Join(root, rel, n))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&scripts, "-- file: %s\n%s\n", n, body)
	}
	return parseSchema(t, rel, scripts.String())
}

func TestMigrationDialectsMatch(t *testing.T) {
	root := repoRoot(t)
	for _, p := range dialectPairs {
		t.Run(p.name, func(t *testing.T) {
			sq := loadSchema(t, root, p.sqlite)
			my := loadSchema(t, root, p.mysql)

			// Table and column order carry no meaning (every statement
			// names its columns, and SQLite rebuilds a table to change its
			// primary key), so sets are compared.
			if got, want := sortedJoin(sq.Order), sortedJoin(my.Order); got != want {
				t.Fatalf("tables differ:\n sqlite: %v\n mysql:  %v", sq.Order, my.Order)
			}
			for _, name := range sq.Order {
				a, b := sq.Tables[name], my.Tables[name]
				if got, want := sortedJoin(sq.columnNames(a)), sortedJoin(my.columnNames(b)); got != want {
					t.Errorf("table %s: columns differ\n sqlite: %v\n mysql:  %v", name, sq.columnNames(a), my.columnNames(b))
				}
				if strings.Join(a.PK, ",") != strings.Join(b.PK, ",") {
					t.Errorf("table %s: primary key differs: sqlite %v, mysql %v", name, a.PK, b.PK)
				}
				if strings.Join(uniqueSets(a), "|") != strings.Join(uniqueSets(b), "|") {
					t.Errorf("table %s: unique keys differ: sqlite %v, mysql %v", name, uniqueSets(a), uniqueSets(b))
				}
			}
			if got, want := indexSet(sq), indexSet(my); got != want {
				t.Errorf("indexes differ\n sqlite: %s\n mysql:  %s", got, want)
			}
		})
	}
}

func sortedJoin(items []string) string {
	out := append([]string(nil), items...)
	sort.Strings(out)
	return strings.Join(out, ",")
}

func uniqueSets(tbl *table) []string {
	out := make([]string, 0, len(tbl.Unique))
	for _, u := range tbl.Unique {
		out = append(out, strings.Join(u, ","))
	}
	sort.Strings(out)
	return out
}

func indexSet(s *schema) string {
	out := make([]string, 0, len(s.Indexes))
	for _, ix := range s.Indexes {
		out = append(out, ix.Table+"."+ix.Name+"("+strings.Join(ix.Columns, ",")+")")
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// TestMySQLMigrationRules encodes what MySQL 5.7 rejects and SQLite
// silently accepts. The real server is the final judge (run
// scripts/test-mysql.sh); these checks keep obvious breakage out.
func TestMySQLMigrationRules(t *testing.T) {
	root := repoRoot(t)
	for _, p := range dialectPairs {
		t.Run(p.name, func(t *testing.T) {
			entries, err := os.ReadDir(filepath.Join(root, p.mysql))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
					continue
				}
				body, err := os.ReadFile(filepath.Join(root, p.mysql, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				for _, stmt := range db.SplitStatements(string(body)) {
					if strings.Contains(strings.ToUpper(stmt), "INDEX IF NOT EXISTS") {
						t.Errorf("%s/%s: MySQL has no CREATE INDEX IF NOT EXISTS: %s", p.mysql, e.Name(), stmt)
					}
				}
			}
			s := loadSchema(t, root, p.mysql)
			if len(s.Tables) == 0 {
				t.Fatalf("%s: no tables parsed", p.mysql)
			}
			for _, name := range s.Order {
				tbl := s.Tables[name]
				if !strings.Contains(strings.ToUpper(tbl.Tail), "ENGINE=INNODB") {
					t.Errorf("table %s: missing ENGINE=InnoDB", name)
				}
				if reservedWords[name] {
					t.Errorf("table name %s is a MySQL reserved word", name)
				}
				byName := map[string]column{}
				for _, c := range tbl.Columns {
					if c.Type == "" {
						t.Errorf("table %s: column %s has no type", name, c.Name)
					}
					if reservedWords[c.Name] {
						t.Errorf("table %s: column name %s is a MySQL reserved word", name, c.Name)
					}
					if textTypes[c.Type] && c.HasDefault {
						t.Errorf("table %s: %s %s has a DEFAULT; MySQL 5.7 rejects defaults on TEXT/BLOB", name, c.Type, c.Name)
					}
					byName[c.Name] = c
				}
				keyed := append([]string{}, tbl.PK...)
				for _, u := range tbl.Unique {
					keyed = append(keyed, u...)
				}
				for _, ix := range s.Indexes {
					if ix.Table == name {
						keyed = append(keyed, ix.Columns...)
					}
				}
				for _, k := range keyed {
					col := strings.Fields(k)[0] // drop ASC / DESC
					c, ok := byName[col]
					if !ok {
						t.Errorf("table %s: key references unknown column %s", name, col)
						continue
					}
					if textTypes[c.Type] {
						t.Errorf("table %s: key on %s column %s needs a prefix length on MySQL", name, c.Type, col)
					}
				}
				if len(tbl.PK) == 0 {
					t.Errorf("table %s: no primary key", name)
				}
				for _, c := range tbl.Columns {
					if c.AutoInc && (len(tbl.PK) == 0 || tbl.PK[0] != c.Name) {
						t.Errorf("table %s: AUTO_INCREMENT column %s must be the first primary key column", name, c.Name)
					}
				}
			}
		})
	}
}

// reservedWords are the MySQL 5.7 reserved words. Column and table names
// are checked against them because an unquoted reserved word is a syntax
// error in MySQL while SQLite has no such concept.
var reservedWords = toSet(strings.Fields(`
ACCESSIBLE ADD ALL ALTER ANALYZE AND AS ASC ASENSITIVE BEFORE BETWEEN BIGINT BINARY BLOB BOTH BY
CALL CASCADE CASE CHANGE CHAR CHARACTER CHECK COLLATE COLUMN CONDITION CONSTRAINT CONTINUE CONVERT
CREATE CROSS CURRENT_DATE CURRENT_TIME CURRENT_TIMESTAMP CURRENT_USER CURSOR DATABASE DATABASES
DAY_HOUR DAY_MICROSECOND DAY_MINUTE DAY_SECOND DEC DECIMAL DECLARE DEFAULT DELAYED DELETE DESC
DESCRIBE DETERMINISTIC DISTINCT DISTINCTROW DIV DOUBLE DROP DUAL EACH ELSE ELSEIF ENCLOSED ESCAPED
EXISTS EXIT EXPLAIN FALSE FETCH FLOAT FLOAT4 FLOAT8 FOR FORCE FOREIGN FROM FULLTEXT GENERATED GET
GRANT GROUP HAVING HIGH_PRIORITY HOUR_MICROSECOND HOUR_MINUTE HOUR_SECOND IF IGNORE IN INDEX INFILE
INNER INOUT INSENSITIVE INSERT INT INT1 INT2 INT3 INT4 INT8 INTEGER INTERVAL INTO IO_AFTER_GTIDS
IO_BEFORE_GTIDS IS ITERATE JOIN KEY KEYS KILL LEADING LEAVE LEFT LIKE LIMIT LINEAR LINES LOAD
LOCALTIME LOCALTIMESTAMP LOCK LONG LONGBLOB LONGTEXT LOOP LOW_PRIORITY MASTER_BIND
MASTER_SSL_VERIFY_SERVER_CERT MATCH MAXVALUE MEDIUMBLOB MEDIUMINT MEDIUMTEXT MIDDLEINT
MINUTE_MICROSECOND MINUTE_SECOND MOD MODIFIES NATURAL NOT NO_WRITE_TO_BINLOG NULL NUMERIC ON OPTIMIZE
OPTION OPTIONALLY OR ORDER OUT OUTER OUTFILE PARTITION PRECISION PRIMARY PROCEDURE PURGE RANGE READ
READS READ_WRITE REAL REFERENCES REGEXP RELEASE RENAME REPEAT REPLACE REQUIRE RESIGNAL RESTRICT
RETURN REVOKE RIGHT RLIKE SCHEMA SCHEMAS SECOND_MICROSECOND SELECT SENSITIVE SEPARATOR SET SHOW
SIGNAL SMALLINT SPATIAL SPECIFIC SQL SQLEXCEPTION SQLSTATE SQLWARNING SQL_BIG_RESULT
SQL_CALC_FOUND_ROWS SQL_SMALL_RESULT SSL STARTING STORED STRAIGHT_JOIN TABLE TERMINATED THEN TINYBLOB
TINYINT TINYTEXT TO TRAILING TRIGGER TRUE UNDO UNION UNIQUE UNLOCK UNSIGNED UPDATE USAGE USE USING
UTC_DATE UTC_TIME UTC_TIMESTAMP VALUES VARBINARY VARCHAR VARCHARACTER VARYING VIRTUAL WHEN WHERE WHILE
WITH WRITE XOR YEAR_MONTH ZEROFILL
`))

func toSet(fields []string) map[string]bool {
	m := make(map[string]bool, len(fields))
	for _, f := range fields {
		m[strings.ToLower(f)] = true
	}
	return m
}
