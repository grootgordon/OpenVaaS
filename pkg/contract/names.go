package contract

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// Names maps the contract's type names ("mps.Job", "ffmpeg.Video") to the
// names generated code uses. A bare name (Job, Video) is used when it is
// unique; otherwise every type with that bare name is prefixed with its
// package (MpsTranscodeTemplate, FfmpegTranscodeTemplate).
type Names struct {
	byContract map[string]string
	used       map[string]string // generated name -> contract name
}

// NewNames allocates the generated names of a document's types. Request
// and response types of an action are named <Action>Request and
// <Action>Response.
func NewNames(doc *Document) *Names {
	n := &Names{byContract: map[string]string{}, used: map[string]string{}}
	bare := map[string]int{}
	for name := range doc.Types {
		bare[bareName(name)]++
	}
	for name := range doc.Types {
		gen := bareName(name)
		if bare[gen] > 1 {
			gen = exported(pkgOf(name)) + exported(gen)
		}
		n.byContract[name] = gen
		n.used[gen] = name
	}
	for _, a := range doc.Actions {
		for _, suffix := range []string{"Request", "Response"} {
			gen := a.Name + suffix
			if other, ok := n.used[gen]; ok {
				panic(fmt.Sprintf("contract: generated name %s is used by both %s and the %s of %s", gen, other, suffix, a.Name))
			}
			n.used[gen] = a.Name + "." + suffix
		}
	}
	return n
}

// Type returns the generated name of a contract type.
func (n *Names) Type(contractName string) string {
	if gen, ok := n.byContract[contractName]; ok {
		return gen
	}
	return exported(bareName(contractName))
}

// Root returns the generated name of an action's request or response type.
func (n *Names) Root(action, suffix string) string { return action + suffix }

// Sorted returns the contract type names in a stable order.
func (d *Document) SortedTypes() []string {
	out := make([]string, 0, len(d.Types))
	for name := range d.Types {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func pkgOf(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[:i]
	}
	return ""
}

func bareName(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i+1:]
	}
	return name
}

// lowerCamel turns a name into lowerCamelCase, treating an acronym as one
// word: URL -> url, JobId -> jobId, URLPath -> urlPath.
func lowerCamel(s string) string {
	r := []rune(s)
	i := 0
	for i < len(r) && unicode.IsUpper(r[i]) {
		i++
	}
	switch {
	case i == 0:
		return s
	case i == len(r):
		return strings.ToLower(s)
	case i > 1:
		i-- // the last upper case letter starts the next word
	}
	for j := 0; j < i; j++ {
		r[j] = unicode.ToLower(r[j])
	}
	return string(r)
}

func exported(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// Describe renders a type for humans: the scalar name, `X[]` for arrays,
// `map<string, X>` for maps, the generated name of a named object and an
// inline `{a: T, b: T}` for anonymous ones (to a limited depth).
func (d *Document) Describe(t Type, depth int) string {
	if t.Ref {
		return d.Names().Type(t.Name)
	}
	if t.Nullable {
		return d.Describe(withoutNullable(t), depth) + " | null"
	}
	switch t.Kind {
	case "string":
		return "string"
	case "int":
		return "integer"
	case "number":
		return "number"
	case "bool":
		return "boolean"
	case "time":
		return "time"
	case "flexint":
		return "integer | string"
	case "any":
		return "any"
	case "array":
		if t.Item == nil {
			return "any[]"
		}
		return d.Describe(*t.Item, depth) + "[]"
	case "map":
		if t.Item == nil {
			return "map<string, any>"
		}
		return "map<string, " + d.Describe(*t.Item, depth) + ">"
	case "object":
		if t.Name != "" {
			return d.Names().Type(t.Name)
		}
		if depth >= 2 || len(t.Fields) == 0 {
			return "object"
		}
		parts := make([]string, 0, len(t.Fields))
		for _, f := range t.Fields {
			parts = append(parts, f.Name+": "+d.Describe(f.Type, depth+1))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "any"
}

func withoutNullable(t Type) Type {
	t.Nullable = false
	return t
}

// Names returns the name allocator of the document (cached per call site
// through a small memo on the document).
func (d *Document) Names() *Names {
	if d.names == nil {
		d.names = NewNames(d)
	}
	return d.names
}

// Row is one parameter of an action as it appears on the wire.
type Row struct {
	Name     string
	Type     Type
	Required bool
	Doc      string
	Wire     string
}

// Rows expands the request fields into the flat parameter names the
// protocol uses: objects become `Input.Bucket`, everything else is one
// row. Nested expansion stops after two levels.
func (d *Document) Rows(fields []Field) []Row {
	var out []Row
	d.appendRows(&out, "", fields, 0)
	return out
}

func (d *Document) appendRows(out *[]Row, prefix string, fields []Field, depth int) {
	for _, f := range fields {
		name := prefix + f.Name
		if f.Type.Kind == "object" && depth < 2 {
			def := d.Resolve(f.Type)
			if len(def.Fields) > 0 {
				d.appendRows(out, name+".", def.Fields, depth+1)
				continue
			}
		}
		*out = append(*out, Row{Name: name, Type: f.Type, Required: f.Required, Doc: f.Doc, Wire: f.Wire})
	}
}
