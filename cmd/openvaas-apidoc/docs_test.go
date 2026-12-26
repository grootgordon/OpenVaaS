package main

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/contract"
)

func TestDocsActionIndex(t *testing.T) {
	root, err := contract.ModuleRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "docs/api/API-ACTIONS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, indexMarkdown(registries())) {
		t.Error("docs/api/API-ACTIONS.md is stale. Run make gen")
	}
}

// Check the repository's inline Markdown links and ATX headings offline.
var (
	link        = regexp.MustCompile(`\]\(([^\s)]+)\)`)
	heading     = regexp.MustCompile(`^#{1,6}\s+(.+)$`)
	punctuation = regexp.MustCompile(`[^\p{L}\p{N}_ -]`)
	adrFile     = regexp.MustCompile(`^docs/adr/([0-9]{4})-[a-z0-9]+(-[a-z0-9]+)*\.md$`)
	adrStatus   = regexp.MustCompile(`(?m)^状态：(Proposed|Accepted|Rejected|Superseded)$`)
	adrDate     = regexp.MustCompile(`(?m)^日期：([0-9-]+)$`)
)

func TestDocsStructure(t *testing.T) {
	root, err := contract.ModuleRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	paths := []string{"README.md", "README.zh-CN.md", "AGENTS.md", "TODO.md", "llms.txt"}
	err = filepath.WalkDir("docs", func(filename string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && filepath.Ext(filename) == ".md" {
			paths = append(paths, filepath.ToSlash(filename))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	const home = "docs/README.md"
	const decisions = "docs/adr/README.md"
	anchors := map[string]bool{}
	links := map[string][]string{}
	ids := map[string]string{}
	for _, file := range paths {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if path.Dir(file) == "docs" && file != home {
			t.Errorf("%s: move this document into a topic directory", file)
		}
		if strings.HasPrefix(file, "docs/adr/") && file != decisions {
			checkADR(t, file, string(raw), ids)
		}
		fenced := false
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				fenced = !fenced
				continue
			}
			if fenced {
				continue
			}
			if m := heading.FindStringSubmatch(line); m != nil {
				slug := punctuation.ReplaceAllString(strings.ToLower(strings.TrimSpace(m[1])), "")
				anchors[file+"#"+strings.ReplaceAll(slug, " ", "-")] = true
			}
			for _, m := range link.FindAllStringSubmatch(line, -1) {
				links[file] = append(links[file], m[1])
			}
		}
	}
	indexed := map[string]bool{home: true}
	for file, targets := range links {
		for _, target := range targets {
			u, err := url.Parse(target)
			if err != nil {
				t.Errorf("%s: invalid link %q", file, target)
				continue
			}
			if u.IsAbs() || u.Host != "" {
				continue
			}
			dest := file
			if u.Path != "" {
				dest = path.Join(path.Dir(file), u.Path)
			}
			if !filepath.IsLocal(dest) {
				t.Errorf("%s: link outside repository %q", file, target)
				continue
			}
			if _, err := os.Stat(dest); err != nil {
				t.Errorf("%s: broken link %q", file, target)
				continue
			}
			if u.Fragment != "" && strings.HasSuffix(dest, ".md") && !anchors[dest+"#"+u.Fragment] {
				t.Errorf("%s: missing heading for %q", file, target)
			}
			if path.Dir(dest) == "docs/adr" && dest != decisions && file != decisions {
				continue // Each ADR must appear in the decision index.
			}
			if file == home || (file != dest && path.Base(file) == "README.md" && path.Dir(file) == path.Dir(dest)) {
				indexed[dest] = true
			}
		}
	}
	for _, file := range paths {
		if strings.HasPrefix(file, "docs/") && !indexed[file] {
			t.Errorf("%s: add a link from the documentation hub or its topic README", file)
		}
	}
}

func checkADR(t *testing.T, file, body string, ids map[string]string) {
	t.Helper()
	match := adrFile.FindStringSubmatch(file)
	if match == nil {
		t.Errorf("%s: expected NNNN-short-name.md", file)
		return
	}
	id := match[1]
	if id <= "0030" || ids[id] != "" {
		t.Errorf("%s: reserved or duplicate ADR number %s", file, id)
	}
	ids[id] = file
	if !strings.HasPrefix(body, "# "+id+" ") || !adrStatus.MatchString(body) {
		t.Errorf("%s: check the title and status against docs/adr/README.md", file)
	}
	d := adrDate.FindStringSubmatch(body)
	if d == nil {
		t.Errorf("%s: missing date", file)
	} else if _, err := time.Parse(time.DateOnly, d[1]); err != nil {
		t.Errorf("%s: %v", file, err)
	}
	for _, section := range []string{"背景", "决定", "影响"} {
		if !strings.Contains(body, "\n## "+section+"\n") {
			t.Errorf("%s: missing %s section", file, section)
		}
	}
}

// A request ID belongs on the response envelope. Adding it to every
// nested schema creates duplicate or nonexistent required properties.
func TestDocsOpenAPISchemas(t *testing.T) {
	root, err := contract.ModuleRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{"vod", "mps", "identity", "admin"} {
		t.Run(service, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join(root, "docs", "openapi", service+".openapi.json"))
			if err != nil {
				t.Fatal(err)
			}
			var spec map[string]any
			if err = json.Unmarshal(b, &spec); err != nil {
				t.Fatal(err)
			}
			var visit func(string, any)
			visit = func(location string, value any) {
				switch v := value.(type) {
				case map[string]any:
					if fields, ok := v["required"].([]any); ok {
						properties, _ := v["properties"].(map[string]any)
						seen := map[string]bool{}
						for _, field := range fields {
							key, ok := field.(string)
							if !ok || seen[key] || properties[key] == nil {
								t.Errorf("%s: duplicate or undefined required property %v", location, field)
							}
							seen[key] = true
						}
					}
					for name, child := range v {
						visit(location+"/"+name, child)
					}
				case []any:
					for _, item := range v {
						visit(location, item)
					}
				}
			}
			visit("", spec)
		})
	}
}
