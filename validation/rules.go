package validation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"net"
	"net/mail"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/isurutmv/cogwheel/clock"
)

// Field is the value a rule checks, with its rule parameters.
type Field struct {
	// Key is the full input key, e.g. "items.0.qty".
	Key string
	// Name is the last segment of Key.
	Name string
	// Label is the human name used in messages ("first name").
	Label string
	// Value is the field's value with pointers removed; nil when missing.
	Value any
	// Params are the rule's parameters: max:255 has Params ["255"].
	Params []string

	zero    bool // a non-pointer number or bool holding its zero value
	numeric bool // the field has a numeric or integer rule
	lookup  func(name string) (any, bool)
	ctx     context.Context
}

// Context returns the context passed to the validator.
func (f *Field) Context() context.Context { return f.ctx }

// Other returns a sibling field's value by input name, for cross-field rules.
func (f *Field) Other(name string) (any, bool) {
	if f.lookup == nil {
		return nil, false
	}
	return f.lookup(name)
}

// Empty reports whether the value is missing, blank or an empty collection.
func (f *Field) Empty() bool { return isEmpty(f.Value) }

// String returns the value as a string ("" for non-scalar values).
func (f *Field) String() string {
	s, _ := toString(f.Value)
	return s
}

// RuleFunc checks one field. Return an error only for failures unrelated to the
// input (a database that can't be reached); it aborts validation.
type RuleFunc func(f *Field) (bool, error)

type ruleDef struct {
	fn       RuleFunc
	implicit bool // runs even when the value is empty
	sized    bool // message key gets a .string/.numeric/.array/.file suffix
}

var (
	rulesMu  sync.RWMutex
	registry = map[string]ruleDef{}
)

// Register adds a custom rule usable in tags: validate:"required|slug".
// message is its default English message (placeholders: :attribute and :0, :1...
// for parameters, :values for all of them).
func Register(name string, fn RuleFunc, message string) {
	register(name, ruleDef{fn: fn}, message)
}

// RegisterImplicit adds a rule that also runs when the value is empty, like
// required.
func RegisterImplicit(name string, fn RuleFunc, message string) {
	register(name, ruleDef{fn: fn, implicit: true}, message)
}

func register(name string, def ruleDef, message string) {
	rulesMu.Lock()
	registry[name] = def
	rulesMu.Unlock()
	if message != "" {
		SetMessage(name, message)
	}
}

func lookupRule(name string) (ruleDef, bool) {
	rulesMu.RLock()
	defer rulesMu.RUnlock()
	d, ok := registry[name]
	return d, ok
}

// PresenceVerifier answers the database questions of the unique and exists
// rules. *database.DB and *database.Manager implement it.
type PresenceVerifier interface {
	CountMatching(ctx context.Context, table, column string, value any, ignoreColumn string, ignoreValue any) (int64, error)
}

var presence PresenceVerifier

// UsePresenceVerifier sets the database used by unique and exists.
func UsePresenceVerifier(p PresenceVerifier) {
	rulesMu.Lock()
	presence = p
	rulesMu.Unlock()
}

func presenceVerifier() (PresenceVerifier, error) {
	rulesMu.RLock()
	defer rulesMu.RUnlock()
	if presence == nil {
		return nil, errors.New("validation: unique and exists need a database; call validation.UsePresenceVerifier (the DatabaseServiceProvider does)")
	}
	return presence, nil
}

// ---- value helpers ----------------------------------------------------------------

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case *multipart.FileHeader:
		return x == nil
	case time.Time:
		return x.IsZero()
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	case reflect.Pointer, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

func toString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case []byte:
		return string(x), true
	case fmt.Stringer:
		return x.String(), true
	case nil:
		return "", false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(rv.Uint(), 10), true
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'f', -1, 64), true
	case reflect.Bool:
		return strconv.FormatBool(rv.Bool()), true
	case reflect.String:
		return rv.String(), true
	}
	return "", false
}

func toFloat(v any, parseStrings bool) (float64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	case reflect.String:
		if parseStrings {
			f, err := strconv.ParseFloat(strings.TrimSpace(rv.String()), 64)
			return f, err == nil
		}
	}
	return 0, false
}

// size measures a value for min, max, between, size and comparisons: characters
// for strings, the value for numbers, items for collections, kilobytes for files.
func size(f *Field) (float64, string) {
	v := f.Value
	if fh, ok := v.(*multipart.FileHeader); ok {
		return float64(fh.Size) / 1024, "file"
	}
	if n, ok := toFloat(v, f.numeric); ok {
		return n, "numeric"
	}
	if s, ok := v.(string); ok {
		return float64(utf8.RuneCountInString(s)), "string"
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return float64(rv.Len()), "array"
	case reflect.String:
		return float64(utf8.RuneCountInString(rv.String())), "string"
	}
	return 0, "string"
}

func param(f *Field, i int) (float64, error) {
	if i >= len(f.Params) {
		return 0, fmt.Errorf("validation: rule on %s needs %d parameter(s)", f.Key, i+1)
	}
	n, err := strconv.ParseFloat(f.Params[i], 64)
	if err != nil {
		return 0, fmt.Errorf("validation: rule on %s: %q is not a number", f.Key, f.Params[i])
	}
	return n, nil
}

func matchString(re *regexp.Regexp) RuleFunc {
	return func(f *Field) (bool, error) {
		s, ok := toString(f.Value)
		return ok && re.MatchString(s), nil
	}
}

func stringRule(pred func(string) bool) RuleFunc {
	return func(f *Field) (bool, error) {
		s, ok := toString(f.Value)
		return ok && pred(s), nil
	}
}

var regexCache sync.Map

func compileRegex(pattern string) (*regexp.Regexp, error) {
	if re, ok := regexCache.Load(pattern); ok {
		return re.(*regexp.Regexp), nil
	}
	p := pattern
	// Accept PHP-style delimiters: /^[a-z]+$/i
	if len(p) >= 2 && p[0] == '/' {
		if end := strings.LastIndexByte(p, '/'); end > 0 {
			flags := p[end+1:]
			p = p[1:end]
			if strings.Contains(flags, "i") {
				p = "(?i)" + p
			}
		}
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return nil, fmt.Errorf("validation: bad regex %q: %w", pattern, err)
	}
	regexCache.Store(pattern, re)
	return re, nil
}

var dateLayouts = []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"}

func toTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, !x.IsZero()
	case string:
		s := strings.TrimSpace(x)
		for _, layout := range dateLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

// dateParam resolves a date rule parameter: a date, a relative word or a field.
func dateParam(f *Field) (time.Time, string, error) {
	if len(f.Params) == 0 {
		return time.Time{}, "", fmt.Errorf("validation: date rule on %s needs a date or field", f.Key)
	}
	p := f.Params[0]
	now := clock.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch p {
	case "now":
		return now, p, nil
	case "today":
		return day, p, nil
	case "tomorrow":
		return day.AddDate(0, 0, 1), p, nil
	case "yesterday":
		return day.AddDate(0, 0, -1), p, nil
	}
	if t, ok := toTime(p); ok {
		return t, p, nil
	}
	if other, ok := f.Other(p); ok {
		if t, ok := toTime(other); ok {
			return t, p, nil
		}
		return time.Time{}, p, errSkip
	}
	return time.Time{}, "", fmt.Errorf("validation: date rule on %s: %q is not a date or field", f.Key, p)
}

// errSkip marks a comparison whose other side is missing; the rule passes.
var errSkip = errors.New("skip")

func compareDate(cmp func(a, b time.Time) bool) RuleFunc {
	return func(f *Field) (bool, error) {
		t, ok := toTime(f.Value)
		if !ok {
			return false, nil
		}
		ref, _, err := dateParam(f)
		if errors.Is(err, errSkip) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return cmp(t, ref), nil
	}
}

func compareSize(cmp func(a, b float64) bool) RuleFunc {
	return func(f *Field) (bool, error) {
		n, _ := size(f)
		if len(f.Params) == 0 {
			return false, fmt.Errorf("validation: comparison on %s needs a value or field", f.Key)
		}
		if ref, err := strconv.ParseFloat(f.Params[0], 64); err == nil {
			return cmp(n, ref), nil
		}
		other, ok := f.Other(f.Params[0])
		if !ok || isEmpty(other) {
			return true, nil
		}
		of := &Field{Value: other, numeric: f.numeric}
		ref, _ := size(of)
		return cmp(n, ref), nil
	}
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "yes", "on", "1", "true":
			return true
		}
	}
	if n, ok := toFloat(v, false); ok {
		return n == 1
	}
	return false
}

func falsy(v any) bool {
	switch x := v.(type) {
	case bool:
		return !x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "no", "off", "0", "false":
			return true
		}
	}
	if n, ok := toFloat(v, false); ok {
		return n == 0
	}
	return false
}

func equalValues(a, b any) bool {
	as, aok := toString(a)
	bs, bok := toString(b)
	return aok && bok && as == bs
}

func anyMatch(v any, values []string) bool {
	s, ok := toString(v)
	return ok && slices.Contains(values, s)
}

func allIn(v any, values []string) bool {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
		for i := 0; i < rv.Len(); i++ {
			if !anyMatch(rv.Index(i).Interface(), values) {
				return false
			}
		}
		return true
	}
	return anyMatch(v, values)
}

var (
	reAlpha     = regexp.MustCompile(`^[\pL\pM]+$`)
	reAlphaNum  = regexp.MustCompile(`^[\pL\pM\pN]+$`)
	reAlphaDash = regexp.MustCompile(`^[\pL\pM\pN_-]+$`)
	reUUID      = regexp.MustCompile(`^(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	reULID      = regexp.MustCompile(`^(?i)[0-7][0-9a-hjkmnp-tv-z]{25}$`)
	reHexColor  = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	reInteger   = regexp.MustCompile(`^[+-]?\d+$`)
)

var imageExt = []string{".jpg", ".jpeg", ".png", ".gif", ".bmp", ".svg", ".webp", ".avif"}

func fileExt(fh *multipart.FileHeader) string {
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(fh.Filename)), ".")
}

func init() {
	builtin := map[string]ruleDef{
		"required": {implicit: true, fn: func(f *Field) (bool, error) {
			return !f.Empty() && !f.zero, nil
		}},
		"required_if": {implicit: true, fn: func(f *Field) (bool, error) {
			if len(f.Params) < 2 {
				return false, fmt.Errorf("validation: required_if on %s needs a field and values", f.Key)
			}
			other, _ := f.Other(f.Params[0])
			if anyMatch(other, f.Params[1:]) || (truthy(other) && slices.Contains(f.Params[1:], "true")) {
				return !f.Empty(), nil
			}
			return true, nil
		}},
		"required_unless": {implicit: true, fn: func(f *Field) (bool, error) {
			if len(f.Params) < 2 {
				return false, fmt.Errorf("validation: required_unless on %s needs a field and values", f.Key)
			}
			other, _ := f.Other(f.Params[0])
			if anyMatch(other, f.Params[1:]) {
				return true, nil
			}
			return !f.Empty(), nil
		}},
		"required_with": {implicit: true, fn: func(f *Field) (bool, error) {
			for _, p := range f.Params {
				if o, ok := f.Other(p); ok && !isEmpty(o) {
					return !f.Empty(), nil
				}
			}
			return true, nil
		}},
		"required_without": {implicit: true, fn: func(f *Field) (bool, error) {
			for _, p := range f.Params {
				if o, ok := f.Other(p); !ok || isEmpty(o) {
					return !f.Empty(), nil
				}
			}
			return true, nil
		}},
		"accepted":  {implicit: true, fn: func(f *Field) (bool, error) { return truthy(f.Value), nil }},
		"declined":  {implicit: true, fn: func(f *Field) (bool, error) { return falsy(f.Value), nil }},
		"nullable":  {fn: func(*Field) (bool, error) { return true, nil }},
		"sometimes": {fn: func(*Field) (bool, error) { return true, nil }},
		"bail":      {fn: func(*Field) (bool, error) { return true, nil }},

		"string": {fn: func(f *Field) (bool, error) {
			_, ok := f.Value.(string)
			if !ok {
				ok = reflect.ValueOf(f.Value).Kind() == reflect.String
			}
			return ok, nil
		}},
		"integer": {fn: func(f *Field) (bool, error) {
			switch reflect.ValueOf(f.Value).Kind() {
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
				reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
				return true, nil
			case reflect.Float32, reflect.Float64:
				n, _ := toFloat(f.Value, false)
				return n == math.Trunc(n), nil
			}
			s, ok := toString(f.Value)
			return ok && reInteger.MatchString(strings.TrimSpace(s)), nil
		}},
		"numeric": {fn: func(f *Field) (bool, error) {
			_, ok := toFloat(f.Value, true)
			return ok, nil
		}},
		"boolean": {fn: func(f *Field) (bool, error) {
			if _, ok := f.Value.(bool); ok {
				return true, nil
			}
			return truthy(f.Value) || falsy(f.Value), nil
		}},
		"array": {fn: func(f *Field) (bool, error) {
			k := reflect.ValueOf(f.Value).Kind()
			return k == reflect.Slice || k == reflect.Array || k == reflect.Map, nil
		}},
		"email": {fn: stringRule(func(s string) bool {
			addr, err := mail.ParseAddress(s)
			return err == nil && addr.Address == s && strings.Contains(s[strings.LastIndexByte(s, '@')+1:], ".")
		})},
		"url": {fn: stringRule(func(s string) bool {
			u, err := url.Parse(s)
			return err == nil && u.Scheme != "" && u.Host != ""
		})},
		"uuid":       {fn: matchString(reUUID)},
		"ulid":       {fn: matchString(reULID)},
		"alpha":      {fn: matchString(reAlpha)},
		"alpha_num":  {fn: matchString(reAlphaNum)},
		"alpha_dash": {fn: matchString(reAlphaDash)},
		"hex_color":  {fn: matchString(reHexColor)},
		"ascii": {fn: stringRule(func(s string) bool {
			for _, r := range s {
				if r > unicode.MaxASCII {
					return false
				}
			}
			return true
		})},
		"lowercase": {fn: stringRule(func(s string) bool { return s == strings.ToLower(s) })},
		"uppercase": {fn: stringRule(func(s string) bool { return s == strings.ToUpper(s) })},
		"ip":        {fn: stringRule(func(s string) bool { return net.ParseIP(s) != nil })},
		"ipv4": {fn: stringRule(func(s string) bool {
			ip := net.ParseIP(s)
			return ip != nil && ip.To4() != nil && !strings.Contains(s, ":")
		})},
		"ipv6": {fn: stringRule(func(s string) bool {
			ip := net.ParseIP(s)
			return ip != nil && strings.Contains(s, ":")
		})},
		"json":     {fn: stringRule(func(s string) bool { return json.Valid([]byte(s)) })},
		"timezone": {fn: stringRule(func(s string) bool { _, err := time.LoadLocation(s); return err == nil && s != "" && s != "Local" })},
		"regex": {fn: func(f *Field) (bool, error) {
			re, err := compileRegex(strings.Join(f.Params, ","))
			if err != nil {
				return false, err
			}
			s, ok := toString(f.Value)
			return ok && re.MatchString(s), nil
		}},
		"not_regex": {fn: func(f *Field) (bool, error) {
			re, err := compileRegex(strings.Join(f.Params, ","))
			if err != nil {
				return false, err
			}
			s, ok := toString(f.Value)
			return ok && !re.MatchString(s), nil
		}},
		"date": {fn: func(f *Field) (bool, error) {
			_, ok := toTime(f.Value)
			return ok, nil
		}},
		"date_format": {fn: func(f *Field) (bool, error) {
			s, ok := toString(f.Value)
			if !ok || len(f.Params) == 0 {
				return false, nil
			}
			_, err := time.Parse(strings.Join(f.Params, ","), s)
			return err == nil, nil
		}},
		"before":          {fn: compareDate(func(a, b time.Time) bool { return a.Before(b) })},
		"after":           {fn: compareDate(func(a, b time.Time) bool { return a.After(b) })},
		"before_or_equal": {fn: compareDate(func(a, b time.Time) bool { return !a.After(b) })},
		"after_or_equal":  {fn: compareDate(func(a, b time.Time) bool { return !a.Before(b) })},

		"min": {sized: true, fn: func(f *Field) (bool, error) {
			p, err := param(f, 0)
			n, _ := size(f)
			return n >= p, err
		}},
		"max": {sized: true, fn: func(f *Field) (bool, error) {
			p, err := param(f, 0)
			n, _ := size(f)
			return n <= p, err
		}},
		"between": {sized: true, fn: func(f *Field) (bool, error) {
			lo, err := param(f, 0)
			if err != nil {
				return false, err
			}
			hi, err := param(f, 1)
			n, _ := size(f)
			return n >= lo && n <= hi, err
		}},
		"size": {sized: true, fn: func(f *Field) (bool, error) {
			p, err := param(f, 0)
			n, _ := size(f)
			return n == p, err
		}},
		"gt":  {sized: true, fn: compareSize(func(a, b float64) bool { return a > b })},
		"gte": {sized: true, fn: compareSize(func(a, b float64) bool { return a >= b })},
		"lt":  {sized: true, fn: compareSize(func(a, b float64) bool { return a < b })},
		"lte": {sized: true, fn: compareSize(func(a, b float64) bool { return a <= b })},
		"digits": {fn: func(f *Field) (bool, error) {
			p, err := param(f, 0)
			s, _ := toString(f.Value)
			return reInteger.MatchString(s) && !strings.ContainsAny(s, "+-") && float64(len(s)) == p, err
		}},
		"digits_between": {fn: func(f *Field) (bool, error) {
			lo, err := param(f, 0)
			if err != nil {
				return false, err
			}
			hi, err := param(f, 1)
			s, _ := toString(f.Value)
			n := float64(len(s))
			return reInteger.MatchString(s) && !strings.ContainsAny(s, "+-") && n >= lo && n <= hi, err
		}},

		"same": {fn: func(f *Field) (bool, error) {
			if len(f.Params) == 0 {
				return false, fmt.Errorf("validation: same on %s needs a field", f.Key)
			}
			other, _ := f.Other(f.Params[0])
			return equalValues(f.Value, other), nil
		}},
		"different": {fn: func(f *Field) (bool, error) {
			if len(f.Params) == 0 {
				return false, fmt.Errorf("validation: different on %s needs a field", f.Key)
			}
			other, ok := f.Other(f.Params[0])
			return !ok || !equalValues(f.Value, other), nil
		}},
		"confirmed": {fn: func(f *Field) (bool, error) {
			other, _ := f.Other(f.Name + "_confirmation")
			return equalValues(f.Value, other), nil
		}},
		"in":     {fn: func(f *Field) (bool, error) { return allIn(f.Value, f.Params), nil }},
		"not_in": {fn: func(f *Field) (bool, error) { return !anyMatch(f.Value, f.Params), nil }},
		"starts_with": {fn: func(f *Field) (bool, error) {
			s, _ := toString(f.Value)
			return slices.ContainsFunc(f.Params, func(p string) bool { return strings.HasPrefix(s, p) }), nil
		}},
		"ends_with": {fn: func(f *Field) (bool, error) {
			s, _ := toString(f.Value)
			return slices.ContainsFunc(f.Params, func(p string) bool { return strings.HasSuffix(s, p) }), nil
		}},
		"distinct": {fn: func(f *Field) (bool, error) {
			rv := reflect.ValueOf(f.Value)
			if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
				return true, nil
			}
			seen := map[string]bool{}
			for i := 0; i < rv.Len(); i++ {
				s, _ := toString(rv.Index(i).Interface())
				if seen[s] {
					return false, nil
				}
				seen[s] = true
			}
			return true, nil
		}},

		"unique": {fn: func(f *Field) (bool, error) {
			p, err := presenceVerifier()
			if err != nil {
				return false, err
			}
			if len(f.Params) == 0 {
				return false, fmt.Errorf("validation: unique on %s needs a table: unique:users,email", f.Key)
			}
			column := f.Name
			if len(f.Params) > 1 && f.Params[1] != "" {
				column = f.Params[1]
			}
			var ignore any
			ignoreColumn := ""
			if len(f.Params) > 2 && f.Params[2] != "" && f.Params[2] != "NULL" {
				ignore, ignoreColumn = f.Params[2], "id"
				if len(f.Params) > 3 && f.Params[3] != "" {
					ignoreColumn = f.Params[3]
				}
			}
			n, err := p.CountMatching(f.ctx, f.Params[0], column, f.Value, ignoreColumn, ignore)
			return n == 0, err
		}},
		"exists": {fn: func(f *Field) (bool, error) {
			p, err := presenceVerifier()
			if err != nil {
				return false, err
			}
			if len(f.Params) == 0 {
				return false, fmt.Errorf("validation: exists on %s needs a table: exists:users,id", f.Key)
			}
			column := f.Name
			if len(f.Params) > 1 && f.Params[1] != "" {
				column = f.Params[1]
			}
			n, err := p.CountMatching(f.ctx, f.Params[0], column, f.Value, "", nil)
			return n > 0, err
		}},

		"file": {fn: func(f *Field) (bool, error) {
			fh, ok := f.Value.(*multipart.FileHeader)
			return ok && fh != nil, nil
		}},
		"image": {fn: func(f *Field) (bool, error) {
			fh, ok := f.Value.(*multipart.FileHeader)
			return ok && fh != nil && slices.Contains(imageExt, "."+fileExt(fh)), nil
		}},
		"mimes": {fn: func(f *Field) (bool, error) {
			fh, ok := f.Value.(*multipart.FileHeader)
			if !ok || fh == nil {
				return false, nil
			}
			ext := fileExt(fh)
			if ext == "jpeg" {
				ext = "jpg"
			}
			for _, p := range f.Params {
				if p == "jpeg" {
					p = "jpg"
				}
				if strings.EqualFold(p, ext) {
					return true, nil
				}
			}
			return false, nil
		}},
		"mimetypes": {fn: func(f *Field) (bool, error) {
			fh, ok := f.Value.(*multipart.FileHeader)
			if !ok || fh == nil {
				return false, nil
			}
			ct := fh.Header.Get("Content-Type")
			for _, p := range f.Params {
				if p == ct || (strings.HasSuffix(p, "/*") && strings.HasPrefix(ct, strings.TrimSuffix(p, "*"))) {
					return true, nil
				}
			}
			return false, nil
		}},
	}
	for name, def := range builtin {
		registry[name] = def
	}
}
