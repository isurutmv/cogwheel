// Package i18n translates messages, Laravel style.
//
// resources/lang/en.json (nested keys become dotted: "messages.welcome"):
//
//	{"messages": {"welcome": "Welcome, :name!", "apples": "One apple|:count apples"}}
//
// resources/lang/es/messages.json (a group: its keys are prefixed "messages."):
//
//	{"welcome": "¡Bienvenido, :name!", "apples": "{0} Ninguna manzana|{1} Una manzana|[2,*] :count manzanas"}
//
// In Go: i18n.T(ctx, "messages.welcome", "name", user.Name).
// In templates: {{.lang.T "messages.welcome" "name" .user.Name}}.
package i18n

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/isurutmv/torque/http"
)

// Config configures a Bundle.
type Config struct {
	// FS holds the translation files (resources/lang).
	FS fs.FS
	// Default is the locale used when a request doesn't pick one (default "en").
	Default string
	// Fallback is consulted when a message is missing in the chosen locale
	// (default: Default).
	Fallback string
	// Reload re-reads the files on every lookup (development).
	Reload bool
}

// Bundle holds the translations of every locale. It is safe for concurrent use.
type Bundle struct {
	cfg  Config
	mu   sync.RWMutex
	msgs map[string]map[string]string // locale -> key -> message
}

// New loads the translation files.
func New(cfg Config) (*Bundle, error) {
	if cfg.Default == "" {
		cfg.Default = "en"
	}
	if cfg.Fallback == "" {
		cfg.Fallback = cfg.Default
	}
	b := &Bundle{cfg: cfg}
	msgs, err := b.load()
	if err != nil {
		return nil, err
	}
	b.msgs = msgs
	return b, nil
}

func normalize(locale string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
}

func (b *Bundle) load() (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	if b.cfg.FS == nil {
		return out, nil
	}
	err := fs.WalkDir(b.cfg.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path.Ext(p) != ".json" {
			return nil
		}
		raw, err := fs.ReadFile(b.cfg.FS, p)
		if err != nil {
			return err
		}
		var tree map[string]any
		if err := json.Unmarshal(raw, &tree); err != nil {
			return fmt.Errorf("i18n: %s: %w", p, err)
		}
		// en.json -> locale "en"; en/messages.json -> locale "en", prefix "messages."
		dir, file := path.Split(p)
		name := strings.TrimSuffix(file, ".json")
		locale, prefix := name, ""
		if dir != "" {
			locale, prefix = strings.TrimSuffix(dir, "/"), name+"."
			if strings.Contains(locale, "/") {
				return nil // deeper directories aren't locales
			}
		}
		locale = normalize(locale)
		if out[locale] == nil {
			out[locale] = map[string]string{}
		}
		return flatten(out[locale], prefix, tree, p)
	})
	return out, err
}

func flatten(dst map[string]string, prefix string, tree map[string]any, file string) error {
	for k, v := range tree {
		switch x := v.(type) {
		case string:
			dst[prefix+k] = x
		case map[string]any:
			if err := flatten(dst, prefix+k+".", x, file); err != nil {
				return err
			}
		default:
			return fmt.Errorf("i18n: %s: %s must be a string or an object", file, prefix+k)
		}
	}
	return nil
}

func (b *Bundle) messages() map[string]map[string]string {
	if b.cfg.Reload {
		if msgs, err := b.load(); err == nil {
			return msgs
		}
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.msgs
}

// Add registers messages at runtime (for packages that ship translations).
func (b *Bundle) Add(locale string, messages map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	locale = normalize(locale)
	if b.msgs[locale] == nil {
		b.msgs[locale] = map[string]string{}
	}
	for k, v := range messages {
		b.msgs[locale][k] = v
	}
}

// Locales returns the available locales, sorted.
func (b *Bundle) Locales() []string {
	msgs := b.messages()
	out := make([]string, 0, len(msgs))
	for l := range msgs {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// Default returns the default locale.
func (b *Bundle) Default() string { return normalize(b.cfg.Default) }

// Supports reports whether locale (or its base language) has translations.
func (b *Bundle) Supports(locale string) bool { return b.match(locale) != "" }

// match finds the available locale for a requested one: exact, then base language.
func (b *Bundle) match(locale string) string {
	locale = normalize(locale)
	msgs := b.messages()
	if _, ok := msgs[locale]; ok {
		return locale
	}
	if base, _, ok := strings.Cut(locale, "-"); ok {
		if _, ok := msgs[base]; ok {
			return base
		}
	}
	return ""
}

// lookup finds a message: the locale, its base language, then the fallback.
func (b *Bundle) lookup(locale, key string) (string, bool) {
	msgs := b.messages()
	locale = normalize(locale)
	candidates := []string{locale}
	if base, _, ok := strings.Cut(locale, "-"); ok {
		candidates = append(candidates, base)
	}
	candidates = append(candidates, normalize(b.cfg.Fallback))
	for _, l := range candidates {
		if m, ok := msgs[l][key]; ok {
			return m, true
		}
	}
	return "", false
}

// For returns a translator for a locale.
func (b *Bundle) For(locale string) *Lang {
	if locale == "" {
		locale = b.cfg.Default
	}
	return &Lang{b: b, locale: normalize(locale)}
}

// Lang translates into one locale. A nil *Lang returns keys unchanged (with
// placeholders filled), so code works before translations exist.
type Lang struct {
	b      *Bundle
	locale string
}

// Locale returns the locale code.
func (l *Lang) Locale() string {
	if l == nil {
		return ""
	}
	return l.locale
}

// Has reports whether key has a message (in this locale or the fallback).
func (l *Lang) Has(key string) bool {
	if l == nil {
		return false
	}
	_, ok := l.b.lookup(l.locale, key)
	return ok
}

// Raw returns the untranslated-placeholder message for key.
func (l *Lang) Raw(key string) (string, bool) {
	if l == nil {
		return "", false
	}
	return l.b.lookup(l.locale, key)
}

// T translates key, filling placeholders from args: name/value pairs
// ("name", "Ann") or a single map. A missing key is returned as is, so plain
// English keys work as their own translation.
func (l *Lang) T(key string, args ...any) string {
	msg, ok := l.Raw(key)
	if !ok {
		msg = key
	}
	return replace(msg, params(args))
}

// Choice translates a message with plural forms for n, and fills :count:
//
//	"apples": "One apple|:count apples"
//	"apples": "{0} No apples|{1} One apple|[2,*] :count apples"
func (l *Lang) Choice(key string, n int, args ...any) string {
	msg, ok := l.Raw(key)
	if !ok {
		msg = key
	}
	p := params(args)
	if _, set := p["count"]; !set {
		p["count"] = strconv.Itoa(n)
	}
	return replace(choose(msg, n, l.Locale()), p)
}

func params(args []any) map[string]string {
	p := map[string]string{}
	if len(args) == 1 {
		switch m := args[0].(type) {
		case map[string]any:
			for k, v := range m {
				p[k] = fmt.Sprint(v)
			}
			return p
		case map[string]string:
			for k, v := range m {
				p[k] = v
			}
			return p
		}
	}
	for i := 0; i+1 < len(args); i += 2 {
		p[fmt.Sprint(args[i])] = fmt.Sprint(args[i+1])
	}
	return p
}

// replace fills :name, :Name and :NAME, longest names first.
func replace(msg string, p map[string]string) string {
	if len(p) == 0 || !strings.Contains(msg, ":") {
		return msg
	}
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	pairs := make([]string, 0, len(keys)*6)
	for _, k := range keys {
		v := p[k]
		pairs = append(pairs, ":"+strings.ToUpper(k), strings.ToUpper(v), ":"+capitalize(k), capitalize(v), ":"+k, v)
	}
	return strings.NewReplacer(pairs...).Replace(msg)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// ---- requests -----------------------------------------------------------------------

const contextKey = "torque.lang"

type ctxKey struct{}

// From returns the translator chosen for the request (nil without the
// middleware; a nil *Lang still works and returns keys).
func From(ctx context.Context) *Lang {
	if ctx == nil {
		return nil
	}
	if c, ok := ctx.(*http.Context); ok {
		if v, ok := c.Get(contextKey); ok {
			l, _ := v.(*Lang)
			return l
		}
		return nil
	}
	l, _ := ctx.Value(ctxKey{}).(*Lang)
	return l
}

// NewContext returns a context carrying l, for code outside handlers (jobs, mail).
func NewContext(ctx context.Context, l *Lang) context.Context {
	return context.WithValue(ctx, ctxKey{}, l)
}

// T translates with the request's locale: i18n.T(c, "messages.welcome", "name", n).
func T(ctx context.Context, key string, args ...any) string { return From(ctx).T(key, args...) }

// Choice translates a plural message with the request's locale.
func Choice(ctx context.Context, key string, n int, args ...any) string {
	return From(ctx).Choice(key, n, args...)
}

// ValidationTranslator plugs translations into validation messages: install it
// with validation.UseTranslator(bundle.ValidationTranslator()). Messages come
// from the "validation" group (lang/es/validation.json: {"required": "..."}).
func (b *Bundle) ValidationTranslator() func(ctx context.Context, key string) (string, bool) {
	return func(ctx context.Context, key string) (string, bool) {
		l := From(ctx)
		if l == nil {
			l = b.For(b.cfg.Default)
		}
		return l.Raw(key)
	}
}

// ViewComposer exposes the request's translator to templates as .lang and its
// locale as .locale: engine.Composer(bundle.ViewComposer()).
func (b *Bundle) ViewComposer() func(c *http.Context, data map[string]any) {
	return func(c *http.Context, data map[string]any) {
		l := From(c)
		if l == nil {
			l = b.For(b.cfg.Default)
		}
		data["lang"] = l
		data["locale"] = l.Locale()
	}
}
