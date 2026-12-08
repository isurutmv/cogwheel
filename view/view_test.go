package view_test

import (
	"context"
	"io"
	nethttp "net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/session"
	"github.com/isurutmv/cogwheel/view"
)

func views() fstest.MapFS {
	return fstest.MapFS{
		"layouts/app.html": {Data: []byte(`<title>{{block "title" .}}App{{end}}</title>` +
			`{{with .flash.status}}<p class="flash">{{.}}</p>{{end}}` +
			`{{template "partials/nav" .}}<main>{{block "content" .}}{{end}}</main>`)},
		"partials/nav.html":      {Data: []byte(`<nav>{{if .request.Is "posts" "posts/*"}}[posts]{{end}}{{if .request.RouteIs "posts.*"}}{route}{{end}}</nav>`)},
		"components/button.html": {Data: []byte(`<button class="{{.class}}">{{.label}}</button>`)},
		"posts/index.html": {Data: []byte(`{{extends "layouts/app"}}
{{define "title"}}Posts ({{len .posts}}){{end}}
{{define "content"}}{{range .posts}}<a href="{{route "posts.show" .ID}}">{{.Title}}</a>{{end}}{{template "components/button" dict "label" "New" "class" "primary"}}{{end}}`)},
		"posts/create.html": {Data: []byte(`{{extends "layouts/app"}}
{{define "content"}}<form method="POST" action="{{route "posts.store"}}">{{.csrf_field}}{{method_field "put"}}
<input name="title" value="{{.old.Get "title" .default}}">{{if .errors.Has "title"}}<em>{{.errors.First "title"}}</em>{{end}}</form>{{end}}`)},
		"plain.html": {Data: []byte(`Hello {{.Name}}{{.unused}}`)},
		"helpers.html": {Data: []byte(`{{asset "assets/app.css"}}|{{.body | truncate 5}}|{{plural 2 "comment"}}|{{plural 1 "comment"}}|` +
			`{{.when | date "2006-01-02"}}|{{default "none" .missing}}|{{join ", " .tags}}|{{nl2br .multi}}|<script>var d = {{json .obj}};</script>|{{upper "go"}}`)},
		"errors/404.html": {Data: []byte(`custom {{.status}}: {{.message}}`)},
	}
}

func router(t *testing.T, m *session.Manager) *http.Router {
	t.Helper()
	r := http.NewRouter()
	if m != nil {
		r.Use(m.Middleware())
	}
	type post struct {
		ID    int
		Title string
	}
	r.Get("/posts", func(c *http.Context) error {
		return c.View("posts/index", http.Map{"posts": []post{{1, "Hello"}, {2, "World"}}})
	}).Name("posts.index")
	r.Get("/posts/create", func(c *http.Context) error {
		return c.View("posts.create", http.Map{"default": "Untitled"})
	}).Name("posts.create")
	r.Post("/posts", func(c *http.Context) error {
		var in struct {
			Title string `form:"title" validate:"required|min:5"`
		}
		if err := c.Validate(&in); err != nil {
			return err
		}
		session.From(c).Flash("status", "Created "+in.Title)
		return c.Redirect("/posts", nethttp.StatusSeeOther)
	}).Name("posts.store")
	r.Get("/posts/{id}", func(c *http.Context) error { return nil }).Name("posts.show")
	r.Build()
	return r
}

func newEngine(t *testing.T, fsys fstest.MapFS, r *http.Router, reload bool) *view.Engine {
	t.Helper()
	e, err := view.New(view.Config{FS: fsys, Router: r, Reload: reload, Public: fstest.MapFS{
		"assets/app.css": {Data: []byte("body{}")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestLayoutsAndFormFlow(t *testing.T) {
	m, _ := session.NewManager(session.Config{Driver: "memory"})
	r := router(t, m)
	r.SetRenderer(newEngine(t, views(), r, false))

	srv := httptest.NewServer(r)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	client := &nethttp.Client{Jar: jar, CheckRedirect: func(*nethttp.Request, []*nethttp.Request) error { return nethttp.ErrUseLastResponse }}
	get := func(path string) string {
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}

	index := get("/posts")
	for _, want := range []string{"<title>Posts (2)</title>", `<a href="/posts/1">Hello</a>`, `<button class="primary">New</button>`, "<nav>[posts]{route}</nav>"} {
		if !strings.Contains(index, want) {
			t.Errorf("index lacks %q:\n%s", want, index)
		}
	}

	form := get("/posts/create")
	if !strings.Contains(form, `value="Untitled"`) || !strings.Contains(form, `name="_method" value="PUT"`) || !strings.Contains(form, `<title>App</title>`) {
		t.Errorf("create form:\n%s", form)
	}
	token := between(form, `name="_token" value="`, `"`)
	if token == "" {
		t.Fatalf("no CSRF token in form:\n%s", form)
	}

	resp, err := client.PostForm(srv.URL+"/posts", url.Values{"title": {"<b>x"}, "_token": {token}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/posts/create" {
		t.Fatalf("invalid POST = %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	again := get("/posts/create")
	if !strings.Contains(again, `value="&lt;b&gt;x"`) || !strings.Contains(again, "<em>The title field must be at least 5 characters.</em>") {
		t.Errorf("form after failed submit (old input must be escaped):\n%s", again)
	}

	resp, _ = client.PostForm(srv.URL+"/posts", url.Values{"title": {"Hello world"}, "_token": {token}})
	resp.Body.Close()
	if after := get("/posts"); !strings.Contains(after, `<p class="flash">Created Hello world</p>`) {
		t.Errorf("flash missing:\n%s", after)
	}
	if after := get("/posts"); strings.Contains(after, "flash") {
		t.Error("flash shown twice")
	}
}

func between(s, start, end string) string {
	_, rest, ok := strings.Cut(s, start)
	if !ok {
		return ""
	}
	v, _, _ := strings.Cut(rest, end)
	return v
}

func TestHelpers(t *testing.T) {
	e := newEngine(t, views(), nil, false)
	out, err := e.String("helpers", map[string]any{
		"body": "Hello world", "when": time.Date(2025, 3, 4, 0, 0, 0, 0, time.UTC),
		"tags": []string{"go", "web"}, "multi": "a<b>\nc", "obj": map[string]string{"x": "</script>"},
	})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(out, "|")
	want := []string{"/assets/app.css?v=", "Hello…", "comments", "comment", "2025-03-04", "none", "go, web", "a&lt;b&gt;<br>\nc"}
	for i, w := range want {
		if !strings.HasPrefix(parts[i], w) {
			t.Errorf("part %d = %q, want prefix %q", i, parts[i], w)
		}
	}
	if !strings.Contains(out, `\u003c/script\u003e`) || strings.Contains(out, "</script>;") {
		t.Errorf("json in script must be escaped: %s", out)
	}
	if !strings.HasSuffix(out, "GO") {
		t.Errorf("upper: %s", out)
	}

	// Struct data exposes exported fields; missing keys render empty.
	got, _ := e.String("plain", struct{ Name string }{"Ann"})
	if got != "Hello Ann" {
		t.Errorf("struct data = %q", got)
	}
	if _, err := e.String("nope", nil); err == nil {
		t.Error("missing template should fail")
	}
	if !e.Has("posts.index") || !e.Has("partials/nav") || e.Has("posts/missing") {
		t.Error("Has")
	}
}

func TestParseErrors(t *testing.T) {
	bad := views()
	bad["posts/broken.html"] = &fstest.MapFile{Data: []byte(`{{extends "layouts/nope"}}{{define "content"}}x{{end}}`)}
	if _, err := view.New(view.Config{FS: bad}); err == nil || !strings.Contains(err.Error(), `extends "layouts/nope"`) {
		t.Errorf("unknown layout: %v", err)
	}
	syntax := views()
	syntax["posts/oops.html"] = &fstest.MapFile{Data: []byte("line one\n{{if}}")}
	if _, err := view.New(view.Config{FS: syntax}); err == nil || !strings.Contains(err.Error(), "posts/oops") {
		t.Errorf("syntax error: %v", err)
	}
}

func TestReload(t *testing.T) {
	fsys := views()
	e := newEngine(t, fsys, nil, true)
	before, _ := e.String("plain", map[string]any{"Name": "A"})
	fsys["plain.html"] = &fstest.MapFile{Data: []byte("Bye {{.Name}}")}
	after, _ := e.String("plain", map[string]any{"Name": "A"})
	if before != "Hello A" || after != "Bye A" {
		t.Errorf("reload: %q -> %q", before, after)
	}
}

func TestCustomErrorPageAndComponents(t *testing.T) {
	e := newEngine(t, views(), nil, false)
	r := http.NewRouter()
	r.SetRenderer(e)
	r.Get("/component", func(c *http.Context) error { return c.Render(201, hello{"templ"}) })
	r.Build()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/missing", nil))
	if rec.Code != 404 || rec.Body.String() != "custom 404: Not Found" {
		t.Errorf("custom 404 = %d %q", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/component", nil))
	if rec.Code != 201 || rec.Body.String() != "<p>Hello, templ (GET)</p>" {
		t.Errorf("component = %d %q", rec.Code, rec.Body)
	}
}

// hello mimics a templ component.
type hello struct{ name string }

func (h hello) Render(ctx context.Context, w io.Writer) error {
	method := ctx.(*http.Context).Method()
	_, err := io.WriteString(w, "<p>Hello, "+h.name+" ("+method+")</p>")
	return err
}

func TestVite(t *testing.T) {
	tmpl := fstest.MapFS{"page.html": {Data: []byte(`{{vite "resources/js/app.js" "resources/css/app.css"}}`)}}
	manifest := `{
	  "resources/js/app.js": {"file": "assets/app-1a2b.js", "isEntry": true, "imports": ["_vendor.js"], "css": ["assets/app-9f.css"]},
	  "_vendor.js": {"file": "assets/vendor-3c.js", "css": ["assets/vendor-77.css"]},
	  "resources/css/app.css": {"file": "assets/app-5d.css", "isEntry": true}
	}`
	public := fstest.MapFS{"build/.vite/manifest.json": {Data: []byte(manifest)}}
	e, _ := view.New(view.Config{FS: tmpl, Public: public})
	out, err := e.String("page", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `<link rel="stylesheet" href="/build/assets/vendor-77.css"><link rel="stylesheet" href="/build/assets/app-9f.css">` +
		`<link rel="stylesheet" href="/build/assets/app-5d.css"><link rel="modulepreload" href="/build/assets/vendor-3c.js">` +
		`<script type="module" src="/build/assets/app-1a2b.js"></script>`
	if out != want {
		t.Errorf("build tags:\n got %s\nwant %s", out, want)
	}

	public["hot"] = &fstest.MapFile{Data: []byte("http://localhost:5173\n")}
	e, _ = view.New(view.Config{FS: tmpl, Public: public})
	out, _ = e.String("page", nil)
	if !strings.Contains(out, `src="http://localhost:5173/@vite/client"`) || !strings.Contains(out, `<link rel="stylesheet" href="http://localhost:5173/resources/css/app.css">`) {
		t.Errorf("dev tags: %s", out)
	}

	refresh := fstest.MapFS{"page.html": {Data: []byte(`{{viteReactRefresh}}`)}}
	e, _ = view.New(view.Config{FS: refresh, Public: public})
	if out, _ := e.String("page", nil); !strings.Contains(out, `import RefreshRuntime from "http://localhost:5173/@react-refresh"`) {
		t.Errorf("react refresh in dev: %s", out)
	}
	e, _ = view.New(view.Config{FS: refresh, Public: fstest.MapFS{}})
	if out, _ := e.String("page", nil); out != "" {
		t.Errorf("react refresh without a dev server: %q", out)
	}

	missing, _ := view.New(view.Config{FS: tmpl, Public: fstest.MapFS{}})
	if _, err := missing.String("page", nil); err == nil || !strings.Contains(err.Error(), "npm run build") {
		t.Errorf("missing manifest: %v", err)
	}
}
