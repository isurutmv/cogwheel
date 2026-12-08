package apptest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	nethttp "net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/session"
	"github.com/isurutmv/cogwheel/validation"
)

// baseURL is where test requests appear to go.
const baseURL = "http://localhost"

// Form is a form body: values are strings, numbers, bools, slices of them (sent
// as repeated fields) or Files (sent as a multipart upload).
type Form map[string]any

// JSON is a JSON body or an expected JSON fragment.
type JSON map[string]any

// File is a file in a multipart Form.
type File struct {
	Name        string // file name, e.g. "avatar.png"
	Content     []byte
	ContentType string // default application/octet-stream
}

// Client makes requests to the application and keeps cookies between them, as
// a browser does. Its settings (ActingAs, WithHeader...) last for the rest of
// the test; make another client with App.NewClient for a second visitor.
type Client struct {
	app      *App
	handler  nethttp.Handler
	jar      *cookiejar.Jar
	headers  nethttp.Header
	acting   auth.Authenticatable
	guards   []string
	csrf     bool
	follow   bool
	referer  string
	lastPage string
}

func newClient(a *App, h nethttp.Handler) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{app: a, handler: h, jar: jar, headers: nethttp.Header{}}
}

// NewClient returns a client with no cookies or settings: another visitor.
func (a *App) NewClient() *Client { return newClient(a, a.handler) }

// ActingAs makes requests as u, for the named guards (all when none), without
// logging in: no session or token is involved.
func (c *Client) ActingAs(u auth.Authenticatable, guards ...string) *Client {
	c.acting, c.guards = u, guards
	return c
}

// WithHeader sends a header with every request.
func (c *Client) WithHeader(name, value string) *Client {
	c.headers.Set(name, value)
	return c
}

// WithToken sends an API token as "Authorization: Bearer <token>".
func (c *Client) WithToken(token string) *Client {
	return c.WithHeader("Authorization", "Bearer "+token)
}

// WithCookie sets a cookie, as if the application had set it earlier.
func (c *Client) WithCookie(name, value string) *Client {
	u, _ := url.Parse(baseURL)
	c.jar.SetCookies(u, []*nethttp.Cookie{{Name: name, Value: value, Path: "/"}}) //nolint:gosec // a cookie in a test client's jar
	return c
}

// WithCSRF checks CSRF tokens, which tests skip by default. The client sends
// the XSRF-TOKEN cookie back as a header, as axios does, so make a GET request
// first to receive it.
func (c *Client) WithCSRF() *Client {
	c.csrf = true
	return c
}

// FollowRedirects makes requests follow redirects and return the final page.
func (c *Client) FollowRedirects() *Client {
	c.follow = true
	return c
}

// From makes the next request come from a page (its Referer), where a form that
// fails validation sends the browser back to when the session doesn't know the
// previous page. Loading the form with Get first, as a browser does, works too.
func (c *Client) From(path string) *Client {
	c.referer = path
	return c
}

// Htmx makes requests as htmx does (HX-Request).
func (c *Client) Htmx() *Client { return c.WithHeader("HX-Request", "true") }

// Inertia makes requests as Inertia's client does: JSON page objects instead of
// HTML, and redirects (not 422s) when validation fails. Send form data with
// PostJSON, as Inertia does. version is the asset version it believes is
// current.
func (c *Client) Inertia(version ...string) *Client {
	c.WithHeader("X-Inertia", "true").WithHeader("X-Requested-With", "XMLHttpRequest").
		WithHeader("Accept", "text/html, application/xhtml+xml")
	v := ""
	if len(version) > 0 {
		v = version[0]
	}
	return c.WithHeader("X-Inertia-Version", v)
}

// ---- requests -------------------------------------------------------------------------------

// Get requests a page.
func (c *Client) Get(path string) *Response { return c.send("GET", path, nil, false) }

// GetJSON requests JSON.
func (c *Client) GetJSON(path string) *Response { return c.send("GET", path, nil, true) }

// Post submits a form (Form, url.Values or map[string]string).
func (c *Client) Post(path string, form any) *Response { return c.send("POST", path, form, false) }

// PostJSON sends data as JSON and asks for JSON.
func (c *Client) PostJSON(path string, data any) *Response { return c.send("POST", path, data, true) }

// Put submits a form with PUT.
func (c *Client) Put(path string, form any) *Response { return c.send("PUT", path, form, false) }

// PutJSON sends data as JSON with PUT.
func (c *Client) PutJSON(path string, data any) *Response { return c.send("PUT", path, data, true) }

// Patch submits a form with PATCH.
func (c *Client) Patch(path string, form any) *Response { return c.send("PATCH", path, form, false) }

// PatchJSON sends data as JSON with PATCH.
func (c *Client) PatchJSON(path string, data any) *Response {
	return c.send("PATCH", path, data, true)
}

// Delete sends a DELETE request, with an optional form.
func (c *Client) Delete(path string, form ...any) *Response {
	var body any
	if len(form) > 0 {
		body = form[0]
	}
	return c.send("DELETE", path, body, false)
}

// DeleteJSON sends a DELETE request asking for JSON.
func (c *Client) DeleteJSON(path string, data ...any) *Response {
	var body any
	if len(data) > 0 {
		body = data[0]
	}
	return c.send("DELETE", path, body, true)
}

func (c *Client) send(method, path string, data any, asJSON bool) *Response {
	c.app.T.Helper()
	var body io.Reader
	contentType := ""
	if data != nil {
		if asJSON {
			raw, err := json.Marshal(data)
			if err != nil {
				c.app.T.Fatalf("apptest: encoding the JSON body: %v", err)
			}
			body, contentType = bytes.NewReader(raw), "application/json"
		} else {
			var err error
			if body, contentType, err = encodeForm(data); err != nil {
				c.app.T.Fatalf("apptest: %v", err)
			}
		}
	}
	req := httptest.NewRequestWithContext(c.app, method, absolute(path), body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if asJSON && c.headers.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	return c.Do(req)
}

// Do sends a request made by hand (its URL may be a path).
func (c *Client) Do(req *nethttp.Request) *Response {
	c.app.T.Helper()
	res := c.do(req)
	for hops := 0; c.follow && res.isRedirect() && hops < 10; hops++ {
		next := httptest.NewRequestWithContext(c.app, "GET", absolute(res.Header.Get("Location")), nil)
		if a := req.Header.Get("Accept"); a != "" {
			next.Header.Set("Accept", a)
		}
		res = c.do(next)
	}
	return res
}

type stateKey struct{}

// requestState passes the client's settings into the request and the session's
// final state back out.
type requestState struct {
	acting   auth.Authenticatable
	guards   []string
	skipCSRF bool
	session  map[string]any
	errors   *validation.Errors
	hasSess  bool
}

func (c *Client) do(req *nethttp.Request) *Response {
	if req.URL.Host == "" {
		u, _ := url.Parse(absolute(req.URL.RequestURI()))
		req.URL, req.Host = u, u.Host
	}
	for k, vs := range c.headers {
		if req.Header.Get(k) == "" {
			req.Header[k] = vs
		}
	}
	if req.Header.Get("Referer") == "" {
		if c.referer != "" {
			req.Header.Set("Referer", absolute(c.referer))
		} else if c.lastPage != "" {
			req.Header.Set("Referer", c.lastPage)
		}
	}
	c.referer = ""
	for _, ck := range c.jar.Cookies(req.URL) {
		req.AddCookie(ck)
	}
	st := &requestState{acting: c.acting, guards: c.guards, skipCSRF: !c.csrf}
	if c.csrf {
		for _, ck := range c.jar.Cookies(req.URL) {
			if ck.Name == "XSRF-TOKEN" {
				v, _ := url.QueryUnescape(ck.Value)
				req.Header.Set("X-XSRF-TOKEN", v)
			}
		}
	}
	req = req.WithContext(context.WithValue(req.Context(), stateKey{}, st))

	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	result := rec.Result()
	c.jar.SetCookies(req.URL, result.Cookies())
	if req.Method == "GET" && rec.Code == nethttp.StatusOK {
		c.lastPage = req.URL.String()
	}
	return &Response{t: c.app.T, Status: rec.Code, Header: rec.Header(), body: rec.Body.Bytes(),
		Request: req, state: st}
}

// middleware applies the client's settings inside the request and records the
// session as the request left it.
func (a *App) middleware(next http.HandlerFunc) http.HandlerFunc {
	return func(c *http.Context) error {
		st, _ := c.Request().Context().Value(stateKey{}).(*requestState)
		if st == nil {
			return next(c)
		}
		if st.acting != nil {
			auth.SetUser(c, st.acting, st.guards...)
		}
		if st.skipCSRF {
			session.SkipCSRF(c)
		}
		// The session is final just before the response is written: errors from
		// failed validation are flashed while the error response is made.
		capture := func() {
			if s := session.From(c); s != nil {
				st.hasSess, st.session = true, s.All()
				if flashedNow(st.session, "_errors") {
					st.errors = s.Errors()
				}
			}
		}
		c.Response().BeforeWrite(capture)
		err := next(c)
		if !st.hasSess {
			capture()
		}
		return err
	}
}

func absolute(path string) string {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return baseURL + path
}

// encodeForm encodes a form body, as multipart when it has files.
func encodeForm(data any) (io.Reader, string, error) {
	values := url.Values{}
	files := map[string]File{}
	add := func(k string, v any) {
		switch x := v.(type) {
		case File:
			files[k] = x
		case *File:
			files[k] = *x
		case []string:
			values[k] = append(values[k], x...)
		case []any:
			for _, e := range x {
				values.Add(k, fmt.Sprint(e))
			}
		case []int:
			for _, e := range x {
				values.Add(k, fmt.Sprint(e))
			}
		case nil:
			values.Add(k, "")
		default:
			values.Add(k, fmt.Sprint(x))
		}
	}
	switch d := data.(type) {
	case url.Values:
		values = d
	case map[string]string:
		for k, v := range d {
			values.Set(k, v)
		}
	case Form:
		for k, v := range d {
			add(k, v)
		}
	case map[string]any:
		for k, v := range d {
			add(k, v)
		}
	default:
		return nil, "", fmt.Errorf("a form must be apptest.Form, url.Values or map[string]string, not %T", data)
	}
	if len(files) == 0 {
		return strings.NewReader(values.Encode()), "application/x-www-form-urlencoded", nil
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range values[k] {
			_ = w.WriteField(k, v)
		}
	}
	for field, f := range files {
		ct := f.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		h := make(map[string][]string)
		h["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name=%q; filename=%q`, field, f.Name)}
		h["Content-Type"] = []string{ct}
		part, err := w.CreatePart(h)
		if err != nil {
			return nil, "", err
		}
		_, _ = part.Write(f.Content)
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

// flashedNow reports whether this request flashed key (rather than the previous
// request, whose flash data is still readable during this one).
func flashedNow(values map[string]any, key string) bool {
	list, _ := values["_flash.new"].([]string)
	if list == nil {
		if anyList, ok := values["_flash.new"].([]any); ok {
			for _, v := range anyList {
				if v == key {
					return true
				}
			}
		}
	}
	for _, v := range list {
		if v == key {
			return true
		}
	}
	return false
}
