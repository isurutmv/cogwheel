package openapi

import (
	"encoding/json"
	"mime/multipart"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Schema is a JSON Schema (2020-12, as OpenAPI 3.1 uses it).
type Schema struct {
	Ref                  string             `json:"$ref,omitempty"`
	Type                 any                `json:"type,omitempty"` // a name, or [name, "null"]
	Format               string             `json:"format,omitempty"`
	Description          string             `json:"description,omitempty"`
	Properties           map[string]*Schema `json:"properties,omitempty"`
	Required             []string           `json:"required,omitempty"`
	Items                *Schema            `json:"items,omitempty"`
	AdditionalProperties *Schema            `json:"additionalProperties,omitempty"`
	Enum                 []any              `json:"enum,omitempty"`
	MinLength            *int               `json:"minLength,omitempty"`
	MaxLength            *int               `json:"maxLength,omitempty"`
	Minimum              *float64           `json:"minimum,omitempty"`
	Maximum              *float64           `json:"maximum,omitempty"`
	MinItems             *int               `json:"minItems,omitempty"`
	MaxItems             *int               `json:"maxItems,omitempty"`
	Pattern              string             `json:"pattern,omitempty"`
}

var (
	timeType      = reflect.TypeFor[time.Time]()
	durationType  = reflect.TypeFor[time.Duration]()
	rawJSONType   = reflect.TypeFor[json.RawMessage]()
	fileType      = reflect.TypeFor[*multipart.FileHeader]()
	marshalerType = reflect.TypeFor[json.Marshaler]()
)

// schemas builds schemas for Go types, putting named structs in components.
type schemas struct {
	components map[string]*Schema
	names      map[reflect.Type]string
	building   map[reflect.Type]bool
}

func newSchemas() *schemas {
	return &schemas{components: map[string]*Schema{}, names: map[reflect.Type]string{}, building: map[reflect.Type]bool{}}
}

// name picks a component name for a named type: its name, or package and
// name when two packages use the same one.
func (s *schemas) name(t reflect.Type) string {
	if n, ok := s.names[t]; ok {
		return n
	}
	n := t.Name()
	if i := strings.IndexByte(n, '['); i >= 0 { // generic: Page[...]
		n = n[:i]
	}
	for other, used := range s.names {
		if used == n && other != t {
			pkg := t.PkgPath()
			n = pkg[strings.LastIndexByte(pkg, '/')+1:] + "." + n
			break
		}
	}
	s.names[t] = n
	return n
}

func ref(name string) *Schema { return &Schema{Ref: "#/components/schemas/" + name} }

func nullable(sc *Schema) *Schema {
	if sc.Ref != "" {
		return sc // a $ref can't carry a type; leave it
	}
	if name, ok := sc.Type.(string); ok {
		sc.Type = []string{name, "null"}
	}
	return sc
}

// of returns the schema of a Go type.
func (s *schemas) of(t reflect.Type) *Schema {
	if t == nil {
		return &Schema{}
	}
	switch t {
	case timeType:
		return &Schema{Type: "string", Format: "date-time"}
	case durationType:
		return &Schema{Type: "integer", Description: "nanoseconds"}
	case rawJSONType:
		return &Schema{}
	case fileType:
		return &Schema{Type: "string", Format: "binary"}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return nullable(s.of(t.Elem()))
	case reflect.Bool:
		return &Schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32:
		return &Schema{Type: "integer"}
	case reflect.Int64, reflect.Uint64:
		return &Schema{Type: "integer", Format: "int64"}
	case reflect.Float32, reflect.Float64:
		return &Schema{Type: "number"}
	case reflect.String:
		return &Schema{Type: "string"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return &Schema{Type: "string", Format: "byte"}
		}
		return &Schema{Type: "array", Items: s.of(t.Elem())}
	case reflect.Map:
		return &Schema{Type: "object", AdditionalProperties: s.of(t.Elem())}
	case reflect.Struct:
		if t.Implements(marshalerType) || reflect.PointerTo(t).Implements(marshalerType) {
			return s.marshaled(t)
		}
		if t.Name() == "" {
			return s.object(t, nil)
		}
		name := s.name(t)
		if _, done := s.components[name]; !done && !s.building[t] {
			s.building[t] = true
			s.components[name] = s.object(t, nil)
			delete(s.building, t)
		}
		return ref(name)
	}
	return &Schema{}
}

// marshaled describes a type with its own JSON form by marshaling its zero
// value (orm.JSON, nullable wrappers...).
func (s *schemas) marshaled(t reflect.Type) *Schema {
	raw, err := json.Marshal(reflect.New(t).Interface())
	if err != nil {
		return &Schema{}
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return &Schema{}
	}
	return fromValue(v)
}

// fromValue describes a decoded JSON value.
func fromValue(v any) *Schema {
	switch x := v.(type) {
	case nil:
		return &Schema{}
	case bool:
		return &Schema{Type: "boolean"}
	case float64:
		return &Schema{Type: "number"}
	case string:
		return &Schema{Type: "string"}
	case []any:
		if len(x) > 0 {
			return &Schema{Type: "array", Items: fromValue(x[0])}
		}
		return &Schema{Type: "array"}
	case map[string]any:
		sc := &Schema{Type: "object", Properties: map[string]*Schema{}}
		for k, e := range x {
			sc.Properties[k] = fromValue(e)
		}
		return sc
	}
	return &Schema{}
}

// field is a struct field as JSON or a request sees it.
type field struct {
	name     string
	in       string // "body", "query", "header" or "path"
	typ      reflect.Type
	rules    string
	each     string
	optional bool // omitempty
}

// fields lists a struct's fields, flattening embedded structs.
func fields(t reflect.Type) []field {
	var out []field
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Anonymous && f.Type.Kind() == reflect.Struct && f.Tag.Get("json") == "" {
			out = append(out, fields(f.Type)...)
			continue
		}
		if !f.IsExported() {
			continue
		}
		fd := field{typ: f.Type, rules: f.Tag.Get("validate"), each: f.Tag.Get("each"), in: "body"}
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case name == "-":
			continue
		case name != "":
			fd.name, fd.optional = name, strings.Contains(opts, "omitempty")
		case f.Tag.Get("form") != "":
			fd.name, _, _ = strings.Cut(f.Tag.Get("form"), ",")
		case f.Tag.Get("query") != "":
			fd.name, fd.in = f.Tag.Get("query"), "query"
		case f.Tag.Get("header") != "":
			fd.name, fd.in = f.Tag.Get("header"), "header"
		case f.Tag.Get("param") != "":
			fd.name, fd.in = f.Tag.Get("param"), "path"
		default:
			fd.name = f.Name
		}
		if fd.name == "-" {
			continue
		}
		out = append(out, fd)
	}
	return out
}

// object builds the schema of a struct; only, when set, picks fields by where
// they come from.
func (s *schemas) object(t reflect.Type, only func(field) bool) *Schema {
	sc := &Schema{Type: "object", Properties: map[string]*Schema{}}
	for _, f := range fields(t) {
		if only != nil && !only(f) {
			continue
		}
		prop := s.of(f.typ)
		required := applyRules(prop, f.typ, f.rules, f.each)
		sc.Properties[f.name] = prop
		if required {
			sc.Required = append(sc.Required, f.name)
		}
		if hasRule(f.rules, "confirmed") {
			sc.Properties[f.name+"_confirmation"] = s.of(f.typ)
			if required {
				sc.Required = append(sc.Required, f.name+"_confirmation")
			}
		}
	}
	return sc
}

type ruleSpec struct {
	name   string
	params []string
}

// parseRules splits "required|max:255|in:a,b"; regex takes the rest.
func parseRules(s string) []ruleSpec {
	var out []ruleSpec
	for rest := s; rest != ""; {
		var part string
		if name, _, _ := strings.Cut(rest, ":"); name == "regex" || name == "not_regex" {
			part, rest = rest, ""
		} else {
			part, rest, _ = strings.Cut(rest, "|")
		}
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, p, ok := strings.Cut(part, ":")
		r := ruleSpec{name: n}
		if ok {
			if n == "regex" || n == "not_regex" {
				r.params = []string{p}
			} else {
				r.params = strings.Split(p, ",")
			}
		}
		out = append(out, r)
	}
	return out
}

func hasRule(rules, name string) bool {
	for _, r := range parseRules(rules) {
		if r.name == name {
			return true
		}
	}
	return false
}

var regexDelims = regexp.MustCompile(`^/(.*)/[a-zA-Z]*$`)

// applyRules adds what validation rules say about a field to its schema, and
// reports whether the field is required.
func applyRules(sc *Schema, t reflect.Type, rules, each string) (required bool) {
	if sc.Ref != "" { // a struct: only whether it's required applies
		return hasRule(rules, "required")
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	kind := "string"
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		kind = "number"
	case reflect.Slice, reflect.Array, reflect.Map:
		kind = "array"
	}
	num := func(p string) (float64, bool) {
		f, err := strconv.ParseFloat(p, 64)
		return f, err == nil
	}
	size := func(min, max *float64) {
		switch kind {
		case "number":
			sc.Minimum, sc.Maximum = min, max
		case "array":
			if min != nil {
				sc.MinItems = intPtr(*min)
			}
			if max != nil {
				sc.MaxItems = intPtr(*max)
			}
		default:
			if min != nil {
				sc.MinLength = intPtr(*min)
			}
			if max != nil {
				sc.MaxLength = intPtr(*max)
			}
		}
	}
	for _, r := range parseRules(rules) {
		p0 := ""
		if len(r.params) > 0 {
			p0 = r.params[0]
		}
		switch r.name {
		case "required", "accepted":
			required = true
		case "nullable":
			nullable(sc)
		case "email":
			sc.Format = "email"
		case "url", "active_url":
			sc.Format = "uri"
		case "uuid":
			sc.Format = "uuid"
		case "ulid":
			sc.Pattern = "^[0-9A-HJKMNP-TV-Z]{26}$"
		case "ip", "ipv4":
			sc.Format = "ipv4"
		case "ipv6":
			sc.Format = "ipv6"
		case "date":
			if sc.Format == "" {
				sc.Format = "date"
			}
		case "integer", "numeric", "digits":
			if kind == "string" && sc.Pattern == "" {
				sc.Pattern = `^-?[0-9]+(\.[0-9]+)?$`
			}
		case "min":
			if v, ok := num(p0); ok {
				size(&v, nil)
			}
		case "max":
			if v, ok := num(p0); ok {
				size(nil, &v)
			}
		case "size":
			if v, ok := num(p0); ok {
				size(&v, &v)
			}
		case "between":
			if len(r.params) == 2 {
				lo, ok1 := num(r.params[0])
				hi, ok2 := num(r.params[1])
				if ok1 && ok2 {
					size(&lo, &hi)
				}
			}
		case "in":
			sc.Enum = nil
			for _, p := range r.params {
				if kind == "number" {
					if v, ok := num(p); ok {
						sc.Enum = append(sc.Enum, v)
						continue
					}
				}
				sc.Enum = append(sc.Enum, p)
			}
		case "regex":
			if m := regexDelims.FindStringSubmatch(p0); m != nil {
				sc.Pattern = m[1]
			}
		}
	}
	if each != "" && sc.Items != nil {
		applyRules(sc.Items, t.Elem(), each, "")
	}
	return required
}

func intPtr(f float64) *int {
	n := int(f)
	return &n
}
