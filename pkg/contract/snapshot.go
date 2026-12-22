package contract

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Snapshot renders the document as the JSON committed next to the code.
// It is stable: actions are sorted by name and fields keep their
// declaration order.
func Snapshot(doc *Document) ([]byte, error) {
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// ParseSnapshot reads a snapshot produced by Snapshot.
func ParseSnapshot(raw []byte) (*Document, error) {
	var doc Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// Diff lists the structural differences between two versions of a
// contract: actions and fields that were added, removed or changed. Doc
// comments are not compared.
func Diff(old, new *Document) []string {
	var out []string
	oldActions := map[string]Action{}
	for _, a := range old.Actions {
		oldActions[a.Name] = a
	}
	newActions := map[string]Action{}
	for _, a := range new.Actions {
		newActions[a.Name] = a
	}
	for name := range newActions {
		if _, ok := oldActions[name]; !ok {
			out = append(out, fmt.Sprintf("action %s added", name))
		}
	}
	for name, a := range oldActions {
		b, ok := newActions[name]
		if !ok {
			out = append(out, fmt.Sprintf("action %s removed", name))
			continue
		}
		if a.Auth != b.Auth || a.Version != b.Version {
			out = append(out, fmt.Sprintf("action %s: auth/version changed (%s/%s -> %s/%s)", name, a.Auth, a.Version, b.Auth, b.Version))
		}
		out = append(out, diffFields(name+" request", a.Request, b.Request)...)
		out = append(out, diffFields(name+" response", a.Response, b.Response)...)
	}
	for name := range new.Types {
		if _, ok := old.Types[name]; !ok {
			out = append(out, fmt.Sprintf("type %s added", name))
		}
	}
	for name, a := range old.Types {
		b, ok := new.Types[name]
		if !ok {
			out = append(out, fmt.Sprintf("type %s removed", name))
			continue
		}
		if a, b := typeKey(a), typeKey(b); a != b {
			out = append(out, fmt.Sprintf("type %s changed: %s -> %s", name, a, b))
		}
	}
	sort.Strings(out)
	return out
}

func diffFields(what string, old, new []Field) []string {
	var out []string
	oldByName := map[string]Field{}
	for _, f := range old {
		oldByName[f.Name] = f
	}
	newByName := map[string]Field{}
	for _, f := range new {
		newByName[f.Name] = f
	}
	for name := range newByName {
		if _, ok := oldByName[name]; !ok {
			out = append(out, fmt.Sprintf("%s: field %s added", what, name))
		}
	}
	for name, f := range oldByName {
		g, ok := newByName[name]
		if !ok {
			out = append(out, fmt.Sprintf("%s: field %s removed", what, name))
			continue
		}
		if f.Required != g.Required {
			out = append(out, fmt.Sprintf("%s: field %s required %v -> %v", what, name, f.Required, g.Required))
		}
		if a, b := typeKey(f.Type), typeKey(g.Type); a != b {
			out = append(out, fmt.Sprintf("%s: field %s type %s -> %s", what, name, a, b))
		}
	}
	return out
}

// typeKey is a compact, comparable rendering of a type.
func typeKey(t Type) string {
	var b strings.Builder
	writeTypeKey(&b, t)
	return b.String()
}

func writeTypeKey(b *strings.Builder, t Type) {
	if t.Ref {
		b.WriteString("ref:")
		b.WriteString(t.Name)
		return
	}
	b.WriteString(t.Kind)
	if t.Nullable {
		b.WriteString("?")
	}
	switch t.Kind {
	case "object":
		b.WriteString("{")
		for i, f := range t.Fields {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(f.Name)
			b.WriteString(":")
			writeTypeKey(b, f.Type)
		}
		b.WriteString("}")
	case "array", "map":
		b.WriteString("<")
		if t.Item != nil {
			writeTypeKey(b, *t.Item)
		}
		b.WriteString(">")
	}
}
