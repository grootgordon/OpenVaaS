package openapi

import (
	"encoding"
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Parameter binding.
//
// Alibaba Cloud RPC APIs pass every parameter as a flat string. Complex values
// use dotted paths (Outputs.1.TemplateId=...) and newer APIs also accept a
// JSON string for a whole structure. The binder turns the flat parameter set
// into a tree and then decodes that tree into a Go struct:
//
//   - leaf string -> scalar field (string/int/bool/float/time)
//   - leaf string -> struct/slice/map field: parsed as JSON
//   - children with integer keys -> slice
//   - children with named keys   -> struct (matched by json tag, case-insensitive)
//     or map[string]T
//
// Struct fields are matched by their `json` tag name, falling back to the
// field name. Unknown parameters are ignored; fields tagged
// `validate:"required"` must be present.

type paramNode struct {
	name     string
	leaf     string
	isLeaf   bool
	children map[string]*paramNode
}

func newParamNode(name string) *paramNode {
	return &paramNode{name: name, children: map[string]*paramNode{}}
}

func buildParamTree(params map[string][]string, isCommon func(string) bool) (*paramNode, error) {
	root := newParamNode("")
	for key, vals := range params {
		if isCommon(key) || len(vals) == 0 {
			continue
		}
		parts := strings.Split(key, ".")
		cur := root
		for i, p := range parts {
			if p == "" {
				return nil, InvalidParameter("parameter name %q is not valid", key)
			}
			if cur.isLeaf {
				return nil, InvalidParameter("parameter %q conflicts with %q", key, cur.name)
			}
			child, ok := cur.children[p]
			if !ok {
				child = newParamNode(strings.Join(parts[:i+1], "."))
				cur.children[p] = child
			}
			if i == len(parts)-1 {
				if len(child.children) > 0 {
					return nil, InvalidParameter("parameter %q conflicts with its sub-parameters", key)
				}
				child.isLeaf = true
				child.leaf = vals[0]
			}
			cur = child
		}
	}
	return root, nil
}

func (n *paramNode) child(name string) *paramNode {
	if c, ok := n.children[name]; ok {
		return c
	}
	for k, c := range n.children {
		if strings.EqualFold(k, name) {
			return c
		}
	}
	return nil
}

// arrayKeys returns the children keys sorted numerically, or ok=false when
// the node is not shaped like an array.
func (n *paramNode) arrayKeys() ([]string, bool) {
	type ik struct {
		i int
		k string
	}
	items := make([]ik, 0, len(n.children))
	for k := range n.children {
		i, err := strconv.Atoi(k)
		if err != nil || i < 1 {
			return nil, false
		}
		items = append(items, ik{i, k})
	}
	sort.Slice(items, func(a, b int) bool { return items[a].i < items[b].i })
	keys := make([]string, len(items))
	for i, it := range items {
		keys[i] = it.k
	}
	return keys, true
}

func fieldParamName(f reflect.StructField) string {
	tag := f.Tag.Get("json")
	if tag == "" {
		return f.Name
	}
	name := strings.Split(tag, ",")[0]
	if name == "-" {
		return ""
	}
	if name == "" {
		return f.Name
	}
	return name
}

var timeType = reflect.TypeOf(time.Time{})

func decodeNode(n *paramNode, v reflect.Value) error {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			if !v.CanSet() {
				return InvalidParameter("parameter %q cannot be set", n.name)
			}
			v.Set(reflect.New(v.Type().Elem()))
		}
		v = v.Elem()
	}
	if n.isLeaf {
		return decodeLeaf(n, v)
	}
	if len(n.children) == 0 {
		return nil
	}
	switch v.Kind() {
	case reflect.Slice:
		keys, ok := n.arrayKeys()
		if !ok {
			return InvalidParameter("parameter %q must be an array; use %s.1, %s.2, ...", n.name, n.name, n.name)
		}
		out := reflect.MakeSlice(v.Type(), len(keys), len(keys))
		for i, k := range keys {
			if err := decodeNode(n.children[k], out.Index(i)); err != nil {
				return err
			}
		}
		v.Set(out)
	case reflect.Struct:
		if v.Type() == timeType {
			return InvalidParameter("parameter %q must be a timestamp string", n.name)
		}
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" || f.Anonymous {
				continue
			}
			name := fieldParamName(f)
			if name == "" {
				continue
			}
			c := n.child(name)
			if c == nil {
				continue
			}
			if err := decodeNode(c, v.Field(i)); err != nil {
				return err
			}
		}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return InvalidParameter("parameter %q must be a map with string keys", n.name)
		}
		if v.IsNil() {
			v.Set(reflect.MakeMap(v.Type()))
		}
		for k, c := range n.children {
			ev := reflect.New(v.Type().Elem()).Elem()
			if err := decodeNode(c, ev); err != nil {
				return err
			}
			v.SetMapIndex(reflect.ValueOf(k).Convert(v.Type().Key()), ev)
		}
	case reflect.Interface:
		g, err := n.generic()
		if err != nil {
			return err
		}
		if g != nil {
			v.Set(reflect.ValueOf(g))
		}
	default:
		return InvalidParameter("parameter %q has an unexpected structure", n.name)
	}
	return nil
}

var timeLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

func decodeLeaf(n *paramNode, v reflect.Value) error {
	s := n.leaf
	if v.Type() == timeType {
		for _, layout := range timeLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				v.Set(reflect.ValueOf(t.UTC()))
				return nil
			}
		}
		return InvalidParameter("parameter %q is not a valid timestamp: %q", n.name, s)
	}
	if v.CanAddr() {
		if u, ok := v.Addr().Interface().(json.Unmarshaler); ok {
			if err := u.UnmarshalJSON([]byte(s)); err == nil {
				return nil
			}
		}
		if u, ok := v.Addr().Interface().(encoding.TextUnmarshaler); ok {
			if err := u.UnmarshalText([]byte(s)); err != nil {
				return InvalidParameter("parameter %q is not valid: %v", n.name, err)
			}
			return nil
		}
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(s)
	case reflect.Bool:
		if s == "" {
			return nil
		}
		b, err := strconv.ParseBool(s)
		if err != nil {
			return InvalidParameter("parameter %q is not a valid boolean: %q", n.name, s)
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if s == "" {
			return nil
		}
		i, err := strconv.ParseInt(s, 10, v.Type().Bits())
		if err != nil {
			return InvalidParameter("parameter %q is not a valid integer: %q", n.name, s)
		}
		v.SetInt(i)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if s == "" {
			return nil
		}
		u, err := strconv.ParseUint(s, 10, v.Type().Bits())
		if err != nil {
			return InvalidParameter("parameter %q is not a valid unsigned integer: %q", n.name, s)
		}
		v.SetUint(u)
	case reflect.Float32, reflect.Float64:
		if s == "" {
			return nil
		}
		f, err := strconv.ParseFloat(s, v.Type().Bits())
		if err != nil {
			return InvalidParameter("parameter %q is not a valid number: %q", n.name, s)
		}
		v.SetFloat(f)
	case reflect.Slice, reflect.Struct, reflect.Map, reflect.Interface:
		var raw json.RawMessage
		if err := json.Unmarshal([]byte(s), &raw); err != nil {
			return InvalidParameter("parameter %q is not valid JSON: %v", n.name, err)
		}
		if v.Kind() == reflect.Interface {
			var g any
			if err := json.Unmarshal(raw, &g); err != nil {
				return InvalidParameter("parameter %q is not valid JSON: %v", n.name, err)
			}
			v.Set(reflect.ValueOf(g))
			return nil
		}
		if err := json.Unmarshal(raw, v.Addr().Interface()); err != nil {
			return InvalidParameter("parameter %q is not valid: %v", n.name, err)
		}
	default:
		return InvalidParameter("parameter %q has an unsupported type %s", n.name, v.Type())
	}
	return nil
}

func (n *paramNode) generic() (any, error) {
	if n.isLeaf {
		var g any
		if json.Unmarshal([]byte(n.leaf), &g) == nil {
			return g, nil
		}
		return n.leaf, nil
	}
	if len(n.children) == 0 {
		return nil, nil
	}
	if keys, ok := n.arrayKeys(); ok {
		arr := make([]any, 0, len(keys))
		for _, k := range keys {
			g, err := n.children[k].generic()
			if err != nil {
				return nil, err
			}
			arr = append(arr, g)
		}
		return arr, nil
	}
	m := make(map[string]any, len(n.children))
	for k, c := range n.children {
		g, err := c.generic()
		if err != nil {
			return nil, err
		}
		m[k] = g
	}
	return m, nil
}

func validateRequired(v reflect.Value, path string) error {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" || f.Anonymous {
			continue
		}
		if f.Tag.Get("validate") != "required" {
			continue
		}
		name := fieldParamName(f)
		if path != "" {
			name = path + "." + name
		}
		fv := v.Field(i)
		if fv.IsZero() {
			return MissingParameter(name)
		}
	}
	return nil
}

// Bind decodes request parameters into dst, which must be a non-nil pointer to
// a struct. It returns an *Error on failure.
func (r *Request) Bind(dst any) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return InternalError("Bind target must be a non-nil pointer to struct")
	}
	tree, err := buildParamTree(r.Params, IsCommonParam)
	if err != nil {
		return err
	}
	elem := rv.Elem()
	if err := decodeNode(tree, elem); err != nil {
		return err
	}
	return validateRequired(elem, "")
}

// Has reports whether a parameter was supplied (non-empty).
func (r *Request) Has(name string) bool {
	v, ok := r.Params[name]
	return ok && len(v) > 0 && v[0] != ""
}

// String returns a scalar parameter or "".
func (r *Request) String(name string) string { return r.Params.Get(name) }

// StringDefault returns a scalar parameter or def when absent/empty.
func (r *Request) StringDefault(name, def string) string {
	if s := r.Params.Get(name); s != "" {
		return s
	}
	return def
}

// Int64 parses an integer parameter.
func (r *Request) Int64(name string) (int64, error) {
	s := r.Params.Get(name)
	if s == "" {
		return 0, nil
	}
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, InvalidParameter("parameter %q is not a valid integer: %q", name, s)
	}
	return i, nil
}

// Int64Default parses an integer parameter or returns def when absent/empty.
func (r *Request) Int64Default(name string, def int64) (int64, error) {
	if r.Params.Get(name) == "" {
		return def, nil
	}
	return r.Int64(name)
}

// Bool parses a boolean parameter.
func (r *Request) Bool(name string) (bool, error) {
	s := r.Params.Get(name)
	if s == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(s)
	if err != nil {
		return false, InvalidParameter("parameter %q is not a valid boolean: %q", name, s)
	}
	return b, nil
}

// BoolDefault parses a boolean parameter or returns def when absent/empty.
func (r *Request) BoolDefault(name string, def bool) (bool, error) {
	if r.Params.Get(name) == "" {
		return def, nil
	}
	return r.Bool(name)
}

// Time parses a timestamp parameter.
func (r *Request) Time(name string) (time.Time, error) {
	s := r.Params.Get(name)
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, InvalidParameter("parameter %q is not a valid timestamp: %q", name, s)
}

// Strings returns a repeated parameter. It accepts Name.1/Name.2 style (in
// index order), a single value, a comma separated list, or a JSON array.
func (r *Request) Strings(name string) ([]string, error) {
	var out []string
	if vals, ok := r.Params[name]; ok && len(vals) > 0 {
		s := vals[0]
		if strings.HasPrefix(strings.TrimSpace(s), "[") {
			if err := json.Unmarshal([]byte(s), &out); err != nil {
				return nil, InvalidParameter("parameter %q is not a valid JSON array: %v", name, err)
			}
			return out, nil
		}
		if s != "" {
			out = append(out, s)
		}
	}
	type indexed struct {
		idx int
		val string
	}
	var items []indexed
	for k, vals := range r.Params {
		if !strings.HasPrefix(k, name+".") || len(vals) == 0 {
			continue
		}
		idx, err := strconv.Atoi(k[len(name)+1:])
		if err != nil || vals[0] == "" {
			continue
		}
		items = append(items, indexed{idx, vals[0]})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].idx < items[j].idx })
	for _, it := range items {
		out = append(out, it.val)
	}
	return out, nil
}
