package contract

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// Docs holds the doc comments of Go struct fields, keyed by package path,
// type name and field name. The contract types carry their documentation
// as Go comments; this reads them so the generated documents and SDKs can
// show it.
type Docs struct {
	types  map[string]string // pkg.Type -> type doc
	fields map[string]string // pkg.Type.Field -> field doc
}

// LoadDocs parses the Go files of the given directories (relative to the
// module root) and collects the doc comments of every struct type and its
// fields. Test files are skipped.
func LoadDocs(moduleRoot string, dirs ...string) (*Docs, error) {
	module, err := modulePath(moduleRoot)
	if err != nil {
		return nil, err
	}
	d := &Docs{types: map[string]string{}, fields: map[string]string{}}
	fset := token.NewFileSet()
	for _, dir := range dirs {
		importPath := module
		if dir != "." && dir != "" {
			importPath = module + "/" + filepath.ToSlash(dir)
		}
		entries, err := os.ReadDir(filepath.Join(moduleRoot, dir))
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, filepath.Join(moduleRoot, dir, name), nil, parser.ParseComments)
			if err != nil {
				return nil, fmt.Errorf("contract: parse %s/%s: %w", dir, name, err)
			}
			for _, decl := range file.Decls {
				gen, ok := decl.(*ast.GenDecl)
				if !ok || gen.Tok != token.TYPE {
					continue
				}
				for _, spec := range gen.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					typeKey := importPath + "." + ts.Name.Name
					if ts.Doc != nil {
						d.types[typeKey] = clean(ts.Doc.Text())
					} else if gen.Doc != nil {
						d.types[typeKey] = clean(gen.Doc.Text())
					}
					for _, field := range st.Fields.List {
						doc := ""
						if field.Doc != nil {
							doc = clean(field.Doc.Text())
						} else if field.Comment != nil {
							doc = clean(field.Comment.Text())
						}
						if doc == "" {
							continue
						}
						for _, n := range field.Names {
							d.fields[typeKey+"."+n.Name] = doc
						}
					}
				}
			}
		}
	}
	return d, nil
}

// Field returns the doc comment of a struct field.
func (d *Docs) Field(t reflect.Type, field string) string {
	if d == nil || t.PkgPath() == "" {
		return ""
	}
	return d.fields[t.PkgPath()+"."+t.Name()+"."+field]
}

// Type returns the doc comment of a named type.
func (d *Docs) Type(t reflect.Type) string {
	if d == nil || t.PkgPath() == "" {
		return ""
	}
	return d.types[t.PkgPath()+"."+t.Name()]
}

func clean(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// modulePath reads the module path from go.mod.
func modulePath(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module ")), nil
		}
	}
	return "", fmt.Errorf("contract: no module line in %s/go.mod", root)
}

// ModuleRoot walks up from dir to the directory that holds go.mod.
func ModuleRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(abs, "go.mod")); err == nil {
			return abs, nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", fmt.Errorf("contract: go.mod not found above %s", dir)
		}
		abs = parent
	}
}
