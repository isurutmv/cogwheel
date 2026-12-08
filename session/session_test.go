package session_test

import (
	"crypto/rand"
	"fmt"
	"io"
	nethttp "net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/session"
)

type form struct {
	Title    string `form:"title" validate:"required|min:3"`
	Password string `form:"password" validate:"required"`
}

func app(t *testing.T, m *session.Manager, csrf ...session.CSRFConfig) *httptest.Server {
	t.Helper()
	r := http.NewRouter()
	r.Use(m.Middleware())
	if len(csrf) > 0 {
		r.Use(session.CSRF(csrf[0]))
	}
	r.Get("/put", func(c *http.Context) error {
		s := session.From(c)
		s.Put("name", c.Query("v"))
		s.Put("n", 42)
		s.Put("cart", map[string]int{"apples": 3})
		return c.String(200, "ok")
	})
	r.Get("/get", func(c *http.Context) error {
		s := session.From(c)
		cart, _ := session.Value[map[string]int](s, "cart")
		return c.String(200, fmt.Sprintf("%s|%d|%d", s.String("name"), s.Int("n"), cart["apples"]))
	})
	r.Get("/flash", func(c *http.Context) error {
		session.From(c).Flash("status", "Saved!")
		session.From(c).Now("now", "only now")
		return c.String(200, session.From(c).String("now"))
	})
	r.Get("/read-flash", func(c *http.Context) error {
		s := session.From(c)
		return c.String(200, s.String("status")+"|"+s.String("now"))
	})
	r.Get("/form", func(c *http.Context) error {
		s := session.From(c)
		return c.HTML(200, s.Errors().First("title")+"|"+s.Old("title")+"|"+s.Old("password", "none")+"|"+s.Token())
	})
	r.Post("/form", func(c *http.Context) error {
		var f form
		if err := c.Validate(&f); err != nil {
			return err
		}
		return c.String(200, "saved "+f.Title)
	})
	r.Get("/login", func(c *http.Context) error {
		s := session.From(c)
		s.Regenerate()
		s.Put("user", 7)
		return c.String(200, s.ID())
	})
	r.Get("/id", func(c *http.Context) error { return c.String(200, session.From(c).ID()) })
	r.Get("/silent", func(c *http.Context) error {
		session.From(c).Put("silent", true)
		return nil
	})
	r.Post("/webhooks/stripe", func(c *http.Context) error { return c.String(200, "hook") })
	r.Get("/app.css", func(c *http.Context) error { return c.Blob(200, "text/css", []byte("body{}")) })
	r.Build()
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

type browser struct {
	t      *testing.T
	base   string
	client *nethttp.Client
}

func newBrowser(t *testing.T, srv *httptest.Server) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, base: srv.URL, client: &nethttp.Client{
		Jar:           jar,
		CheckRedirect: func(*nethttp.Request, []*nethttp.Request) error { return nethttp.ErrUseLastResponse },
	}}
}

func (b *browser) do(method, path string, form url.Values, header ...string) (int, string, nethttp.Header) {
	b.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := nethttp.NewRequest(method, b.base+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out), resp.Header
}

func (b *browser) cookie(name string) string {
	u, _ := url.Parse(b.base)
	for _, c := range b.client.Jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func encrypter(t *testing.T) *crypt.Encrypter {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	e, err := crypt.New(k)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func managers(t *testing.T) map[string]*session.Manager {
	out := map[string]*session.Manager{}
	for _, cfg := range []session.Config{
		{Driver: "memory"},
		{Driver: "file", Files: t.TempDir()},
		{Driver: "cookie"},
	} {
		m, err := session.NewManager(cfg, session.WithEncrypter(encrypter(t)))
		if err != nil {
			t.Fatal(err)
		}
		out[cfg.Driver] = m
	}
	return out
}

func TestValuesPersist(t *testing.T) {
	for name, m := range managers(t) {
		t.Run(name, func(t *testing.T) {
			b := newBrowser(t, app(t, m))
			b.do("GET", "/put?v=ann", nil)
			if _, body, _ := b.do("GET", "/get", nil); body != "ann|42|3" {
				t.Errorf("get = %q", body)
			}
			// A fresh browser has its own session.
			if _, body, _ := newBrowser(t, app(t, m)).do("GET", "/get", nil); body != "|0|0" {
				t.Errorf("fresh browser = %q", body)
			}
			// A handler that writes nothing still saves.
			b.do("GET", "/silent", nil)
			if b.cookie("cogwheel_session") == "" {
				t.Error("no session cookie")
			}
		})
	}
}

func TestFlash(t *testing.T) {
	for name, m := range managers(t) {
		t.Run(name, func(t *testing.T) {
			b := newBrowser(t, app(t, m))
			if _, body, _ := b.do("GET", "/flash", nil); body != "only now" {
				t.Errorf("Now value in same request = %q", body)
			}
			if _, body, _ := b.do("GET", "/read-flash", nil); body != "Saved!|" {
				t.Errorf("next request = %q", body)
			}
			if _, body, _ := b.do("GET", "/read-flash", nil); body != "|" {
				t.Errorf("flash should be gone, got %q", body)
			}
		})
	}
}

func TestValidationRedirectsBack(t *testing.T) {
	for name, m := range managers(t) {
		t.Run(name, func(t *testing.T) {
			b := newBrowser(t, app(t, m))
			b.do("GET", "/form", nil)    // remembered as the page to go back to
			b.do("GET", "/app.css", nil) // not a page: must not replace it
			code, _, h := b.do("POST", "/form", url.Values{"title": {"ab"}, "password": {"hunter2"}})
			if code != 303 || h.Get("Location") != "/form" {
				t.Fatalf("POST = %d to %q", code, h.Get("Location"))
			}
			_, body, _ := b.do("GET", "/form", nil)
			parts := strings.Split(body, "|")
			if parts[0] != "The title field must be at least 3 characters." || parts[1] != "ab" || parts[2] != "none" {
				t.Errorf("form after redirect = %q (passwords must not be kept)", body)
			}
			if _, body, _ := b.do("GET", "/form", nil); strings.Split(body, "|")[0] != "" {
				t.Errorf("errors should last one request, got %q", body)
			}
			if code, body, _ := b.do("POST", "/form", url.Values{"title": {"Hello"}, "password": {"x"}}); code != 200 || body != "saved Hello" {
				t.Errorf("valid POST = %d %q", code, body)
			}
		})
	}
}

func TestCSRF(t *testing.T) {
	m, _ := session.NewManager(session.Config{Driver: "memory"})
	b := newBrowser(t, app(t, m, session.CSRFConfig{Except: []string{"/webhooks/*"}}))
	_, body, _ := b.do("GET", "/form", nil)
	token := strings.Split(body, "|")[3]
	if token == "" || b.cookie("XSRF-TOKEN") != token {
		t.Fatalf("token %q, cookie %q", token, b.cookie("XSRF-TOKEN"))
	}
	if code, body, _ := b.do("POST", "/form", url.Values{"title": {"Hello"}, "password": {"x"}}); code != 419 || !strings.Contains(body, "CSRF token mismatch") {
		t.Errorf("missing token = %d %q", code, body)
	}
	if code, _, _ := b.do("POST", "/form", url.Values{"title": {"Hello"}, "password": {"x"}, "_token": {"wrong"}}); code != 419 {
		t.Errorf("wrong token = %d", code)
	}
	if code, _, _ := b.do("POST", "/form", url.Values{"title": {"Hello"}, "password": {"x"}, "_token": {token}}); code != 200 {
		t.Errorf("form token = %d", code)
	}
	if code, _, _ := b.do("POST", "/form", url.Values{"title": {"Hello"}, "password": {"x"}}, "X-XSRF-TOKEN", token); code != 200 {
		t.Errorf("header token = %d", code)
	}
	if code, _, _ := b.do("POST", "/webhooks/stripe", url.Values{}); code != 200 {
		t.Errorf("excepted path = %d", code)
	}
	// Another visitor's token doesn't work.
	other := newBrowser(t, app(t, m, session.CSRFConfig{}))
	if code, _, _ := other.do("POST", "/form", url.Values{"title": {"x"}, "_token": {token}}); code != 419 {
		t.Errorf("foreign token = %d", code)
	}
}

func TestRegenerateAndFixation(t *testing.T) {
	store := session.NewMemoryStore()
	m, _ := session.NewManager(session.Config{}, session.WithStore(store))
	srv := app(t, m)
	b := newBrowser(t, srv)
	_, before, _ := b.do("GET", "/id", nil)
	_, after, _ := b.do("GET", "/login", nil)
	if before == after || b.cookie("cogwheel_session") != after {
		t.Errorf("regenerate: %q -> %q (cookie %q)", before, after, b.cookie("cogwheel_session"))
	}
	if store.Len() != 1 {
		t.Errorf("old session not destroyed: %d stored", store.Len())
	}

	// A session ID the server never issued is replaced, not adopted.
	evil := newBrowser(t, srv)
	u, _ := url.Parse(srv.URL)
	planted := strings.Repeat("A", 40)
	evil.client.Jar.SetCookies(u, []*nethttp.Cookie{{Name: "cogwheel_session", Value: planted}})
	_, id, _ := evil.do("GET", "/id", nil)
	if id == planted {
		t.Error("server adopted a client-chosen session ID")
	}
}

func TestCookieDriverRejectsTampering(t *testing.T) {
	m, _ := session.NewManager(session.Config{Driver: "cookie"}, session.WithEncrypter(encrypter(t)))
	srv := app(t, m)
	b := newBrowser(t, srv)
	b.do("GET", "/put?v=ann", nil)
	val := b.cookie("cogwheel_session")
	u, _ := url.Parse(srv.URL)
	b.client.Jar.SetCookies(u, []*nethttp.Cookie{{Name: "cogwheel_session", Value: val[:len(val)-2] + "xx"}})
	if _, body, _ := b.do("GET", "/get", nil); body != "|0|0" {
		t.Errorf("tampered cookie was accepted: %q", body)
	}
	if _, err := session.NewManager(session.Config{Driver: "cookie"}); err == nil {
		t.Error("cookie driver without an encrypter should fail")
	}
	if _, err := session.NewManager(session.Config{Driver: "redis"}); err == nil {
		t.Error("unknown driver should fail")
	}
}

func TestFileStoreExpiry(t *testing.T) {
	dir := t.TempDir()
	fs := session.NewFileStore(dir, time.Hour)
	id := strings.Repeat("B", 40)
	ctx := t.Context()
	if err := fs.Write(ctx, id, []byte(`{}`), time.Hour); err != nil {
		t.Fatal(err)
	}
	if data, _ := fs.Read(ctx, id); string(data) != "{}" {
		t.Errorf("read = %q", data)
	}
	short := session.NewFileStore(dir, time.Nanosecond)
	time.Sleep(time.Millisecond)
	if data, _ := short.Read(ctx, id); data != nil {
		t.Error("expired session was returned")
	}
	if err := short.GC(ctx, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	if data, _ := fs.Read(ctx, id); data != nil {
		t.Error("GC didn't delete the expired session")
	}
	if data, _ := fs.Read(ctx, "../../etc/passwd"); data != nil {
		t.Error("path traversal in session id")
	}
}

func TestBackNeverLeavesTheSite(t *testing.T) {
	for name, m := range managers(t) {
		t.Run(name, func(t *testing.T) {
			srv := app(t, m)
			host := strings.TrimPrefix(srv.URL, "http://")
			for _, ref := range []string{"http://" + host + "//evil.com/x", "http://" + host + "/\\evil.com", "https://evil.com/form"} {
				b := newBrowser(t, srv)
				code, _, h := b.do("POST", "/form", url.Values{"title": {"ab"}, "password": {"x"}}, "Referer", ref)
				if loc := h.Get("Location"); code != 303 || !http.IsLocalPath(loc) || strings.HasPrefix(loc, "/evil") {
					t.Errorf("Referer %q: back to %q, want a path on this site", ref, loc)
				}
			}
		})
	}
}
