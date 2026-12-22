package sqlcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The deploy topology points MPS, VOD and the identity store at one
// database (deploy/config/*.yaml). They record their migrations in the same
// schema_migrations table, where the file name is the version, so one file
// name may exist in one service only: the service that applies second would
// skip its own file and start with an incomplete schema.
func TestMigrationFileNamesAreUniqueAcrossServices(t *testing.T) {
	root := repoRoot(t)
	// One group per dialect: a database is either SQLite or MySQL, so the
	// two dialects of one service never meet in the same table.
	groups := map[string][]string{
		"sqlite": {"internal/mps/migrations", "internal/vod/migrations", "pkg/identity/migrations"},
		"mysql":  {"internal/mps/migrations-mysql", "internal/vod/migrations-mysql", "pkg/identity/migrations-mysql"},
	}
	for dialect, dirs := range groups {
		checkUniqueNames(t, root, dialect, dirs)
	}
}

func checkUniqueNames(t *testing.T, root, dialect string, dirs []string) {
	t.Helper()
	owner := map[string]string{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".sql") {
				continue
			}
			if prev, ok := owner[name]; ok {
				t.Errorf("%s: %s/%s is also a migration of %s; in a shared database the second service would skip it",
					dialect, dir, name, prev)
				continue
			}
			owner[name] = dir
		}
	}
}
