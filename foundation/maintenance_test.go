package foundation

import (
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/isurutmv/cogwheel/http"
)

func TestMaintenanceMode(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	dir := t.TempDir()
	app := New(Config{Name: "M", BasePath: dir}).WithRouting(Routing{
		Web: func(r *http.Router) {
			r.Get("/", func(c *http.Context) error { return c.String(200, "home") })
			r.Get("/health", func(c *http.Context) error { return c.String(200, "ok") })
		},
	})
	h, err := app.Handler()
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string, cookies ...*nethttp.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := get("/"); rec.Code != 200 || app.IsDownForMaintenance() {
		t.Fatalf("up: %d", rec.Code)
	}

	if err := app.Down(Maintenance{Retry: 60, Refresh: 15, Except: []string{"/health"}, Message: "Upgrading."}, "let-me-in"); err != nil {
		t.Fatal(err)
	}
	rec := get("/")
	if rec.Code != 503 || rec.Header().Get("Retry-After") != "60" || rec.Header().Get("Refresh") != "15" || !strings.Contains(rec.Body.String(), "Upgrading.") {
		t.Fatalf("down: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec := get("/health"); rec.Code != 200 {
		t.Errorf("an exception should keep working: %d", rec.Code)
	}
	if rec := get("/wrong-secret"); rec.Code != 503 {
		t.Errorf("a wrong secret: %d", rec.Code)
	}
	rec = get("/let-me-in")
	if rec.Code != 302 || rec.Header().Get("Location") != "/" {
		t.Fatalf("secret: %d %v", rec.Code, rec.Header())
	}
	cookie := rec.Result().Cookies()[0]
	if rec := get("/", cookie); rec.Code != 200 {
		t.Errorf("the bypass cookie should let me in: %d", rec.Code)
	}
	if strings.Contains(cookie.Value, "let-me-in") {
		t.Error("the cookie shouldn't contain the secret")
	}

	// Another process (a fresh app on the same storage) sees it too.
	other := New(Config{Name: "M", BasePath: dir})
	if m, down := other.MaintenanceMode(); !down || m.Retry != 60 {
		t.Errorf("another process: %v %v", m, down)
	}

	if err := app.Up(); err != nil {
		t.Fatal(err)
	}
	if rec := get("/"); rec.Code != 200 {
		t.Errorf("after up: %d", rec.Code)
	}
}

func TestMaintenanceRedirectAndStatus(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	app := New(Config{Name: "M", BasePath: t.TempDir()}).WithRouting(Routing{
		Web: func(r *http.Router) {
			r.Get("/", func(c *http.Context) error { return c.String(200, "home") })
		},
	})
	h, _ := app.Handler()
	_ = app.Down(Maintenance{Redirect: "/status", Status: 503}, "")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 302 || rec.Header().Get("Location") != "/status" {
		t.Errorf("redirect: %d %v", rec.Code, rec.Header())
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), `"message"`) {
		t.Errorf("JSON clients get the 503: %d %s", rec.Code, rec.Body)
	}
}

func TestBodyLimit(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	app := New(Config{Name: "M", BasePath: t.TempDir(), Server: ServerConfig{MaxBodyBytes: 1024}}).WithRouting(Routing{
		API: func(r *http.Router) {
			r.Post("/items", func(c *http.Context) error {
				var in struct {
					Name string `json:"name"`
				}
				if err := c.Bind(&in); err != nil {
					return err
				}
				return c.String(200, "ok")
			})
		},
	})
	h, _ := app.Handler()
	post := func(body string, chunked bool) int {
		req := httptest.NewRequest("POST", "/api/items", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if chunked {
			req.ContentLength = -1 // no Content-Length: the limit must hold while reading
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := post(`{"name":"ok"}`, false); code != 200 {
		t.Fatalf("small body = %d", code)
	}
	big := `{"name":"` + strings.Repeat("x", 2000) + `"}`
	if code := post(big, false); code != 413 {
		t.Errorf("declared large body = %d, want 413", code)
	}
	if code := post(big, true); code != 413 {
		t.Errorf("undeclared large body = %d, want 413", code)
	}
}
