package http

import "testing"

func TestVersionGroups(t *testing.T) {
	r := NewRouter()
	r.Version("v1", func(r *Router) {
		r.Get("/posts", func(c *Context) error { return c.String(200, "v1 "+APIVersion(c)) }).Name("posts.index")
	})
	r.Version("v2", func(r *Router) {
		r.Get("/posts", func(c *Context) error { return c.String(200, "v2 "+APIVersion(c)) }).Name("posts.index")
	})
	r.Get("/plain", func(c *Context) error { return c.String(200, "["+APIVersion(c)+"]") })
	if rec := do(t, r, "GET", "/v1/posts"); rec.Body.String() != "v1 v1" {
		t.Errorf("v1 = %q", rec.Body)
	}
	if rec := do(t, r, "GET", "/v2/posts"); rec.Body.String() != "v2 v2" {
		t.Errorf("v2 = %q", rec.Body)
	}
	if rec := do(t, r, "GET", "/plain"); rec.Body.String() != "[]" {
		t.Errorf("plain = %q", rec.Body)
	}
	if u, err := r.URL("v2.posts.index"); err != nil || u != "/v2/posts" {
		t.Errorf("URL = %q, %v", u, err)
	}
}
