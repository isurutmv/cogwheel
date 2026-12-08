package view

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/isurutmv/cogwheel/internal/naming"
)

func (e *Engine) builtinFuncs() template.FuncMap {
	return template.FuncMap{
		// extends is handled by the parser; this stub lets stray uses parse.
		"extends": func(string) string { return "" },
		"route":   e.route,
		"url": func(p string) string {
			return strings.TrimRight(e.cfg.BaseURL, "/") + "/" + strings.TrimLeft(p, "/")
		},
		"asset": e.asset,
		"vite":  e.viteTags,
		// {{viteReactRefresh}}: the preamble React's fast refresh needs in development.
		"viteReactRefresh": e.viteReactRefresh,
		"method_field": func(m string) template.HTML {
			return template.HTML(`<input type="hidden" name="_method" value="` + template.HTMLEscapeString(strings.ToUpper(m)) + `">`) //nolint:gosec // escaped
		},
		"dict":     dict,
		"list":     func(v ...any) []any { return v },
		"default":  defaultValue,
		"json":     jsonJS,
		"raw":      func(s string) template.HTML { return template.HTML(s) }, //nolint:gosec // explicitly unescaped output
		"upper":    strings.ToUpper,
		"lower":    strings.ToLower,
		"title":    naming.Title,
		"trim":     strings.TrimSpace,
		"truncate": truncate,
		"nl2br":    nl2br,
		"plural":   pluralize,
		"date":     formatDate,
		"ago":      ago,
		"now":      time.Now,
		"add":      func(a, b int) int { return a + b },
		"sub":      func(a, b int) int { return a - b },
		"join":     join,
		"contains": strings.Contains,
	}
}

func (e *Engine) route(name string, params ...any) (string, error) {
	if e.cfg.Router == nil {
		return "", errors.New("view: route needs Config.Router")
	}
	return e.cfg.Router.URL(name, params...)
}

// asset returns the URL of a public file with a content hash for cache busting:
// {{asset "assets/app.css"}} -> /assets/app.css?v=3f2a91bc.
func (e *Engine) asset(p string) string {
	p = strings.TrimLeft(p, "/")
	u := strings.TrimRight(e.cfg.AssetURL, "/") + "/" + p
	if e.cfg.Public == nil {
		return u
	}
	if !e.cfg.Reload {
		if v, ok := e.assets.Load(p); ok {
			return u + v.(string)
		}
	}
	suffix := ""
	if b, err := fs.ReadFile(e.cfg.Public, p); err == nil {
		sum := sha256.Sum256(b)
		suffix = "?v=" + hex.EncodeToString(sum[:4])
	}
	if !e.cfg.Reload {
		e.assets.Store(p, suffix)
	}
	return u + suffix
}

func dict(kv ...any) (map[string]any, error) {
	if len(kv)%2 != 0 {
		return nil, errors.New("view: dict needs key/value pairs")
	}
	m := make(map[string]any, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		k, ok := kv[i].(string)
		if !ok {
			return nil, fmt.Errorf("view: dict key %v is not a string", kv[i])
		}
		m[k] = kv[i+1]
	}
	return m, nil
}

func defaultValue(def, v any) any {
	if v == nil {
		return def
	}
	rv := reflect.ValueOf(v)
	if rv.IsZero() {
		return def
	}
	return v
}

func jsonJS(v any) (template.JS, error) {
	b, err := json.Marshal(v)  // escapes <, > and &, so it is safe in <script>
	return template.JS(b), err //nolint:gosec // see above
}

// truncate shortens s to n characters, adding "…": {{.body | truncate 120}}.
func truncate(n int, s string) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimRight(string(r[:n]), " ") + "…"
}

func nl2br(s string) template.HTML {
	return template.HTML(strings.ReplaceAll(template.HTMLEscapeString(s), "\n", "<br>\n")) //nolint:gosec // escaped first
}

// pluralize picks the singular or plural form for n: {{plural .count "comment"}}.
func pluralize(n any, singular string, plural ...string) string {
	count, _ := toFloat(n)
	if count == 1 {
		return singular
	}
	if len(plural) > 0 {
		return plural[0]
	}
	return naming.Plural(singular)
}

func toTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case time.Time:
		return t, !t.IsZero()
	case *time.Time:
		if t != nil {
			return *t, !t.IsZero()
		}
	}
	return time.Time{}, false
}

// formatDate formats a time with a Go layout: {{.CreatedAt | date "Jan 2, 2006"}}.
func formatDate(layout string, v any) string {
	t, ok := toTime(v)
	if !ok {
		return ""
	}
	return t.Format(layout)
}

// ago describes a time relative to now: "3 minutes ago", "in 2 days".
func ago(v any) string {
	t, ok := toTime(v)
	if !ok {
		return ""
	}
	d := time.Since(t)
	future := d < 0
	if future {
		d = -d
	}
	var n int
	var unit string
	switch {
	case d < 45*time.Second:
		return "just now"
	case d < 45*time.Minute:
		n, unit = int(math.Round(d.Minutes())), "minute"
	case d < 22*time.Hour:
		n, unit = int(math.Round(d.Hours())), "hour"
	case d < 26*24*time.Hour:
		n, unit = int(math.Round(d.Hours()/24)), "day"
	case d < 320*24*time.Hour:
		n, unit = int(math.Round(d.Hours()/24/30)), "month"
	default:
		n, unit = int(math.Round(d.Hours()/24/365)), "year"
	}
	if n < 1 {
		n = 1
	}
	if n != 1 {
		unit += "s"
	}
	if future {
		return "in " + strconv.Itoa(n) + " " + unit
	}
	return strconv.Itoa(n) + " " + unit + " ago"
}

// join joins any slice: {{join ", " .tags}}.
func join(sep string, v any) string {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return toString(v)
	}
	parts := make([]string, rv.Len())
	for i := range parts {
		parts[i] = toString(rv.Index(i).Interface())
	}
	return strings.Join(parts, sep)
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	case nil:
		return ""
	case *string:
		if x != nil {
			return *x
		}
		return ""
	}
	return fmt.Sprint(v)
}

func toFloat(v any) (float64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	}
	return 0, false
}
