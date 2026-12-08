package http

import (
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// FuzzRouter sends arbitrary paths to a router with every kind of route: it
// must never panic, and parameters must never span segments they shouldn't.
func FuzzRouter(f *testing.F) {
	for _, s := range []string{"/", "/users/7", "/users/7/posts/9", "/files/a/b/c.txt", "//x", "/users/%2F", "/a/../b", "/static/app.css", "/users/", "/\x00"} {
		f.Add(s)
	}
	r := NewRouter()
	ok := func(c *Context) error { return c.String(200, "ok") }
	r.Get("/", ok)
	r.Get("/static/app.css", ok)
	r.Get("/users/{id}", func(c *Context) error {
		if strings.Contains(c.Param("id"), "/") {
			panic("a {param} matched a slash: " + c.Param("id"))
		}
		return nil
	})
	r.Get("/users/{id}/posts/{post}", ok)
	r.Get("/files/{path...}", ok)
	r.Post("/users", ok)
	r.Build()
	f.Fuzz(func(t *testing.T, path string) {
		req, err := nethttp.NewRequest("GET", "http://x"+path, nil)
		if err != nil {
			return
		}
		r.ServeHTTP(httptest.NewRecorder(), req)
	})
}

// FuzzParsePattern checks that any route pattern is either accepted or refused
// with an error, never a panic.
func FuzzParsePattern(f *testing.F) {
	for _, s := range []string{"/", "/users/{id}", "/files/{path...}", "/{a}/{b}", "/{", "/}", "/{a...}/x", "/{}", "users", "/a//b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, p string) { _, _, _ = parsePattern(p) })
}

type fuzzBindTarget struct {
	Name   string            `json:"name" form:"name"`
	Age    int               `json:"age" form:"age"`
	Ratio  float64           `json:"ratio" form:"ratio"`
	OK     bool              `json:"ok" form:"ok"`
	Tags   []string          `json:"tags" form:"tags"`
	IDs    []int64           `json:"ids" form:"ids"`
	Meta   map[string]string `json:"meta"`
	Nested struct {
		X *int `json:"x"`
	} `json:"nested"`
	When string `query:"when"`
}

// FuzzBind binds arbitrary bodies, as JSON and as forms: errors are fine,
// panics aren't.
func FuzzBind(f *testing.F) {
	f.Add(`{"name":"ann","age":3,"tags":["a"],"nested":{"x":1}}`, "name=ann&age=3&tags=a&tags=b&ids=1")
	f.Add(`[1,2]`, "age=notanumber&ok=maybe")
	f.Add(`{"age":1e400}`, "%zz=1")
	r := NewRouter()
	r.Post("/json", func(c *Context) error { var v fuzzBindTarget; _ = c.Bind(&v); return nil })
	r.Post("/form", func(c *Context) error { var v fuzzBindTarget; _ = c.Bind(&v); return nil })
	r.Build()
	f.Fuzz(func(t *testing.T, jsonBody, formBody string) {
		req := httptest.NewRequest("POST", "/json?when=now", strings.NewReader(jsonBody))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(httptest.NewRecorder(), req)
		req = httptest.NewRequest("POST", "/form", strings.NewReader(formBody))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.ServeHTTP(httptest.NewRecorder(), req)
	})
}
