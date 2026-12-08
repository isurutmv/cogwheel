package http

import (
	"fmt"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func do(t *testing.T, h nethttp.Handler, method, target string, body ...string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if len(body) > 0 {
		r = strings.NewReader(body[0])
	}
	req := httptest.NewRequest(method, target, r)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func echoRoute(c *Context) error {
	var parts []string
	for _, p := range c.Route().params {
		parts = append(parts, p+"="+c.Param(p))
	}
	return c.String(StatusOK, c.Route().Pattern()+" "+strings.Join(parts, ","))
}

func TestRouteMatching(t *testing.T) {
	r := NewRouter()
	for _, p := range []string{
		"/", "/users", "/users/new", "/users/{id}", "/users/{id}/posts/{post}",
		"/users/{id}/edit", "/files/{path...}", "/u/{name}/settings", "/u/{name}/{tab}",
		"/static/{file...}", "/search/",
	} {
		r.Get(p, echoRoute)
	}

	cases := []struct{ path, want string }{
		{"/", "/ "},
		{"/users", "/users "},
		{"/users/new", "/users/new "}, // static wins over {id}
		{"/users/42", "/users/{id} id=42"},
		{"/users/42/edit", "/users/{id}/edit id=42"},
		{"/users/42/posts/7", "/users/{id}/posts/{post} id=42,post=7"},
		{"/files/a/b/c.txt", "/files/{path...} path=a/b/c.txt"},
		{"/files/", "/files/{path...} path="},
		{"/u/ada/settings", "/u/{name}/settings name=ada"},
		{"/u/ada/billing", "/u/{name}/{tab} name=ada,tab=billing"}, // backtracking from static
		{"/users/new/edit", "/users/{id}/edit id=new"},             // backtracking from static "/users/new"
		{"/search/", "/search/ "},
	}
	for _, tc := range cases {
		rec := do(t, r, "GET", tc.path)
		if rec.Code != 200 || rec.Body.String() != tc.want {
			t.Errorf("GET %s = %d %q, want %q", tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

func TestMethodHandling(t *testing.T) {
	r := NewRouter()
	r.Get("/items", func(c *Context) error { return c.String(200, "list") })
	r.Post("/items", func(c *Context) error { return c.String(201, "created") })
	r.Handle("PURGE", "/items", func(c *Context) error { return c.String(200, "purged") })

	if rec := do(t, r, "POST", "/items"); rec.Code != 201 {
		t.Fatalf("POST = %d", rec.Code)
	}
	if rec := do(t, r, "PURGE", "/items"); rec.Body.String() != "purged" {
		t.Fatalf("custom method = %q", rec.Body.String())
	}
	if rec := do(t, r, "HEAD", "/items"); rec.Code != 200 {
		t.Fatalf("HEAD should use the GET route, got %d", rec.Code)
	}

	rec := do(t, r, "DELETE", "/items")
	if rec.Code != 405 {
		t.Fatalf("DELETE = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET, HEAD, POST, PURGE, OPTIONS" {
		t.Fatalf("Allow = %q", got)
	}

	rec = do(t, r, "OPTIONS", "/items")
	if rec.Code != 204 || rec.Header().Get("Allow") == "" {
		t.Fatalf("OPTIONS = %d, Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}

	if rec := do(t, r, "GET", "/nope"); rec.Code != 404 {
		t.Fatalf("unknown path = %d", rec.Code)
	}
}

func TestTrailingSlashRedirect(t *testing.T) {
	r := NewRouter()
	r.Get("/users", func(c *Context) error { return nil })
	r.Get("/docs/", func(c *Context) error { return nil })
	r.Post("/submit", func(c *Context) error { return nil })

	rec := do(t, r, "GET", "/users/?page=2")
	if rec.Code != 301 || rec.Header().Get("Location") != "/users?page=2" {
		t.Fatalf("got %d Location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do(t, r, "GET", "/docs"); rec.Code != 301 || rec.Header().Get("Location") != "/docs/" {
		t.Fatalf("got %d Location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do(t, r, "POST", "/submit/"); rec.Code != 308 {
		t.Fatalf("non-GET redirects must preserve the method (308), got %d", rec.Code)
	}

	r2 := NewRouter()
	r2.SetRedirectTrailingSlash(false)
	r2.Get("/users", func(c *Context) error { return nil })
	if rec := do(t, r2, "GET", "/users/"); rec.Code != 404 {
		t.Fatalf("redirects disabled: got %d", rec.Code)
	}
}

func TestNoOpenRedirectViaDoubleSlash(t *testing.T) {
	r := NewRouter()
	r.Get("/{a}/{b}", func(c *Context) error { return nil })
	for _, path := range []string{"//evil.com/", "/\\evil.com/"} {
		req := httptest.NewRequest("GET", "/", nil)
		req.URL.Path = path
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if loc := rec.Header().Get("Location"); loc != "" {
			t.Fatalf("path %q redirected to %q", path, loc)
		}
	}
}

func TestGroupsAndMiddlewareOrder(t *testing.T) {
	var trail []string
	mark := func(name string) Middleware {
		return func(next HandlerFunc) HandlerFunc {
			return func(c *Context) error {
				trail = append(trail, name)
				return next(c)
			}
		}
	}

	r := NewRouter()
	r.Use(mark("global"))
	r.Middleware(mark("auth")).Group("/admin", func(r *Router) {
		r.Use(mark("group"))
		r.Get("/users", func(c *Context) error {
			trail = append(trail, "handler")
			return nil
		}).Middleware(mark("route"))
	})
	r.Use(mark("global2")) // registered after routes; still applies

	do(t, r, "GET", "/admin/users")
	want := "global,global2,auth,group,route,handler"
	if got := strings.Join(trail, ","); got != want {
		t.Fatalf("order = %s, want %s", got, want)
	}

	trail = nil
	do(t, r, "GET", "/missing")
	if got := strings.Join(trail, ","); got != "global,global2" {
		t.Fatalf("404 should run only global middleware, got %s", got)
	}
}

func TestPreMiddlewareCanRewrite(t *testing.T) {
	r := NewRouter()
	r.Pre(func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			if m := c.Request().Header.Get("X-HTTP-Method-Override"); m != "" {
				c.Request().Method = m
			}
			return next(c)
		}
	})
	r.Delete("/posts/{id}", func(c *Context) error { return c.String(200, "deleted "+c.Param("id")) })

	req := httptest.NewRequest("POST", "/posts/5", nil)
	req.Header.Set("X-HTTP-Method-Override", "DELETE")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Body.String() != "deleted 5" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestNamedRoutesAndURLs(t *testing.T) {
	r := NewRouter()
	r.Get("/posts/{post}/comments/{comment}", echoRoute).Name("posts.comments.show")
	r.Name("admin.").Prefix("/admin").Get("/files/{path...}", echoRoute).Name("files")

	u, err := r.URL("posts.comments.show", 7, "a b")
	if err != nil || u != "/posts/7/comments/a%20b" {
		t.Fatalf("URL = %q, %v", u, err)
	}
	u, err = r.URL("admin.files", "docs/read me.md")
	if err != nil || u != "/admin/files/docs/read%20me.md" {
		t.Fatalf("URL = %q, %v", u, err)
	}
	if _, err := r.URL("posts.comments.show", 1); err == nil {
		t.Fatal("expected error for missing parameter")
	}
	if _, err := r.URL("nope"); err == nil {
		t.Fatal("expected error for unknown route")
	}

	defer func() {
		if recover() == nil {
			t.Fatal("duplicate names should panic")
		}
	}()
	r.Get("/other", echoRoute).Name("posts.comments.show")
}

func TestInvalidPatternsPanic(t *testing.T) {
	for _, p := range []string{"/users/{id", "/users/x{id}", "/users/{id}x", "/f/{p...}/x", "/{a}/{a}", "/{1x}"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("pattern %q should panic", p)
				}
			}()
			NewRouter().Get(p, echoRoute)
		}()
	}
}

func TestConflictingRoutesPanic(t *testing.T) {
	r := NewRouter()
	r.Get("/users/{id}", echoRoute)
	defer func() {
		if recover() == nil {
			t.Fatal("same shape with a different param name should panic")
		}
	}()
	r.Get("/users/{user}", echoRoute)
}

func TestRegistrationAfterServingPanics(t *testing.T) {
	r := NewRouter()
	r.Get("/", echoRoute)
	do(t, r, "GET", "/")
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	r.Get("/late", echoRoute)
}

type photoController struct{}

func (photoController) Index(c *Context) error   { return c.String(200, "index") }
func (photoController) Create(c *Context) error  { return c.String(200, "create") }
func (photoController) Store(c *Context) error   { return c.String(201, "store") }
func (photoController) Show(c *Context) error    { return c.String(200, "show "+c.Param("photo")) }
func (photoController) Update(c *Context) error  { return c.String(200, "update "+c.Param("photo")) }
func (photoController) Destroy(c *Context) error { return c.String(200, "destroy") }

func TestResourceWithHyphenatedName(t *testing.T) {
	r := NewRouter()
	r.Resource("blog-posts", photoController{}) // must not panic
	if u, err := r.URL("blog-posts.show", 1); err != nil || u != "/blog-posts/1" {
		t.Fatalf("URL = %q, %v", u, err)
	}
}

func TestResource(t *testing.T) {
	r := NewRouter()
	r.Resource("photos", photoController{})
	r.APIResource("api/categories", photoController{})

	cases := []struct{ method, path, want string }{
		{"GET", "/photos", "index"},
		{"GET", "/photos/create", "create"},
		{"POST", "/photos", "store"},
		{"GET", "/photos/9", "show 9"},
		{"PATCH", "/photos/9", "update 9"},
		{"PUT", "/photos/9", "update 9"},
		{"DELETE", "/photos/9", "destroy"},
	}
	for _, tc := range cases {
		if rec := do(t, r, tc.method, tc.path); rec.Body.String() != tc.want {
			t.Errorf("%s %s = %q, want %q", tc.method, tc.path, rec.Body.String(), tc.want)
		}
	}
	// Edit is not implemented, so it is not registered.
	if rec := do(t, r, "GET", "/photos/9/edit"); rec.Code != 404 {
		t.Errorf("edit should not exist, got %d", rec.Code)
	}
	// APIResource has no create route, so "create" is treated as an id.
	if rec := do(t, r, "GET", "/api/categories/create"); rec.Body.String() != "show " {
		t.Errorf("api create = %q (param is named category, so photo is empty)", rec.Body.String())
	}
	if u, _ := r.URL("categories.show", 3); u != "/api/categories/3" {
		t.Errorf("URL = %q", u)
	}
	if u, _ := r.URL("photos.update", 3); u != "/photos/3" {
		t.Errorf("URL = %q", u)
	}
}

func TestResourceOnlyExcept(t *testing.T) {
	r := NewRouter()
	locked := func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error { return c.String(401, "locked") }
	}
	r.Resource("photos", photoController{}, Only("index", "show"))
	r.Middleware(locked).Resource("photos", photoController{}, Except("index", "show"))
	for _, tc := range []struct{ method, path, want string }{
		{"GET", "/photos", "index"},
		{"GET", "/photos/3", "show 3"},
		{"GET", "/photos/create", "locked"},
		{"POST", "/photos", "locked"},
		{"PUT", "/photos/3", "locked"},
		{"DELETE", "/photos/3", "locked"},
	} {
		if rec := do(t, r, tc.method, tc.path); rec.Body.String() != tc.want {
			t.Errorf("%s %s = %q, want %q", tc.method, tc.path, rec.Body.String(), tc.want)
		}
	}
	if u, err := r.URL("photos.create"); err != nil || u != "/photos/create" {
		t.Errorf("URL = %q, %v", u, err)
	}
}

func TestSingular(t *testing.T) {
	// Irregular words ("status", "news") need ResourceParam.
	for in, want := range map[string]string{"photos": "photo", "categories": "category", "boxes": "box", "addresses": "address", "sheep": "sheep", "glass": "glass", "blog-posts": "blog_post"} {
		if got := singular(in); got != want {
			t.Errorf("singular(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStaticFiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app.css"), []byte("body{}"), 0o600)
	os.MkdirAll(filepath.Join(dir, "private"), 0o755)
	os.WriteFile(filepath.Join(dir, "private", "secret.txt"), []byte("s"), 0o600)

	r := NewRouter()
	r.Static("/assets", dir)
	r.Prefix("/v1").StaticFS("/embedded", fstest.MapFS{
		"docs/index.html": {Data: []byte("<h1>docs</h1>")},
		"logo.svg":        {Data: []byte("<svg/>")},
	})

	if rec := do(t, r, "GET", "/assets/app.css"); rec.Code != 200 || rec.Body.String() != "body{}" {
		t.Fatalf("css = %d %q", rec.Code, rec.Body.String())
	}
	if rec := do(t, r, "GET", "/assets/private/"); rec.Code != 404 {
		t.Fatalf("directory listing must be disabled, got %d", rec.Code)
	}
	if rec := do(t, r, "GET", "/assets/../go.mod"); rec.Code == 200 && strings.Contains(rec.Body.String(), "module") {
		t.Fatal("path traversal")
	}
	if rec := do(t, r, "GET", "/v1/embedded/logo.svg"); rec.Body.String() != "<svg/>" {
		t.Fatalf("embedded = %d %q", rec.Code, rec.Body.String())
	}
	if rec := do(t, r, "GET", "/v1/embedded/docs/"); !strings.Contains(rec.Body.String(), "docs") {
		t.Fatalf("index.html = %d %q", rec.Code, rec.Body.String())
	}
}

func TestMountStdHandler(t *testing.T) {
	r := NewRouter()
	mux := nethttp.NewServeMux()
	mux.HandleFunc("/ping", func(w nethttp.ResponseWriter, req *nethttp.Request) {
		fmt.Fprint(w, "pong "+req.Method)
	})
	r.Prefix("/legacy").Mount("/v0", mux)

	if rec := do(t, r, "POST", "/legacy/v0/ping"); rec.Body.String() != "pong POST" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestRoutesListing(t *testing.T) {
	r := NewRouter()
	r.Use(func(next HandlerFunc) HandlerFunc { return next })
	r.Get("/a/{id}", echoRoute).Name("a")
	infos := r.Routes()
	if len(infos) != 1 || infos[0].Name != "a" || infos[0].Pattern != "/a/{id}" || infos[0].Middleware != 1 || infos[0].Params[0] != "id" {
		t.Fatalf("Routes() = %+v", infos)
	}
	if infos[0].Handler != "http.echoRoute" {
		t.Errorf("Handler = %q", infos[0].Handler)
	}

	r2 := NewRouter()
	r2.Resource("photos", &photoController{})
	r2.Get("/x", func(c *Context) error { return nil })
	r2.Static("/assets", t.TempDir())
	got := map[string]string{}
	for _, info := range r2.Routes() {
		got[info.Pattern+" "+info.Methods[0]] = info.Handler
	}
	for key, want := range map[string]string{
		"/photos/{photo} GET":       "(*http.photoController).Show",
		"/x GET":                    "closure",
		"/assets/{filepath...} GET": "static files",
	} {
		if got[key] != want {
			t.Errorf("%s handler = %q, want %q", key, got[key], want)
		}
	}
}

func TestRouteInfoHasTheHandlersLocation(t *testing.T) {
	r := NewRouter()
	r.Get("/x", locatedHandler)
	info := r.Routes()[0]
	if !strings.HasSuffix(info.File, "router_test.go") || info.Line == 0 {
		t.Errorf("location = %s:%d", info.File, info.Line)
	}
}

func locatedHandler(c *Context) error { return nil }
