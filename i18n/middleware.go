package i18n

import (
	"sort"
	"strconv"
	"strings"

	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/session"
)

// MiddlewareConfig configures Middleware.
type MiddlewareConfig struct {
	// QueryParam lets a request pick its locale with ?lang=es (default "lang";
	// "-" disables it). The choice is remembered in the session.
	QueryParam string
	// SessionKey stores the visitor's locale (default "locale").
	SessionKey string
}

// Middleware chooses each request's locale: the query parameter, the locale
// saved in the session, the Accept-Language header, then the bundle's default.
// Only locales with translations are accepted. Install it after the session
// middleware to remember choices.
func (b *Bundle) Middleware(cfg ...MiddlewareConfig) http.Middleware {
	var mc MiddlewareConfig
	if len(cfg) > 0 {
		mc = cfg[0]
	}
	if mc.QueryParam == "" {
		mc.QueryParam = "lang"
	}
	if mc.SessionKey == "" {
		mc.SessionKey = "locale"
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			s := session.From(c)
			locale := ""
			if mc.QueryParam != "-" {
				if q := c.Query(mc.QueryParam); q != "" {
					if m := b.match(q); m != "" {
						locale = m
						if s != nil {
							s.Put(mc.SessionKey, m)
						}
					}
				}
			}
			if locale == "" && s != nil {
				locale = b.match(s.String(mc.SessionKey))
			}
			if locale == "" {
				locale = b.negotiate(c.Header("Accept-Language"))
			}
			if locale == "" {
				locale = b.Default()
			}
			c.Set(contextKey, b.For(locale))
			c.SetHeader("Content-Language", locale)
			return next(c)
		}
	}
}

// SetLocale switches the request's locale and remembers it in the session, for
// language pickers: i18n.SetLocale(c, "es").
func (b *Bundle) SetLocale(c *http.Context, locale string) bool {
	m := b.match(locale)
	if m == "" {
		return false
	}
	c.Set(contextKey, b.For(m))
	if s := session.From(c); s != nil {
		s.Put("locale", m)
	}
	return true
}

// negotiate picks the best available locale from an Accept-Language header.
func (b *Bundle) negotiate(header string) string {
	type pref struct {
		tag string
		q   float64
	}
	var prefs []pref
	for _, part := range strings.Split(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if tag == "" || tag == "*" {
			continue
		}
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				q = f
			}
		}
		if q > 0 {
			prefs = append(prefs, pref{tag, q})
		}
	}
	sort.SliceStable(prefs, func(i, j int) bool { return prefs[i].q > prefs[j].q })
	for _, p := range prefs {
		if m := b.match(p.tag); m != "" {
			return m
		}
	}
	return ""
}
