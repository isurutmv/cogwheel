package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestJSONAndStringResponses(t *testing.T) {
	r := NewRouter()
	r.Get("/json", func(c *Context) error { return c.JSON(201, Map{"ok": true}) })
	r.Get("/text", func(c *Context) error { return c.String(200, "hi") })
	r.Get("/html", func(c *Context) error { return c.HTML(200, "<b>x</b>") })
	r.Get("/bad-json", func(c *Context) error { return c.JSON(200, Map{"ch": make(chan int)}) })
	r.Get("/empty", func(c *Context) error { return c.NoContent(204) })

	rec := do(t, r, "GET", "/json")
	if rec.Code != 201 || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" || strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("json: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if rec := do(t, r, "GET", "/text"); rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" || rec.Body.String() != "hi" {
		t.Fatal("text")
	}
	if rec := do(t, r, "GET", "/html"); !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatal("html")
	}
	// An encoding failure happens before anything is written, so we get a clean 500.
	if rec := do(t, r, "GET", "/bad-json"); rec.Code != 500 {
		t.Fatalf("bad json = %d", rec.Code)
	}
	if rec := do(t, r, "GET", "/empty"); rec.Code != 204 || rec.Body.Len() != 0 {
		t.Fatal("no content")
	}
}

func TestQueryHelpers(t *testing.T) {
	r := NewRouter()
	r.Get("/s", func(c *Context) error {
		return c.JSON(200, Map{
			"q":     c.Query("q"),
			"def":   c.QueryDefault("missing", "fallback"),
			"page":  c.QueryInt("page", 1),
			"bad":   c.QueryInt("bad", 7),
			"draft": c.QueryBool("draft", false),
		})
	})
	rec := do(t, r, "GET", "/s?q=go+lang&page=3&bad=x&draft=on")
	var got map[string]any
	json.Unmarshal(rec.Body.Bytes(), &got)
	if got["q"] != "go lang" || got["def"] != "fallback" || got["page"] != 3.0 || got["bad"] != 7.0 || got["draft"] != true {
		t.Fatalf("got %v", got)
	}
}

func TestParamInt(t *testing.T) {
	r := NewRouter()
	r.Get("/u/{id}", func(c *Context) error {
		id, err := c.ParamInt("id")
		if err != nil {
			return err
		}
		return c.JSON(200, id)
	})
	if rec := do(t, r, "GET", "/u/12"); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if rec := do(t, r, "GET", "/u/abc"); rec.Code != 404 {
		t.Fatalf("non-numeric id should be a 404, got %d", rec.Code)
	}
}

type bindInput struct {
	ID    int           `param:"id"`
	Name  string        `json:"name" form:"name"`
	Age   int           `json:"age" form:"age"`
	Tags  []string      `json:"tags" form:"tags"`
	Draft bool          `query:"draft"`
	Limit *int          `query:"limit"`
	Wait  time.Duration `query:"wait"`
	When  time.Time     `query:"when"`
	Agent string        `header:"User-Agent"`
	Embedded
	ignored string //nolint:unused
}

type Embedded struct {
	Note string `json:"note" form:"note"`
}

func bindRouter(t *testing.T, got *bindInput) *Router {
	t.Helper()
	r := NewRouter()
	r.Post("/items/{id}", func(c *Context) error {
		*got = bindInput{}
		if err := c.Bind(got); err != nil {
			return err
		}
		return c.NoContent(204)
	})
	return r
}

func TestBindJSON(t *testing.T) {
	var got bindInput
	r := bindRouter(t, &got)
	req := httptest.NewRequest("POST", "/items/5?draft=true&limit=10&wait=2s&when=2026-12-04T10:00:00Z", strings.NewReader(`{"id":99,"name":"Ada","age":36,"tags":["a","b"],"note":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "tests")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 204 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if got.ID != 5 {
		t.Errorf("route param must win over body, ID = %d", got.ID)
	}
	if got.Name != "Ada" || got.Age != 36 || len(got.Tags) != 2 || got.Note != "hi" {
		t.Errorf("body fields: %+v", got)
	}
	if !got.Draft || got.Limit == nil || *got.Limit != 10 || got.Wait != 2*time.Second || got.When.Year() != 2026 || got.Agent != "tests" {
		t.Errorf("query/header fields: %+v", got)
	}
}

func TestBindForm(t *testing.T) {
	var got bindInput
	r := bindRouter(t, &got)
	req := httptest.NewRequest("POST", "/items/1", strings.NewReader("name=Grace&age=&tags=x&tags=y&note=n"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 204 || got.Name != "Grace" || got.Age != 0 || strings.Join(got.Tags, ",") != "x,y" || got.Note != "n" {
		t.Fatalf("%d %+v", rec.Code, got)
	}
}

func TestBindMultipartFile(t *testing.T) {
	type upload struct {
		Title  string                  `form:"title"`
		Avatar *multipart.FileHeader   `form:"avatar"`
		Docs   []*multipart.FileHeader `form:"docs"`
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("title", "me")
	fw, _ := mw.CreateFormFile("avatar", "me.png")
	fw.Write([]byte("png-bytes"))
	for _, n := range []string{"a.pdf", "b.pdf"} {
		fw, _ := mw.CreateFormFile("docs", n)
		fw.Write([]byte(n))
	}
	mw.Close()

	var got upload
	r := NewRouter()
	r.Post("/up", func(c *Context) error { return c.Bind(&got) })
	req := httptest.NewRequest("POST", "/up", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 || got.Title != "me" || got.Avatar == nil || got.Avatar.Filename != "me.png" || len(got.Docs) != 2 {
		t.Fatalf("%d %+v", rec.Code, got)
	}
}

func TestBindErrors(t *testing.T) {
	var got bindInput
	r := bindRouter(t, &got)
	cases := []struct {
		name, ct, body string
		status         int
		message        string
	}{
		{"malformed", "application/json", `{"name":`, 400, "Malformed JSON body."},
		{"wrong type", "application/json", `{"age":"old"}`, 400, `Invalid value for field "age".`},
		{"bad form int", "application/x-www-form-urlencoded", "age=abc", 400, `Invalid value for "age".`},
		{"unsupported", "text/csv", "a,b", 415, "Unsupported Media Type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/items/1", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.ct)
			req.Header.Set("Accept", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			var body map[string]any
			json.Unmarshal(rec.Body.Bytes(), &body)
			if rec.Code != tc.status || body["message"] != tc.message {
				t.Fatalf("got %d %v", rec.Code, body)
			}
		})
	}
}

func TestBindBodyTooLarge(t *testing.T) {
	r := NewRouter()
	r.Post("/x", func(c *Context) error {
		c.Request().Body = nethttp.MaxBytesReader(c.Response(), c.Request().Body, 8)
		var v map[string]any
		return c.Bind(&v)
	})
	req := httptest.NewRequest("POST", "/x", strings.NewReader(`{"a":"this is far too long"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestRedirects(t *testing.T) {
	r := NewRouter()
	r.Get("/posts/{id}", echoRoute).Name("posts.show")
	r.Get("/go", func(c *Context) error { return c.RedirectRoute("posts.show", 3) })
	r.Get("/back", func(c *Context) error { return c.Back("/home") })
	r.Get("/moved", func(c *Context) error { return c.Redirect("/new", StatusMovedPermanently) })

	if rec := do(t, r, "GET", "/go"); rec.Code != 302 || rec.Header().Get("Location") != "/posts/3" {
		t.Fatalf("route redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do(t, r, "GET", "/moved"); rec.Code != 301 {
		t.Fatalf("moved: %d", rec.Code)
	}

	req := httptest.NewRequest("GET", "http://example.com/back", nil)
	req.Header.Set("Referer", "http://example.com/form?x=1")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Header().Get("Location") != "http://example.com/form?x=1" {
		t.Fatalf("same-host back: %q", rec.Header().Get("Location"))
	}

	req = httptest.NewRequest("GET", "http://example.com/back", nil)
	req.Header.Set("Referer", "https://evil.example/phish")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Header().Get("Location") != "/home" {
		t.Fatalf("foreign referer must use fallback, got %q", rec.Header().Get("Location"))
	}
}

func TestContextIsAContext(t *testing.T) {
	r := NewRouter()
	type key struct{}
	r.Get("/", func(c *Context) error {
		var ctx context.Context = c
		if ctx.Value(key{}) != "v" {
			return errors.New("value not visible through Context")
		}
		return c.NoContent(204)
	})
	req := httptest.NewRequest("GET", "/", nil)
	req = req.WithContext(context.WithValue(req.Context(), key{}, "v"))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 204 {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestStoreIsClearedBetweenRequests(t *testing.T) {
	r := NewRouter()
	r.Get("/set", func(c *Context) error { c.Set("user", "ada"); return nil })
	r.Get("/get", func(c *Context) error {
		if _, ok := c.Get("user"); ok {
			return errors.New("leaked value from a previous request")
		}
		return nil
	})
	for range 50 {
		do(t, r, "GET", "/set")
		if rec := do(t, r, "GET", "/get"); rec.Code != 200 {
			t.Fatal("request-scoped values leaked between requests")
		}
	}
}

func TestIPAndScheme(t *testing.T) {
	r := NewRouter()
	r.Get("/", func(c *Context) error { return c.String(200, c.IP()+" "+c.Scheme()) })

	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.9")
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Body.String() != "10.0.0.1 http" {
		t.Fatalf("untrusted proxy headers must be ignored: %q", rec.Body.String())
	}

	r2 := NewRouter()
	r2.SetTrustProxy(true)
	r2.Get("/", func(c *Context) error { return c.String(200, c.IP()+" "+c.Scheme()) })
	rec = httptest.NewRecorder()
	r2.ServeHTTP(rec, req)
	if rec.Body.String() != "203.0.113.9 https" {
		t.Fatalf("trusted: %q", rec.Body.String())
	}
}

func TestWrapMiddleware(t *testing.T) {
	setHeader := func(next nethttp.Handler) nethttp.Handler {
		return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			w.Header().Set("X-Std", "yes")
			next.ServeHTTP(w, r)
		})
	}
	block := func(next nethttp.Handler) nethttp.Handler {
		return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			if r.URL.Query().Get("deny") != "" {
				nethttp.Error(w, "denied", nethttp.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	var status int
	r := NewRouter()
	r.Use(func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			err := next(c)
			status = c.Response().Status()
			return err
		}
	})
	r.Use(WrapMiddleware(setHeader), WrapMiddleware(block))
	r.Get("/", func(c *Context) error { return c.String(200, "ok") })

	rec := do(t, r, "GET", "/")
	if rec.Body.String() != "ok" || rec.Header().Get("X-Std") != "yes" {
		t.Fatalf("got %q headers=%v", rec.Body.String(), rec.Header())
	}
	rec = do(t, r, "GET", "/?deny=1")
	if rec.Code != 403 || status != 403 {
		t.Fatalf("short-circuit: code=%d tracked=%d", rec.Code, status)
	}
}

// database/sql calls ctx.Done() from a background goroutine that can outlive the
// handler. The pooled Context must stay safe to use that way while it is recycled.
func TestContextMethodsAfterRelease(t *testing.T) {
	r := NewRouter()
	var mu sync.Mutex
	var kept []*Context
	r.Get("/", func(c *Context) error {
		mu.Lock()
		kept = append(kept, c)
		mu.Unlock()
		return c.NoContent(StatusNoContent)
	})
	r.Build()
	h := r
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 2000; i++ {
			mu.Lock()
			list := append([]*Context(nil), kept...)
			mu.Unlock()
			for _, c := range list {
				_ = c.Done()
				_ = c.Err()
				_ = c.Value("k")
				_, _ = c.Deadline()
			}
		}
	}()
	for i := 0; i < 500; i++ {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	}
	<-done
	mu.Lock()
	c := kept[0]
	mu.Unlock()
	if c.Err() != nil || c.Value("k") != nil {
		t.Error("a recycled Context should behave like context.Background()")
	}
}

func TestBeforeWrite(t *testing.T) {
	r := NewRouter()
	r.Use(func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			c.Response().BeforeWrite(func() { c.SetHeader("X-Hook", c.Path()) })
			err := next(c)
			c.Response().Commit()
			return err
		}
	})
	r.Get("/write", func(c *Context) error { return c.String(200, "ok") })
	r.Get("/silent", func(c *Context) error { return nil })
	r.Get("/fail", func(c *Context) error { return ErrNotFound })
	r.Build()
	for _, path := range []string{"/write", "/silent", "/fail"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Header().Get("X-Hook") != path {
			t.Errorf("%s: hook header = %q", path, rec.Header().Get("X-Hook"))
		}
	}
}

func TestFromContext(t *testing.T) {
	type key struct{}
	r := NewRouter()
	r.Get("/", func(c *Context) error {
		derived := context.WithValue(context.WithoutCancel(c), key{}, "x")
		switch {
		case FromContext(c) != c:
			return c.String(500, "the context itself")
		case FromContext(derived) != c:
			return c.String(500, "a derived context")
		case FromContext(context.Background()) != nil:
			return c.String(500, "outside a request")
		}
		return c.String(200, "ok")
	})
	if rec := do(t, r, "GET", "/"); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestIsLocalPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/":                   true,
		"/dashboard?tab=2":    true,
		"/a//b":               true,
		"//evil.com":          false,
		"/\\evil.com":         false,
		"https://evil.com":    false,
		"evil.com":            false,
		"":                    false,
		"/x\r\nSet-Cookie: a": false,
		"/\tx":                false,
	} {
		if got := IsLocalPath(p); got != want {
			t.Errorf("IsLocalPath(%q) = %v", p, got)
		}
	}
}
