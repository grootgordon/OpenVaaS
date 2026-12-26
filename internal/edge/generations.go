package edge

import (
	"path"
	"sort"
	"strings"
	"sync"
)

// generations holds the purge generation per domain and path node. The
// openresty cache key embeds the generation chain of a key path, so a
// bump invalidates exactly the objects at or below the bumped node. The
// empty path means the whole domain.
type generations struct {
	mu sync.Mutex
	m  map[string]map[string]uint64
}

func newGenerations(m map[string]map[string]uint64) *generations {
	if m == nil {
		m = map[string]map[string]uint64{}
	}
	return &generations{m: m}
}

// bump increments the generation of domain at path. The path is
// normalized the way the control plane stores it: a leading slash and
// lexically cleaned ("" means the whole domain).
func (g *generations) bump(domain, objectPath string) {
	key := normalizeGenerationPath(objectPath)
	g.mu.Lock()
	defer g.mu.Unlock()
	dm, ok := g.m[domain]
	if !ok {
		dm = map[string]uint64{}
		g.m[domain] = dm
	}
	dm[key]++
}

// snapshot returns a copy of the generations, suitable for JSON.
func (g *generations) snapshot() map[string]map[string]uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make(map[string]map[string]uint64, len(g.m))
	for d, m := range g.m {
		cm := make(map[string]uint64, len(m))
		for k, v := range m {
			cm[k] = v
		}
		out[d] = cm
	}
	return out
}

// normalizeGenerationPath turns an object path into a generation key:
// leading slash, lexically cleaned, "" for the whole domain.
func normalizeGenerationPath(objectPath string) string {
	p := strings.TrimSpace(objectPath)
	if p == "" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return path.Clean(p)
}

// taskTargetNames returns the lower cased domain names a task applies
// to, in table order for "*", so task execution over the generations map
// is deterministic.
func taskTargetNames(table *domainTable, domainName string) []string {
	if domainName == "*" {
		names := make([]string, 0, len(table.list))
		for _, d := range table.list {
			names = append(names, d.name)
		}
		sort.Strings(names)
		return names
	}
	d := table.byName[strings.ToLower(domainName)]
	if d == nil {
		return nil
	}
	return []string{d.name}
}
