package view

import (
	"net/url"
	"strings"

	"github.com/isurutmv/cogwheel/http"
)

// OldInput gives templates the input of a form that failed validation:
//
//	<input name="title" value="{{.old.Get "title" .post.Title}}">
type OldInput struct{ values url.Values }

// Get returns the old value of a field, or def (any value, formatted) when there
// is none, so forms can fall back to the record being edited.
func (o OldInput) Get(key string, def ...any) string {
	if v, ok := o.values[key]; ok && len(v) > 0 {
		return v[0]
	}
	if len(def) > 0 && def[0] != nil {
		return toString(def[0])
	}
	return ""
}

// Has reports whether the field was submitted.
func (o OldInput) Has(key string) bool { _, ok := o.values[key]; return ok }

// Is reports whether the field was submitted with value, for checkboxes,
// radios and selects: {{if .old.Is "tags" "go"}}checked{{end}}.
func (o OldInput) Is(key, value string) bool {
	for _, v := range o.values[key] {
		if v == value {
			return true
		}
	}
	return false
}

// Values returns every submitted value of a field.
func (o OldInput) Values(key string) []string { return o.values[key] }

// Any reports whether there is old input at all (the form was just rejected).
func (o OldInput) Any() bool { return len(o.values) > 0 }

// Request describes the current request to templates, for navigation and links.
type Request struct{ c *http.Context }

// Path returns the request path.
func (r Request) Path() string { return r.c.Path() }

// Method returns the request method.
func (r Request) Method() string { return r.c.Method() }

// URL returns the path and query.
func (r Request) URL() string { return r.c.Request().URL.RequestURI() }

// Query returns a query parameter.
func (r Request) Query(key string) string { return r.c.Query(key) }

// RouteName returns the matched route's name.
func (r Request) RouteName() string { return r.c.RouteName() }

// Is reports whether the path matches any pattern; * matches any run of
// characters: {{if .request.Is "posts" "posts/*"}}class="active"{{end}}.
func (r Request) Is(patterns ...string) bool {
	p := strings.Trim(r.c.Path(), "/")
	for _, pattern := range patterns {
		if wildcard(strings.Trim(pattern, "/"), p) {
			return true
		}
	}
	return false
}

// RouteIs reports whether the route name matches any pattern: {{if .request.RouteIs "posts.*"}}.
func (r Request) RouteIs(patterns ...string) bool {
	name := r.c.RouteName()
	if name == "" {
		return false
	}
	for _, pattern := range patterns {
		if wildcard(pattern, name) {
			return true
		}
	}
	return false
}

// wildcard matches s against a pattern where * matches anything, including /.
func wildcard(pattern, s string) bool {
	i := strings.IndexByte(pattern, '*')
	if i < 0 {
		return pattern == s
	}
	if !strings.HasPrefix(s, pattern[:i]) {
		return false
	}
	rest := pattern[i+1:]
	for j := i; j <= len(s); j++ {
		if wildcard(rest, s[j:]) {
			return true
		}
	}
	return false
}
