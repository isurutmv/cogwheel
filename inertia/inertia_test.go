package inertia_test

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	nethttp "net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/inertia"
	"github.com/isurutmv/cogwheel/session"
	"github.com/isurutmv/cogwheel/view"
)

type form struct {
	Title string `form:"title" validate:"required|min:3"`
	Body  string `form:"body" validate:"required"`
}

func server(t *testing.T) (*httptest.Server, *inertia.Adapter) {
	t.Helper()
	r := http.NewRouter()
	engine, err := view.New(view.Config{FS: fstest.MapFS{
		"app.html": {Data: []byte(`<!DOCTYPE html><html><body><div id="app" data-page="{{.page}}"></div></body></html>`)},
	}, Router: r})
	if err != nil {
		t.Fatal(err)
	}
	r.SetRenderer(engine)
	a := inertia.New(inertia.Config{Version: "v1"})
	a.Share(func(c *http.Context) (inertia.Props, error) { return inertia.Props{"appName": "Blog"}, nil })
	a.Share(inertia.SharedErrors)
	sessions, _ := session.NewManager(session.Config{Driver: "memory"})
	r.Use(sessions.Middleware(), a.Middleware())

	calls := 0
	r.Get("/posts", func(c *http.Context) error {
		inertia.With(c, inertia.Props{"section": "posts"})
		return a.Render(c, "Posts/Index", inertia.Props{
			"posts":  []string{"a", "b"},
			"user":   inertia.Always("ann"),
			"stats":  inertia.Optional(func(context.Context) (any, error) { calls++; return 42, nil }),
			"chart":  inertia.Defer(func(context.Context) (any, error) { return []int{1, 2}, nil }, "charts"),
			"feed":   inertia.Merge([]string{"x"}),
			"lazy":   func() any { return "computed" },
			"failed": func(context.Context) (any, error) { return nil, nil },
		})
	})
	r.Get("/broken", func(c *http.Context) error {
		return a.Render(c, "Broken", inertia.Props{"x": func(context.Context) (any, error) { return nil, errors.New("boom") }})
	})
	r.Post("/posts", func(c *http.Context) error {
		var in form
		if err := c.Validate(&in); err != nil {
			return err
		}
		return c.Redirect("/posts")
	})
	r.Put("/posts/1", func(c *http.Context) error { return c.Redirect("/posts") })
	r.Get("/away", func(c *http.Context) error { return inertia.Location(c, "https://elsewhere.test") })
	r.Post("/logout", func(c *http.Context) error {
		inertia.ClearHistory(c)
		return a.Render(c, "Bye", nil)
	})
	r.Get("/form", func(c *http.Context) error { return a.Render(c, "Posts/Create", nil) })
	r.Build()
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, a
}

type client struct {
	t   *testing.T
	srv *httptest.Server
	c   *nethttp.Client
}

func newClient(t *testing.T, srv *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, srv: srv, c: &nethttp.Client{Jar: jar,
		CheckRedirect: func(*nethttp.Request, []*nethttp.Request) error { return nethttp.ErrUseLastResponse }}}
}

func (cl *client) do(method, path string, body url.Values, headers ...string) (*nethttp.Response, string) {
	cl.t.Helper()
	var rd io.Reader
	if body != nil {
		rd = strings.NewReader(body.Encode())
	}
	req, _ := nethttp.NewRequest(method, cl.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := cl.c.Do(req)
	if err != nil {
		cl.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// visit makes an Inertia visit, as the client does.
func (cl *client) visit(method, path string, body url.Values, headers ...string) (*nethttp.Response, inertia.Page) {
	cl.t.Helper()
	h := append([]string{"X-Inertia", "true", "X-Inertia-Version", "v1", "X-Requested-With", "XMLHttpRequest", "Accept", "text/html, application/xhtml+xml"}, headers...)
	resp, b := cl.do(method, path, body, h...)
	var p inertia.Page
	if resp.Header.Get("Content-Type") == "application/json" || strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		if err := json.Unmarshal([]byte(b), &p); err != nil {
			cl.t.Fatalf("page JSON: %v\n%s", err, b)
		}
	}
	return resp, p
}

var dataPage = regexp.MustCompile(`data-page="([^"]*)"`)

func TestFirstVisitAndJSON(t *testing.T) {
	srv, _ := server(t)
	cl := newClient(t, srv)
	resp, body := cl.do("GET", "/posts", nil)
	m := dataPage.FindStringSubmatch(body)
	if resp.StatusCode != 200 || m == nil {
		t.Fatalf("first visit = %d\n%s", resp.StatusCode, body)
	}
	var p inertia.Page
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &p); err != nil {
		t.Fatal(err)
	}
	if p.Component != "Posts/Index" || p.URL != "/posts" || p.Version != "v1" || p.Props["appName"] != "Blog" ||
		p.Props["section"] != "posts" || p.Props["lazy"] != "computed" || p.Props["user"] != "ann" {
		t.Errorf("page = %+v", p)
	}
	if _, ok := p.Props["stats"]; ok {
		t.Error("an optional prop was sent on a normal visit")
	}
	if _, ok := p.Props["chart"]; ok || len(p.DeferredProps["charts"]) != 1 {
		t.Errorf("deferred props = %v", p.DeferredProps)
	}
	if len(p.MergeProps) != 1 || p.MergeProps[0] != "feed" {
		t.Errorf("merge props = %v", p.MergeProps)
	}
	if _, ok := p.Props["errors"]; !ok {
		t.Error("errors prop missing")
	}

	resp, p = cl.visit("GET", "/posts", nil)
	if resp.StatusCode != 200 || resp.Header.Get("X-Inertia") != "true" || !strings.Contains(resp.Header.Get("Vary"), "X-Inertia") || p.Component != "Posts/Index" {
		t.Errorf("inertia visit = %d %v %+v", resp.StatusCode, resp.Header, p)
	}
	if resp, _ := cl.do("GET", "/broken", nil, "X-Inertia", "true", "X-Inertia-Version", "v1"); resp.StatusCode != 500 {
		t.Errorf("a failing prop = %d", resp.StatusCode)
	}
}

func TestPartialReloads(t *testing.T) {
	srv, _ := server(t)
	cl := newClient(t, srv)
	_, p := cl.visit("GET", "/posts", nil, "X-Inertia-Partial-Component", "Posts/Index", "X-Inertia-Partial-Data", "stats,chart")
	if p.Props["stats"] != float64(42) || p.Props["user"] != "ann" || p.Props["posts"] != nil || p.DeferredProps != nil {
		t.Errorf("only stats,chart = %+v", p.Props)
	}
	if c, ok := p.Props["chart"].([]any); !ok || len(c) != 2 {
		t.Errorf("deferred chart = %v", p.Props["chart"])
	}
	_, p = cl.visit("GET", "/posts", nil, "X-Inertia-Partial-Component", "Posts/Index", "X-Inertia-Partial-Except", "posts")
	if _, ok := p.Props["posts"]; ok || p.Props["appName"] != "Blog" {
		t.Errorf("except posts = %+v", p.Props)
	}
	// A partial reload for another component is a normal visit.
	_, p = cl.visit("GET", "/posts", nil, "X-Inertia-Partial-Component", "Other", "X-Inertia-Partial-Data", "stats")
	if p.Props["posts"] == nil {
		t.Error("partial headers for another component must be ignored")
	}
	_, p = cl.visit("GET", "/posts", nil, "X-Inertia-Reset", "feed")
	if len(p.MergeProps) != 0 {
		t.Errorf("reset merge props = %v", p.MergeProps)
	}
}

func TestProtocol(t *testing.T) {
	srv, _ := server(t)
	cl := newClient(t, srv)
	resp, _ := cl.do("GET", "/posts", nil, "X-Inertia", "true", "X-Inertia-Version", "old")
	if resp.StatusCode != 409 || resp.Header.Get("X-Inertia-Location") == "" {
		t.Errorf("stale version = %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := cl.do("POST", "/posts", url.Values{"title": {"ok title"}, "body": {"x"}}, "X-Inertia", "true", "X-Inertia-Version", "old"); resp.StatusCode == 409 {
		t.Error("only GET visits check the version")
	}
	resp, _ = cl.visit("PUT", "/posts/1", url.Values{})
	if resp.StatusCode != 303 {
		t.Errorf("PUT redirect = %d, want 303", resp.StatusCode)
	}
	if resp, _ := cl.do("PUT", "/posts/1", url.Values{}); resp.StatusCode != 302 {
		t.Errorf("non-Inertia PUT redirect = %d", resp.StatusCode)
	}
	resp, _ = cl.visit("GET", "/away", nil)
	if resp.StatusCode != 409 || resp.Header.Get("X-Inertia-Location") != "https://elsewhere.test" {
		t.Errorf("external location = %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := cl.do("GET", "/away", nil); resp.StatusCode != 303 {
		t.Errorf("non-Inertia location = %d", resp.StatusCode)
	}
	_, p := cl.visit("POST", "/logout", url.Values{})
	if !p.ClearHistory {
		t.Error("clear history")
	}
}

func TestValidationErrors(t *testing.T) {
	srv, _ := server(t)
	cl := newClient(t, srv)
	cl.visit("GET", "/form", nil)
	// Inertia posts as an XMLHttpRequest, but wants a redirect back, not 422 JSON.
	resp, _ := cl.visit("POST", "/posts", url.Values{"title": {"ab"}}, "Referer", srv.URL+"/form")
	if resp.StatusCode != 303 && resp.StatusCode != 302 {
		t.Fatalf("invalid post = %d, want a redirect", resp.StatusCode)
	}
	_, p := cl.visit("GET", resp.Header.Get("Location"), nil)
	errs, _ := p.Props["errors"].(map[string]any)
	if errs["title"] != "The title field must be at least 3 characters." || errs["body"] != "The body field is required." {
		t.Errorf("errors = %v", p.Props["errors"])
	}
	// With an error bag, errors are nested under its name.
	cl.visit("POST", "/posts", url.Values{}, "Referer", srv.URL+"/form")
	_, p = cl.visit("GET", "/form", nil, "X-Inertia-Error-Bag", "createPost")
	if bag, _ := p.Props["errors"].(map[string]any)["createPost"].(map[string]any); bag["title"] == nil {
		t.Errorf("error bag = %v", p.Props["errors"])
	}
}

func TestManifestVersion(t *testing.T) {
	v := inertia.ManifestVersion(fstest.MapFS{"build/.vite/manifest.json": {Data: []byte(`{"a":1}`)}})
	if got := v(); len(got) != 16 || got != v() {
		t.Errorf("version = %q", got)
	}
	plugin := inertia.ManifestVersion(fstest.MapFS{"build/manifest.json": {Data: []byte(`{"a":1}`)}})
	if plugin() != v() {
		t.Error("laravel-vite-plugin's build/manifest.json should be read too")
	}
	if inertia.ManifestVersion(fstest.MapFS{})() != "" || inertia.ManifestVersion(nil)() != "" {
		t.Error("no manifest means no version")
	}
}
