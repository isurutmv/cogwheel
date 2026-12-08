package validation

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/internal/naming"
)

// Hooks a validated struct can implement (on its pointer type):
type (
	// Ruler supplies rules computed at run time; they replace the tag rules of
	// the fields they name. Use it for rules that need request data:
	//
	//	func (r *UpdateUser) Rules(ctx context.Context) map[string]string {
	//		return map[string]string{"email": "required|email|unique:users,email," + strconv.Itoa(r.ID)}
	//	}
	Ruler interface {
		Rules(ctx context.Context) map[string]string
	}
	// Messager customizes messages, keyed by "field.rule" or "rule".
	Messager interface {
		Messages() map[string]string
	}
	// Attributer names fields in messages: {"email": "email address"}.
	Attributer interface {
		Attributes() map[string]string
	}
	// Afterer runs after the rules, for checks that span several fields.
	Afterer interface {
		After(ctx context.Context, errs *Errors)
	}
)

type rule struct {
	name   string
	params []string
	def    ruleDef
	err    error
}

type fieldMeta struct {
	index   []int
	key     string
	label   string
	rules   []rule
	each    []rule
	numeric bool
	pointer bool
	scalar  bool // number or bool: never empty, but required rejects zero
	nested  *typeMeta
	sliceOf *typeMeta // slice of structs
}

type typeMeta struct {
	fields []fieldMeta
}

var (
	metaCache  sync.Map // reflect.Type -> *typeMeta
	parseCache sync.Map // rule string -> []rule
	timeType   = reflect.TypeFor[time.Time]()
	fileType   = reflect.TypeFor[*multipart.FileHeader]()
)

// parseRules splits "required|max:255|in:a,b" into rules. regex and not_regex
// take the rest of the string, so they must come last when the pattern contains |.
func parseRules(s string) []rule {
	if s == "" {
		return nil
	}
	if cached, ok := parseCache.Load(s); ok {
		return cached.([]rule)
	}
	var out []rule
	rest := s
	for rest != "" {
		var part string
		name, _, _ := strings.Cut(rest, ":")
		if name == "regex" || name == "not_regex" {
			part, rest = rest, ""
		} else {
			part, rest, _ = strings.Cut(rest, "|")
		}
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, p, hasParams := strings.Cut(part, ":")
		r := rule{name: n}
		if hasParams {
			if n == "regex" || n == "not_regex" {
				r.params = []string{p}
			} else {
				r.params = strings.Split(p, ",")
			}
		}
		def, ok := lookupRule(n)
		if !ok {
			r.err = fmt.Errorf("validation: unknown rule %q", n)
		}
		r.def = def
		out = append(out, r)
	}
	parseCache.Store(s, out)
	return out
}

func hasRule(rules []rule, names ...string) bool {
	for _, r := range rules {
		for _, n := range names {
			if r.name == n {
				return true
			}
		}
	}
	return false
}

// inputName picks the key a field is reported under.
func inputName(f reflect.StructField) string {
	for _, tag := range []string{"json", "form", "query", "param"} {
		if v, ok := f.Tag.Lookup(tag); ok {
			name := strings.Split(v, ",")[0]
			if name != "" && name != "-" {
				return name
			}
		}
	}
	return naming.Snake(f.Name)
}

func metaFor(t reflect.Type) *typeMeta {
	if m, ok := metaCache.Load(t); ok {
		return m.(*typeMeta)
	}
	m := &typeMeta{}
	metaCache.Store(t, m) // break cycles in self-referencing types
	m.fields = collect(t, nil)
	return m
}

func collect(t reflect.Type, parent []int) []fieldMeta {
	var out []fieldMeta
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		idx := make([]int, len(parent)+1)
		copy(idx, parent)
		idx[len(parent)] = i
		if sf.Anonymous && sf.Type.Kind() == reflect.Struct && sf.Tag.Get("validate") == "" {
			out = append(out, collect(sf.Type, idx)...)
			continue
		}
		if !sf.IsExported() {
			continue
		}
		fm := fieldMeta{
			index: idx,
			key:   inputName(sf),
			label: sf.Tag.Get("label"),
			rules: parseRules(sf.Tag.Get("validate")),
			each:  parseRules(sf.Tag.Get("each")),
		}
		fm.numeric = hasRule(fm.rules, "numeric", "integer")
		ft := sf.Type
		if ft.Kind() == reflect.Pointer && ft != fileType {
			fm.pointer = true
			ft = ft.Elem()
		}
		switch ft.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64, reflect.Bool:
			fm.scalar = !fm.pointer
		case reflect.Struct:
			if ft != timeType && sf.Tag.Get("validate") != "-" {
				if nm := metaFor(ft); hasAnyRules(nm, ft) {
					fm.nested = nm
				}
			}
		case reflect.Slice:
			et := ft.Elem()
			if et.Kind() == reflect.Pointer {
				et = et.Elem()
			}
			if et.Kind() == reflect.Struct && et != timeType {
				if nm := metaFor(et); hasAnyRules(nm, et) {
					fm.sliceOf = nm
				}
			}
		}
		// Fields without rules are kept: cross-field rules look them up.
		out = append(out, fm)
	}
	return out
}

func hasAnyRules(m *typeMeta, t reflect.Type) bool {
	for _, f := range m.fields {
		if len(f.rules) > 0 || len(f.each) > 0 || f.nested != nil || f.sliceOf != nil {
			return true
		}
	}
	// Structs with After hooks count too.
	_, ok := reflect.New(t).Interface().(Afterer)
	return ok
}

// fieldValue returns a field's value with pointers removed, nil when missing.
func fieldValue(v reflect.Value) any {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		if v.Type() == fileType {
			return v.Interface()
		}
		v = v.Elem()
	}
	if !v.CanInterface() {
		return nil
	}
	return v.Interface()
}

// run holds the state of one validation call.
type run struct {
	ctx      context.Context
	errs     *Errors
	messages map[string]string
	attrs    map[string]string
	override map[string][]rule
}

func (r *run) label(key, explicit string) string {
	if explicit != "" {
		return explicit
	}
	if a, ok := r.attrs[key]; ok {
		return a
	}
	if t, ok := translate(r.ctx, "validation.attributes."+key); ok {
		return t
	}
	return strings.ReplaceAll(key, "_", " ")
}

// message builds the text for a failed rule.
func (r *run) message(f *Field, ru rule) string {
	key := ru.name
	if ru.def.sized {
		_, kind := size(f)
		key += "." + kind
	}
	msg, ok := r.messages[f.Key+"."+ru.name]
	if !ok {
		msg, ok = r.messages[ru.name]
	}
	if !ok {
		msg, ok = translate(r.ctx, "validation."+key)
	}
	if !ok {
		msg, ok = defaultMessage(key)
	}
	if !ok {
		msg, _ = defaultMessage(ru.name)
	}
	if msg == "" {
		msg = "The :attribute field is invalid."
	}
	params := map[string]string{"attribute": f.Label, "values": strings.Join(ru.params, ", ")}
	for i, p := range ru.params {
		params[strconv.Itoa(i)] = p
	}
	p0 := func() string {
		if len(ru.params) > 0 {
			return ru.params[0]
		}
		return ""
	}
	switch ru.name {
	case "min", "digits_between":
		params["min"] = p0()
		if ru.name == "digits_between" && len(ru.params) > 1 {
			params["max"] = ru.params[1]
		}
	case "max":
		params["max"] = p0()
	case "between":
		params["min"] = p0()
		if len(ru.params) > 1 {
			params["max"] = ru.params[1]
		}
	case "size":
		params["size"] = p0()
	case "digits":
		params["digits"] = p0()
	case "gt", "gte", "lt", "lte":
		params["value"] = p0()
		if _, err := strconv.ParseFloat(p0(), 64); err != nil {
			if other, ok := f.Other(p0()); ok {
				n, _ := size(&Field{Value: other, numeric: f.numeric})
				params["value"] = strconv.FormatFloat(n, 'f', -1, 64)
			}
		}
	case "same", "different":
		params["other"] = r.label(p0(), "")
	case "required_if", "required_unless":
		params["other"] = r.label(p0(), "")
		if len(ru.params) > 1 {
			params["value"] = ru.params[1]
			params["values"] = strings.Join(ru.params[1:], ", ")
		}
	case "required_with", "required_without":
		labels := make([]string, len(ru.params))
		for i, p := range ru.params {
			labels[i] = r.label(p, "")
		}
		params["values"] = strings.Join(labels, " / ")
	case "before", "after", "before_or_equal", "after_or_equal":
		params["date"] = p0()
		if _, ok := f.Other(p0()); ok {
			params["date"] = r.label(p0(), "")
		}
	case "date_format":
		params["format"] = strings.Join(ru.params, ",")
	}
	return replace(msg, params)
}

// check runs rules against one value.
func (r *run) check(f *Field, rules []rule) error {
	empty := f.Empty()
	bail := hasRule(rules, "bail")
	for _, ru := range rules {
		if ru.err != nil {
			return fmt.Errorf("%w (on %s)", ru.err, f.Key)
		}
		if empty && !ru.def.implicit {
			continue
		}
		f.Params = ru.params
		ok, err := ru.def.fn(f)
		if err != nil {
			return err
		}
		if !ok {
			r.errs.Add(f.Key, r.message(f, ru))
			if bail || ru.name == "required" {
				return nil
			}
		}
	}
	return nil
}

func (r *run) validateStruct(rv reflect.Value, meta *typeMeta, prefix string) error {
	lookup := func(name string) (any, bool) {
		for i := range meta.fields {
			if meta.fields[i].key == name {
				return fieldValue(rv.FieldByIndex(meta.fields[i].index)), true
			}
		}
		return nil, false
	}
	for i := range meta.fields {
		fm := &meta.fields[i]
		fv := rv.FieldByIndex(fm.index)
		val := fieldValue(fv)
		key := prefix + fm.key
		rules := fm.rules
		if o, ok := r.override[key]; ok {
			rules = o
		}
		if len(rules) > 0 {
			f := &Field{Key: key, Name: fm.key, Label: r.label(key, fm.label), Value: val,
				zero: fm.scalar && fv.IsZero(), numeric: fm.numeric || hasRule(rules, "numeric", "integer"),
				lookup: lookup, ctx: r.ctx}
			if err := r.check(f, rules); err != nil {
				return err
			}
		}
		if val == nil {
			continue
		}
		if len(fm.each) > 0 {
			ev := reflect.ValueOf(val)
			if ev.Kind() == reflect.Slice || ev.Kind() == reflect.Array {
				for j := 0; j < ev.Len(); j++ {
					ek := key + "." + strconv.Itoa(j)
					f := &Field{Key: ek, Name: fm.key, Label: r.label(ek, r.label(key, fm.label)),
						Value: fieldValue(ev.Index(j)), numeric: hasRule(fm.each, "numeric", "integer"), lookup: lookup, ctx: r.ctx}
					if err := r.check(f, fm.each); err != nil {
						return err
					}
				}
			}
		}
		switch {
		case fm.nested != nil:
			if err := r.validateStruct(reflect.Indirect(fv), fm.nested, key+"."); err != nil {
				return err
			}
		case fm.sliceOf != nil:
			sv := reflect.Indirect(fv)
			for j := 0; j < sv.Len(); j++ {
				ev := sv.Index(j)
				if ev.Kind() == reflect.Pointer {
					if ev.IsNil() {
						continue
					}
					ev = ev.Elem()
				}
				if err := r.validateStruct(ev, fm.sliceOf, key+"."+strconv.Itoa(j)+"."); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

var errNotStruct = errors.New("validation: Struct needs a struct or a pointer to one")

// Struct validates v (a struct or pointer to one) with its `validate` and `each`
// tags and returns *Errors when anything fails. Other errors (an unknown rule, a
// database failure) are returned as they are.
func Struct(ctx context.Context, v any) error {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return errNotStruct
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return errNotStruct
	}
	r := &run{ctx: ctx, errs: NewErrors()}
	if m, ok := v.(Messager); ok {
		r.messages = m.Messages()
	}
	if a, ok := v.(Attributer); ok {
		r.attrs = a.Attributes()
	}
	if ru, ok := v.(Ruler); ok {
		r.override = map[string][]rule{}
		for k, s := range ru.Rules(ctx) {
			r.override[k] = parseRules(s)
		}
	}
	if err := r.validateStruct(rv, metaFor(rv.Type()), ""); err != nil {
		return err
	}
	if a, ok := v.(Afterer); ok {
		a.After(ctx, r.errs)
	}
	if r.errs.Any() {
		return r.errs
	}
	return nil
}

// Map validates loosely typed data, such as decoded JSON, against rules keyed by
// field. Keys may reach into nested maps and slices: "address.city", "tags.*".
func Map(ctx context.Context, data map[string]any, rules map[string]string, messages ...map[string]string) error {
	r := &run{ctx: ctx, errs: NewErrors()}
	if len(messages) > 0 {
		r.messages = messages[0]
	}
	keys := make([]string, 0, len(rules))
	for k := range rules {
		keys = append(keys, k)
	}
	sortStrings(keys)
	for _, pattern := range keys {
		rs := parseRules(rules[pattern])
		for _, m := range expand(data, pattern) {
			parent := m.parent
			name := m.key[strings.LastIndexByte(m.key, '.')+1:]
			f := &Field{Key: m.key, Name: name, Label: r.label(m.key, ""), Value: m.value,
				numeric: hasRule(rs, "numeric", "integer"), ctx: ctx,
				lookup: func(n string) (any, bool) { v, ok := parent[n]; return v, ok }}
			if err := r.check(f, rs); err != nil {
				return err
			}
		}
	}
	if r.errs.Any() {
		return r.errs
	}
	return nil
}

type match struct {
	key    string
	value  any
	parent map[string]any
}

// expand resolves a dotted key with * wildcards into concrete keys and values.
func expand(data map[string]any, pattern string) []match {
	parts := strings.Split(pattern, ".")
	var out []match
	var walk func(cur any, parent map[string]any, i int, key string)
	walk = func(cur any, parent map[string]any, i int, key string) {
		if i == len(parts) {
			out = append(out, match{key: key, value: cur, parent: parent})
			return
		}
		join := func(k string) string {
			if key == "" {
				return k
			}
			return key + "." + k
		}
		p := parts[i]
		switch c := cur.(type) {
		case map[string]any:
			if p == "*" {
				ks := make([]string, 0, len(c))
				for k := range c {
					ks = append(ks, k)
				}
				sortStrings(ks)
				for _, k := range ks {
					walk(c[k], c, i+1, join(k))
				}
				return
			}
			walk(c[p], c, i+1, join(p))
		case []any:
			if p == "*" {
				for j, e := range c {
					walk(e, parent, i+1, join(strconv.Itoa(j)))
				}
				return
			}
			if j, err := strconv.Atoi(p); err == nil && j >= 0 && j < len(c) {
				walk(c[j], parent, i+1, join(p))
				return
			}
			walk(nil, parent, len(parts), join(strings.Join(parts[i:], ".")))
		default:
			if p == "*" {
				return
			}
			walk(nil, parent, len(parts), join(strings.Join(parts[i:], ".")))
		}
	}
	walk(data, data, 0, "")
	return out
}

// Value validates a single value: validation.Value(ctx, "email", input, "required|email").
func Value(ctx context.Context, name string, value any, rules string) error {
	return Map(ctx, map[string]any{name: value}, map[string]string{name: rules})
}
