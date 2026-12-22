// Package contract turns the typed action registry of a service into a
// machine readable contract: every action with its parameters and its
// response fields, each field with a type, a required flag and the doc
// comment from the Go source. The OpenAPI document, the Markdown
// reference, the TypeScript types, the SDKs and the contract snapshot are
// all generated from it (DESIGN-PLATFORM.md 6.2), so the Go types stay the
// single source of truth.
package contract

import (
	"path"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// Type is the shape of a parameter or a response field.
type Type struct {
	// Kind is one of: string, int, number, bool, time, flexint, object,
	// array, map, any.
	Kind string `json:"kind"`
	// Name is the Go type name of a named type (for documentation and for
	// the generated type names).
	Name string `json:"name,omitempty"`
	// Ref marks a named object type that is defined once in
	// Document.Types instead of being repeated inline.
	Ref bool `json:"ref,omitempty"`
	// Fields are the properties of an object.
	Fields []Field `json:"fields,omitempty"`
	// Item is the element type of an array or the value type of a map.
	Item *Type `json:"item,omitempty"`
	// Nullable marks a pointer type.
	Nullable bool `json:"nullable,omitempty"`
}

// Field is one parameter or one response field.
type Field struct {
	Name     string `json:"name"`
	Required bool   `json:"required,omitempty"`
	Doc      string `json:"doc,omitempty"`
	Type     Type   `json:"type"`
	// Wire is a hint for clients on how the parameter is sent: "indexed"
	// lists are sent as Name.1, Name.2, ... (the server also accepts one
	// comma separated value); everything else is a plain form field, with
	// objects and arrays sent as JSON strings.
	Wire string `json:"wire,omitempty"`
}

// Action is one action of the contract.
type Action struct {
	Name     string  `json:"name"`
	Version  string  `json:"version"`
	Auth     string  `json:"auth"`
	Doc      string  `json:"doc"`
	Request  []Field `json:"request"`
	Response []Field `json:"response"`
}

// sdkResponse includes the RPC envelope for typed clients. Keep RequestId
// optional in client code so existing response literals and mocks still work.
func (a Action) sdkResponse() []Field {
	for _, field := range a.Response {
		if field.Name == "RequestId" {
			return a.Response
		}
	}
	return append(a.Response[:len(a.Response):len(a.Response)], Field{Name: "RequestId", Doc: "Request ID for tracing and support.", Type: Type{Kind: "string"}})
}

// Document is the contract of one service.
type Document struct {
	Service string   `json:"service"`
	Version string   `json:"version"`
	Actions []Action `json:"actions"`
	// Types holds every named object type the actions refer to, so that a
	// shared type (Job, Output, a template section) is written once.
	Types map[string]Type `json:"types,omitempty"`

	names *Names
}

// Resolve returns the definition of a referenced type.
func (d *Document) Resolve(t Type) Type {
	if !t.Ref {
		return t
	}
	if def, ok := d.Types[t.Name]; ok {
		return def
	}
	return t
}

// Action returns the named action.
func (d *Document) Action(name string) (Action, bool) {
	for _, a := range d.Actions {
		if a.Name == name {
			return a, true
		}
	}
	return Action{}, false
}

var (
	timeType     = reflect.TypeOf(time.Time{})
	flexIntType  = reflect.TypeOf(openapi.FlexInt64(0))
	rawMessageTy = reflect.TypeOf([]byte(nil))
)

// Build reflects over the typed actions of a server. docs may be nil, in
// which case fields carry no description.
func Build(srv *openapi.Server, docs *Docs) *Document {
	return build(srv, docs, false)
}

// BuildPublic reflects only typed actions available to regular users.
func BuildPublic(srv *openapi.Server, docs *Docs) *Document {
	return build(srv, docs, true)
}

// BuildIdentityAdmin describes the root view of shared identity actions.
// A root key must select an owner, whereas a user key carries its own scope.
func BuildIdentityAdmin(srv *openapi.Server, docs *Docs) *Document {
	doc := Build(srv, docs)
	doc.Service = "Admin"
	for i := range doc.Actions {
		a := &doc.Actions[i]
		if a.Auth != openapi.AuthUser.String() {
			continue
		}
		a.Auth = openapi.AuthRoot.String()
		for j := range a.Request {
			if a.Request[j].Name == "UserId" {
				a.Request[j].Required = true
			}
		}
	}
	return doc
}

func build(srv *openapi.Server, docs *Docs, publicOnly bool) *Document {
	doc := &Document{Service: srv.Service, Version: srv.Version, Types: map[string]Type{}}
	w := &walker{docs: docs, types: doc.Types}
	for _, a := range srv.Actions() {
		if a.Request == nil || a.Response == nil {
			continue // untyped action (not part of the contract yet)
		}
		if publicOnly && a.Auth != openapi.AuthUser {
			continue
		}
		action := Action{Name: a.Name, Version: a.Version, Auth: a.Auth.String(), Doc: a.Doc}
		w.request = true
		action.Request = w.rootFields(a.Request)
		if publicOnly && srv.Service == "Identity" {
			// The gateway derives ownership from the signing key for self-service.
			fields := action.Request[:0]
			for _, f := range action.Request {
				if f.Name == "UserId" {
					continue
				}
				fields = append(fields, f)
			}
			action.Request = fields
		}
		w.request = false
		action.Response = w.rootFields(a.Response)
		doc.Actions = append(doc.Actions, action)
	}
	sort.Slice(doc.Actions, func(i, j int) bool { return doc.Actions[i].Name < doc.Actions[j].Name })
	return doc
}

type walker struct {
	docs    *Docs
	types   map[string]Type
	request bool
}

// rootFields expands the request or response type of an action.
func (w *walker) rootFields(t reflect.Type) []Field {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	return w.fields(t, 0)
}

const maxDepth = 8

func (w *walker) fields(t reflect.Type, depth int) []Field {
	var out []Field
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" && !f.Anonymous { // unexported
			continue
		}
		name, opts := jsonName(f)
		if name == "-" {
			continue
		}
		if f.Anonymous {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && ft != timeType {
				// An embedded struct contributes its fields inline.
				out = append(out, w.fields(ft, depth)...)
				continue
			}
		}
		if name == "" {
			name = f.Name
		}
		field := Field{Name: name, Type: w.typeOf(f.Type, depth+1), Wire: f.Tag.Get("wire")}
		if w.docs != nil {
			field.Doc = w.docs.Field(t, f.Name)
		}
		if w.request {
			field.Required = f.Tag.Get("validate") == "required"
			// A request parameter that is absent is not null.
			field.Type.Nullable = false
		} else {
			// A response field is always present unless it is optional
			// (omitempty); only then can it be null.
			field.Required = !opts.omitempty && f.Type.Kind() != reflect.Slice && f.Type.Kind() != reflect.Map
			if !opts.omitempty {
				field.Type.Nullable = false
			}
		}
		out = append(out, field)
	}
	return out
}

// jsonName returns the JSON name of a field and its tag options.
func jsonName(f reflect.StructField) (string, tagOptions) {
	tag := f.Tag.Get("json")
	if tag == "" {
		return "", tagOptions{}
	}
	parts := strings.Split(tag, ",")
	opts := tagOptions{}
	for _, o := range parts[1:] {
		if o == "omitempty" {
			opts.omitempty = true
		}
	}
	return parts[0], opts
}

type tagOptions struct{ omitempty bool }

func (w *walker) typeOf(t reflect.Type, depth int) Type {
	if t == timeType {
		return Type{Kind: "time", Name: "time.Time"}
	}
	if t == flexIntType {
		return Type{Kind: "flexint", Name: "openapi.FlexInt64"}
	}
	if t == rawMessageTy {
		return Type{Kind: "any", Name: "json.RawMessage"}
	}
	if depth > maxDepth {
		return Type{Kind: "any", Name: t.String()}
	}
	switch t.Kind() {
	case reflect.Pointer:
		inner := w.typeOf(t.Elem(), depth)
		inner.Nullable = true
		return inner
	case reflect.String:
		return Type{Kind: "string", Name: named(t)}
	case reflect.Bool:
		return Type{Kind: "bool", Name: named(t)}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return Type{Kind: "int", Name: named(t)}
	case reflect.Float32, reflect.Float64:
		return Type{Kind: "number", Name: named(t)}
	case reflect.Slice, reflect.Array:
		item := w.typeOf(t.Elem(), depth+1)
		return Type{Kind: "array", Name: named(t), Item: &item}
	case reflect.Map:
		item := w.typeOf(t.Elem(), depth+1)
		return Type{Kind: "map", Name: named(t), Item: &item}
	case reflect.Interface:
		return Type{Kind: "any", Name: named(t)}
	case reflect.Struct:
		name := shortName(t)
		out := Type{Kind: "object", Name: name}
		if name == "" {
			out.Fields = w.fields(t, depth) // anonymous struct: inline
			return out
		}
		if _, ok := w.types[name]; ok {
			out.Ref = true // defined already (or being defined: a recursive type)
			return out
		}
		w.types[name] = out // placeholder, so a cycle resolves to a reference
		out.Fields = w.fields(t, depth)
		w.types[name] = out
		return out
	default:
		return Type{Kind: "any", Name: t.String()}
	}
}

// named returns the qualified Go name of a named type, "" for unnamed ones.
func named(t reflect.Type) string {
	if t.Name() == "" {
		return ""
	}
	if t.PkgPath() == "" {
		return t.Name()
	}
	return t.PkgPath() + "." + t.Name()
}

// shortName is the name a named type gets in the contract: the package's
// last path element and the type name, for example "mps.Job".
func shortName(t reflect.Type) string {
	if t.Name() == "" {
		return ""
	}
	pkg := path.Base(t.PkgPath())
	if pkg == "" || pkg == "." {
		return t.Name()
	}
	return pkg + "." + t.Name()
}
