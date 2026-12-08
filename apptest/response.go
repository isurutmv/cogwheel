package apptest

import (
	"encoding/json"
	"fmt"
	"html"
	nethttp "net/http"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/isurutmv/cogwheel/validation"
)

// Response is the application's answer to a test request. Its Assert methods
// fail the test with a description of what came back, and return the response
// so assertions chain.
type Response struct {
	t testing.TB

	Status  int
	Header  nethttp.Header
	Request *nethttp.Request

	body  []byte
	state *requestState
	json  any
	isSet bool
}

// Body returns the response body.
func (r *Response) Body() string { return string(r.body) }

// Location returns the redirect target as a path (with its query) when it is
// on the application, or as sent otherwise.
func (r *Response) Location() string {
	loc := r.Header.Get("Location")
	if u, err := url.Parse(loc); err == nil && (u.Host == "" || u.Host == "localhost") {
		return u.RequestURI()
	}
	return loc
}

// Cookie returns a cookie the response set, or nil.
func (r *Response) Cookie(name string) *nethttp.Cookie {
	for _, c := range (&nethttp.Response{Header: r.Header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Dump prints the response to the test log.
func (r *Response) Dump() *Response {
	r.t.Helper()
	r.t.Logf("%s %s -> %d\n%s\n%s", r.Request.Method, r.Request.URL.RequestURI(), r.Status, headerString(r.Header), r.body)
	return r
}

func headerString(h nethttp.Header) string {
	var b strings.Builder
	_ = h.Write(&b)
	return b.String()
}

func (r *Response) fail(format string, args ...any) {
	r.t.Helper()
	body := string(r.body)
	if len(body) > 2000 {
		body = body[:2000] + "..."
	}
	r.t.Fatalf("%s %s: %s\n(got %d, Location %q)\n%s", r.Request.Method, r.Request.URL.RequestURI(),
		fmt.Sprintf(format, args...), r.Status, r.Header.Get("Location"), body)
}

// ---- status -------------------------------------------------------------------------------

// AssertStatus checks the status code.
func (r *Response) AssertStatus(code int) *Response {
	r.t.Helper()
	if r.Status != code {
		r.fail("want status %d", code)
	}
	return r
}

// AssertOK checks for 200.
func (r *Response) AssertOK() *Response { r.t.Helper(); return r.AssertStatus(nethttp.StatusOK) }

// AssertCreated checks for 201.
func (r *Response) AssertCreated() *Response {
	r.t.Helper()
	return r.AssertStatus(nethttp.StatusCreated)
}

// AssertNoContent checks for 204.
func (r *Response) AssertNoContent() *Response {
	r.t.Helper()
	return r.AssertStatus(nethttp.StatusNoContent)
}

// AssertNotFound checks for 404.
func (r *Response) AssertNotFound() *Response {
	r.t.Helper()
	return r.AssertStatus(nethttp.StatusNotFound)
}

// AssertForbidden checks for 403.
func (r *Response) AssertForbidden() *Response {
	r.t.Helper()
	return r.AssertStatus(nethttp.StatusForbidden)
}

// AssertUnauthorized checks for 401.
func (r *Response) AssertUnauthorized() *Response {
	r.t.Helper()
	return r.AssertStatus(nethttp.StatusUnauthorized)
}

// AssertUnprocessable checks for 422.
func (r *Response) AssertUnprocessable() *Response {
	r.t.Helper()
	return r.AssertStatus(nethttp.StatusUnprocessableEntity)
}

// AssertSuccessful checks for a 2xx status.
func (r *Response) AssertSuccessful() *Response {
	r.t.Helper()
	if r.Status < 200 || r.Status > 299 {
		r.fail("want a 2xx status")
	}
	return r
}

func (r *Response) isRedirect() bool {
	switch r.Status {
	case 301, 302, 303, 307, 308:
		return r.Header.Get("Location") != ""
	}
	return false
}

// AssertRedirect checks for a redirect, to path (with its query) when given.
func (r *Response) AssertRedirect(to ...string) *Response {
	r.t.Helper()
	if !r.isRedirect() {
		r.fail("want a redirect")
	}
	if len(to) > 0 && r.Location() != to[0] {
		r.fail("want a redirect to %q", to[0])
	}
	return r
}

// AssertHeader checks a header's value.
func (r *Response) AssertHeader(name, value string) *Response {
	r.t.Helper()
	if got := r.Header.Get(name); got != value {
		r.fail("header %s = %q, want %q", name, got, value)
	}
	return r
}

// AssertHeaderMissing checks that a header wasn't sent.
func (r *Response) AssertHeaderMissing(name string) *Response {
	r.t.Helper()
	if _, ok := r.Header[nethttp.CanonicalHeaderKey(name)]; ok {
		r.fail("header %s should be missing", name)
	}
	return r
}

// AssertCookie checks that the response set a cookie, with a value when given.
func (r *Response) AssertCookie(name string, value ...string) *Response {
	r.t.Helper()
	c := r.Cookie(name)
	if c == nil {
		r.fail("no %s cookie was set", name)
	}
	if len(value) > 0 && c.Value != value[0] {
		r.fail("cookie %s = %q, want %q", name, c.Value, value[0])
	}
	return r
}

// ---- content ------------------------------------------------------------------------------

// AssertSee checks that the body contains each text, HTML-escaped as templates
// would print it.
func (r *Response) AssertSee(texts ...string) *Response {
	r.t.Helper()
	for _, s := range texts {
		if !strings.Contains(string(r.body), html.EscapeString(s)) && !strings.Contains(string(r.body), s) {
			r.fail("want to see %q", s)
		}
	}
	return r
}

// AssertDontSee checks that the body contains none of the texts.
func (r *Response) AssertDontSee(texts ...string) *Response {
	r.t.Helper()
	for _, s := range texts {
		if strings.Contains(string(r.body), html.EscapeString(s)) || strings.Contains(string(r.body), s) {
			r.fail("don't want to see %q", s)
		}
	}
	return r
}

// AssertSeeInOrder checks that the texts appear in the body in this order.
func (r *Response) AssertSeeInOrder(texts ...string) *Response {
	r.t.Helper()
	body := string(r.body)
	for _, s := range texts {
		i := strings.Index(body, html.EscapeString(s))
		if i < 0 {
			r.fail("want to see %q (in order)", s)
		}
		body = body[i+len(html.EscapeString(s)):]
	}
	return r
}

// ---- JSON ----------------------------------------------------------------------------------

// JSON decodes the body (nil when it isn't JSON).
func (r *Response) JSON() any {
	if !r.isSet {
		r.isSet = true
		_ = json.Unmarshal(r.body, &r.json)
	}
	return r.json
}

// Decode decodes the JSON body into v.
func (r *Response) Decode(v any) *Response {
	r.t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		r.fail("decoding the JSON body: %v", err)
	}
	return r
}

// JSONPath returns the value at a dotted path in the JSON body ("data.0.title"),
// and whether it exists.
func (r *Response) JSONPath(path string) (any, bool) { return walk(r.JSON(), path) }

func walk(v any, path string) (any, bool) {
	if path == "" {
		return v, true
	}
	for _, part := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			next, ok := x[part]
			if !ok {
				return nil, false
			}
			v = next
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

// normalize turns Go values into what decoding JSON would give, so expected
// values compare with decoded ones (numbers become float64, structs maps).
func normalize(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	_ = json.Unmarshal(raw, &out)
	return out
}

// contains reports whether got has everything want has: maps may have more
// keys; arrays must have the same length.
func contains(got, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, wv := range w {
			gv, ok := g[k]
			if !ok || !contains(gv, wv) {
				return false
			}
		}
		return true
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !contains(g[i], w[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(got, want)
	}
}

// AssertJSON checks that the JSON body contains want: every key and value it
// has (objects may have more keys).
func (r *Response) AssertJSON(want any) *Response {
	r.t.Helper()
	if !contains(r.JSON(), normalize(want)) {
		r.fail("want the JSON to contain %s", mustJSON(want))
	}
	return r
}

// AssertExactJSON checks that the JSON body equals want.
func (r *Response) AssertExactJSON(want any) *Response {
	r.t.Helper()
	if !reflect.DeepEqual(r.JSON(), normalize(want)) {
		r.fail("want exactly the JSON %s", mustJSON(want))
	}
	return r
}

// AssertJSONPath checks the value at a dotted path ("data.0.title").
func (r *Response) AssertJSONPath(path string, want any) *Response {
	r.t.Helper()
	got, ok := r.JSONPath(path)
	if !ok {
		r.fail("no %q in the JSON", path)
	}
	if !contains(got, normalize(want)) {
		r.fail("%s = %s, want %s", path, mustJSON(got), mustJSON(want))
	}
	return r
}

// AssertJSONMissing checks that a dotted path isn't in the JSON.
func (r *Response) AssertJSONMissing(path string) *Response {
	r.t.Helper()
	if _, ok := r.JSONPath(path); ok {
		r.fail("%q should not be in the JSON", path)
	}
	return r
}

// AssertJSONCount checks the length of the array at path (the body itself when
// path is "").
func (r *Response) AssertJSONCount(n int, path ...string) *Response {
	r.t.Helper()
	p := ""
	if len(path) > 0 {
		p = path[0]
	}
	got, _ := r.JSONPath(p)
	list, ok := got.([]any)
	if !ok {
		r.fail("%q isn't a JSON array", p)
	}
	if len(list) != n {
		r.fail("%q has %d items, want %d", p, len(list), n)
	}
	return r
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// ---- validation and the session -------------------------------------------------------------

// Errors returns the validation errors of the response: the "errors" of a 422
// JSON response, or those a form submission flashed to the session.
func (r *Response) Errors() *validation.Errors {
	if r.Status == nethttp.StatusUnprocessableEntity {
		if m, ok := r.JSON().(map[string]any); ok {
			if fields, ok := m["errors"].(map[string]any); ok {
				errs := validation.NewErrors()
				for field, msgs := range fields {
					list, _ := msgs.([]any)
					for _, msg := range list {
						errs.Add(field, fmt.Sprint(msg))
					}
					if len(list) == 0 {
						errs.Add(field, fmt.Sprint(msgs))
					}
				}
				return errs
			}
		}
	}
	if r.state != nil && r.state.errors != nil {
		return r.state.errors
	}
	return validation.NewErrors()
}

// AssertInvalid checks that each field failed validation (that something did,
// when no field is named). AssertInvalidMessage checks a message too.
func (r *Response) AssertInvalid(fields ...string) *Response {
	r.t.Helper()
	errs := r.Errors()
	if len(fields) == 0 && !errs.Any() {
		r.fail("want validation errors")
	}
	for _, f := range fields {
		if !errs.Has(f) {
			r.fail("want a validation error for %q; errors: %v", f, errs.Fields())
		}
	}
	return r
}

// AssertInvalidMessage checks that a field failed validation with a message
// containing text.
func (r *Response) AssertInvalidMessage(field, text string) *Response {
	r.t.Helper()
	for _, m := range r.Errors().Get(field) {
		if strings.Contains(m, text) {
			return r
		}
	}
	r.fail("want an error for %q containing %q; got %v", field, text, r.Errors().Get(field))
	return r
}

// AssertValid checks that the fields (all, when none are named) passed
// validation.
func (r *Response) AssertValid(fields ...string) *Response {
	r.t.Helper()
	errs := r.Errors()
	if len(fields) == 0 && errs.Any() {
		r.fail("want no validation errors; got %v", errs.Fields())
	}
	for _, f := range fields {
		if errs.Has(f) {
			r.fail("want no validation error for %q; got %v", f, errs.Get(f))
		}
	}
	return r
}

// Session returns a session value as the request left it.
func (r *Response) Session(key string) any {
	if r.state == nil || r.state.session == nil {
		return nil
	}
	return r.state.session[key]
}

// AssertSessionHas checks that the session has a key, equal to value when given
// (flash messages included).
func (r *Response) AssertSessionHas(key string, value ...any) *Response {
	r.t.Helper()
	if r.state == nil || !r.state.hasSess {
		r.fail("the request had no session")
	}
	got, ok := r.state.session[key]
	if !ok {
		r.fail("the session has no %q", key)
	}
	if len(value) > 0 && !reflect.DeepEqual(normalize(got), normalize(value[0])) {
		r.fail("session %q = %v, want %v", key, got, value[0])
	}
	return r
}

// AssertSessionMissing checks that the session lacks a key.
func (r *Response) AssertSessionMissing(key string) *Response {
	r.t.Helper()
	if r.state != nil && r.state.session != nil {
		if _, ok := r.state.session[key]; ok {
			r.fail("the session should not have %q", key)
		}
	}
	return r
}

// ---- Inertia ---------------------------------------------------------------------------------

// InertiaPage is an Inertia page object.
type InertiaPage struct {
	Component string         `json:"component"`
	Props     map[string]any `json:"props"`
	URL       string         `json:"url"`
	Version   string         `json:"version"`
}

var dataPage = regexp.MustCompile(`data-page="([^"]*)"`)

// Inertia returns the Inertia page of the response: the JSON of an Inertia
// request, or the page embedded in the root view of a first visit.
func (r *Response) Inertia() InertiaPage {
	r.t.Helper()
	var p InertiaPage
	raw := r.body
	if r.Header.Get("X-Inertia") == "" {
		m := dataPage.FindSubmatch(r.body)
		if m == nil {
			r.fail("not an Inertia response")
		}
		raw = []byte(html.UnescapeString(string(m[1])))
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		r.fail("decoding the Inertia page: %v", err)
	}
	return p
}

// AssertInertia checks the Inertia page's component, and the props at dotted
// paths when given as "path", value pairs.
func (r *Response) AssertInertia(component string, props ...any) *Response {
	r.t.Helper()
	p := r.Inertia()
	if p.Component != component {
		r.fail("Inertia component %q, want %q", p.Component, component)
	}
	if len(props)%2 != 0 {
		r.t.Fatal("apptest: AssertInertia takes path, value pairs")
	}
	all := normalize(p.Props)
	for i := 0; i < len(props); i += 2 {
		path := fmt.Sprint(props[i])
		got, ok := walk(all, path)
		if !ok {
			r.fail("Inertia prop %q is missing", path)
		}
		if !contains(got, normalize(props[i+1])) {
			r.fail("Inertia prop %s = %s, want %s", path, mustJSON(got), mustJSON(props[i+1]))
		}
	}
	return r
}
