package htmx_test

import (
	"encoding/json"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/isurutmv/torque/htmx"
	"github.com/isurutmv/torque/http"
	"github.com/isurutmv/torque/view"
)

type comp string

func newRouter(t *testing.T) *http.Router {
	t.Helper()
	r := http.NewRouter()
	engine, err := view.New(view.Config{FS: fstest.MapFS{
		"layouts/app.html": {Data: []byte(`<html><body>{{block "content" .}}{{end}}</body></html>`)},
		"posts/index.html": {Data: []byte(`{{extends "layouts/app"}}
{{define "content"}}<h1>Posts</h1>{{block "post-list" .}}<ul>{{range .posts}}<li>{{.}}</li>{{end}}</ul>{{end}}{{end}}`)},
	}, Router: r})
	if err != nil {
		t.Fatal(err)
	}
	r.SetRenderer(engine)
	r.Get("/posts", func(c *http.Context) error {
		return htmx.View(c, "posts/index", "post-list", http.Map{"posts": []string{"a", "b"}})
	})
	r.Get("/missing-block", func(c *http.Context) error {
		return htmx.View(c, "posts/index", "nope", nil)
	})
	r.Get("/info", func(c *http.Context) error {
		return c.JSON(200, http.Map{"req": htmx.IsRequest(c), "boosted": htmx.IsBoosted(c), "partial": htmx.IsPartial(c),
			"target": htmx.Target(c), "trigger": htmx.Trigger(c), "name": htmx.TriggerName(c),
			"url": htmx.CurrentURL(c), "prompt": htmx.Prompt(c)})
	})
	r.Post("/save", func(c *http.Context) error {
		htmx.TriggerEvent(c, "saved", map[string]int{"id": 3})
		htmx.TriggerEvent(c, "refreshList", nil)
		htmx.TriggerAfterSwap(c, "swapped", nil)
		htmx.TriggerAfterSettle(c, "settled", "x")
		htmx.PushURL(c, "/posts/3")
		htmx.Retarget(c, "#errors")
		htmx.Reswap(c, "outerHTML")
		htmx.Reselect(c, "#main")
		return c.String(200, "ok")
	})
	r.Post("/done", func(c *http.Context) error { return htmx.Redirect(c, "/posts") })
	r.Post("/go", func(c *http.Context) error { return htmx.Location(c, "/posts") })
	r.Post("/reload", func(c *http.Context) error { return htmx.Refresh(c) })
	r.Get("/poll", func(c *http.Context) error { return htmx.StopPolling(c) })
	r.Get("/pick", func(c *http.Context) error {
		return c.String(200, string(htmx.Pick(c, comp("partial"), comp("full"))))
	})
	r.Build()
	return r
}

func do(r nethttp.Handler, method, path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestFragments(t *testing.T) {
	r := newRouter(t)
	full := do(r, "GET", "/posts")
	if !strings.Contains(full.Body.String(), "<html><body><h1>Posts</h1><ul><li>a</li>") || full.Header().Get("Vary") != "HX-Request" {
		t.Errorf("full page = %s %v", full.Body.String(), full.Header())
	}
	part := do(r, "GET", "/posts", "HX-Request", "true")
	if part.Body.String() != "<ul><li>a</li><li>b</li></ul>" {
		t.Errorf("fragment = %q", part.Body.String())
	}
	// Boosted requests and history restores want the whole page.
	for _, h := range [][]string{{"HX-Boosted", "true"}, {"HX-History-Restore-Request", "true"}} {
		if w := do(r, "GET", "/posts", "HX-Request", "true", h[0], h[1]); !strings.Contains(w.Body.String(), "<html>") {
			t.Errorf("%s got %q", h[0], w.Body.String())
		}
	}
	if w := do(r, "GET", "/missing-block", "HX-Request", "true"); w.Code != 500 {
		t.Errorf("missing block = %d", w.Code)
	}
	if w := do(r, "GET", "/pick", "HX-Request", "true"); w.Body.String() != "partial" {
		t.Errorf("pick = %q", w.Body.String())
	}
	if w := do(r, "GET", "/pick"); w.Body.String() != "full" {
		t.Errorf("pick = %q", w.Body.String())
	}
}

func TestRequestHeaders(t *testing.T) {
	r := newRouter(t)
	w := do(r, "GET", "/info", "HX-Request", "true", "HX-Target", "list", "HX-Trigger", "btn", "HX-Trigger-Name", "save",
		"HX-Current-URL", "http://x/posts", "HX-Prompt", "yes%20please")
	var got map[string]any
	json.Unmarshal(w.Body.Bytes(), &got)
	if got["req"] != true || got["partial"] != true || got["target"] != "list" || got["trigger"] != "btn" ||
		got["name"] != "save" || got["url"] != "http://x/posts" || got["prompt"] != "yes please" {
		t.Errorf("info = %v", got)
	}
}

func TestResponseHeaders(t *testing.T) {
	r := newRouter(t)
	w := do(r, "POST", "/save", "HX-Request", "true")
	h := w.Header()
	var trig map[string]any
	json.Unmarshal([]byte(h.Get("HX-Trigger")), &trig)
	if trig["saved"].(map[string]any)["id"] != float64(3) || len(trig) != 2 {
		t.Errorf("HX-Trigger = %s", h.Get("HX-Trigger"))
	}
	for k, v := range map[string]string{"HX-Push-Url": "/posts/3", "HX-Retarget": "#errors", "HX-Reswap": "outerHTML",
		"HX-Reselect": "#main", "HX-Trigger-After-Swap": `{"swapped":null}`, "HX-Trigger-After-Settle": `{"settled":"x"}`} {
		if h.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, h.Get(k), v)
		}
	}
	if w := do(r, "POST", "/done", "HX-Request", "true"); w.Code != 200 || w.Header().Get("HX-Redirect") != "/posts" {
		t.Errorf("htmx redirect = %d %v", w.Code, w.Header())
	}
	if w := do(r, "POST", "/done"); w.Code != 303 || w.Header().Get("Location") != "/posts" {
		t.Errorf("plain redirect = %d", w.Code)
	}
	if w := do(r, "POST", "/go", "HX-Request", "true"); w.Header().Get("HX-Location") != "/posts" {
		t.Errorf("location = %v", w.Header())
	}
	if w := do(r, "POST", "/reload", "HX-Request", "true"); w.Header().Get("HX-Refresh") != "true" {
		t.Errorf("refresh = %v", w.Header())
	}
	if w := do(r, "GET", "/poll"); w.Code != 286 {
		t.Errorf("stop polling = %d", w.Code)
	}
}
