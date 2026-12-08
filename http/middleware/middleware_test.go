package middleware_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/http/middleware"
)

func serve(r *http.Router, req *nethttp.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func newRouter() (*http.Router, *bytes.Buffer) {
	var logs bytes.Buffer
	r := http.NewRouter()
	r.SetLogger(slog.New(slog.NewTextHandler(&logs, nil)))
	return r, &logs
}

func TestRecoverAndLoggerTogether(t *testing.T) {
	r, logs := newRouter()
	r.Use(middleware.RequestID(), middleware.Logger(nil), middleware.Recover())
	r.Get("/panic", func(c *http.Context) error { panic("kaboom") })
	r.Get("/ok", func(c *http.Context) error { return c.String(200, "fine") })

	rec := serve(r, httptest.NewRequest("GET", "/panic", nil))
	if rec.Code != 500 {
		t.Fatalf("status = %d", rec.Code)
	}
	id := rec.Header().Get("X-Request-ID")
	if id == "" {
		t.Fatal("missing request ID header")
	}
	out := logs.String()
	for _, want := range []string{`msg="GET /panic"`, "status=500", "level=ERROR", "request_id=" + id, "panic: kaboom"} {
		if !strings.Contains(out, want) {
			t.Errorf("logs missing %q:\n%s", want, out)
		}
	}

	logs.Reset()
	serve(r, httptest.NewRequest("GET", "/ok", nil))
	if !strings.Contains(logs.String(), "status=200") || !strings.Contains(logs.String(), "bytes=4") {
		t.Errorf("logs: %s", logs.String())
	}
}

func TestRecoverRepanicsAbortHandler(t *testing.T) {
	r, _ := newRouter()
	r.Use(middleware.Recover())
	r.Get("/", func(c *http.Context) error { panic(nethttp.ErrAbortHandler) })
	defer func() {
		if v := recover(); v != nethttp.ErrAbortHandler { //nolint:errorlint
			t.Fatalf("recovered %v, want ErrAbortHandler", v)
		}
	}()
	serve(r, httptest.NewRequest("GET", "/", nil))
}

func TestRequestIDReusesValidIncomingIDs(t *testing.T) {
	r, _ := newRouter()
	r.Use(middleware.RequestID())
	r.Get("/", func(c *http.Context) error {
		id, _ := c.Get(http.KeyRequestID)
		return c.String(200, id.(string))
	})

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Request-ID", "lb-123")
	if rec := serve(r, req); rec.Body.String() != "lb-123" || rec.Header().Get("X-Request-ID") != "lb-123" {
		t.Fatalf("got %q", rec.Body.String())
	}

	req = httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Request-ID", "evil\nINFO forged log line")
	if rec := serve(r, req); strings.Contains(rec.Body.String(), "forged") || len(rec.Body.String()) != 26 {
		t.Fatalf("invalid IDs must be replaced, got %q", rec.Body.String())
	}
}

func TestCORS(t *testing.T) {
	r, _ := newRouter()
	r.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins:     []string{"https://app.example.com", "https://*.example.org"},
		AllowCredentials: true,
		ExposeHeaders:    []string{"X-Total"},
		MaxAge:           600,
	}))
	r.Post("/api/items", func(c *http.Context) error { return c.String(201, "made") })

	// Preflight for a path that only defines POST: handled by global middleware.
	req := httptest.NewRequest("OPTIONS", "/api/items", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "Content-Type, Authorization")
	rec := serve(r, req)
	h := rec.Header()
	if rec.Code != 204 || h.Get("Access-Control-Allow-Origin") != "https://app.example.com" ||
		h.Get("Access-Control-Allow-Credentials") != "true" || h.Get("Access-Control-Allow-Headers") != "Content-Type, Authorization" ||
		h.Get("Access-Control-Max-Age") != "600" || !strings.Contains(h.Get("Access-Control-Allow-Methods"), "POST") {
		t.Fatalf("preflight: %d %v", rec.Code, h)
	}

	// Simple request from an allowed wildcard subdomain.
	req = httptest.NewRequest("POST", "/api/items", nil)
	req.Header.Set("Origin", "https://shop.example.org")
	rec = serve(r, req)
	if rec.Code != 201 || rec.Header().Get("Access-Control-Allow-Origin") != "https://shop.example.org" || rec.Header().Get("Access-Control-Expose-Headers") != "X-Total" {
		t.Fatalf("simple: %d %v", rec.Code, rec.Header())
	}

	// Disallowed origins get no CORS headers.
	for _, origin := range []string{"https://evil.com", "https://example.org.evil.com", "https://a/b.example.org"} {
		req = httptest.NewRequest("POST", "/api/items", nil)
		req.Header.Set("Origin", origin)
		if rec := serve(r, req); rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("origin %q should be rejected", origin)
		}
	}
}

func TestCORSWildcardWithCredentialsPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	middleware.CORSWithConfig(middleware.CORSConfig{AllowCredentials: true})
}

func TestSecureHeaders(t *testing.T) {
	r, _ := newRouter()
	r.Use(middleware.SecureHeadersWithConfig(middleware.SecureHeadersConfig{
		ContentTypeOptions: "nosniff",
		HSTSMaxAge:         31536000,
	}))
	r.Get("/", func(c *http.Context) error { return nil })

	rec := serve(r, httptest.NewRequest("GET", "/", nil))
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Frame-Options") != "" {
		t.Fatalf("headers: %v", rec.Header())
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("HSTS must only be sent over HTTPS")
	}
	rec = serve(r, httptest.NewRequest("GET", "https://example.com/", nil))
	if rec.Header().Get("Strict-Transport-Security") != "max-age=31536000" {
		t.Fatalf("HSTS = %q", rec.Header().Get("Strict-Transport-Security"))
	}
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	out, _ := io.ReadAll(zr)
	return string(out)
}

func TestGzip(t *testing.T) {
	big := strings.Repeat(`{"name":"cogwheel"},`, 200)
	r, _ := newRouter()
	r.Use(middleware.Gzip())
	r.Get("/big", func(c *http.Context) error { return c.Blob(200, "application/json", []byte(big)) })
	r.Get("/small", func(c *http.Context) error { return c.String(200, "tiny") })
	r.Get("/png", func(c *http.Context) error { return c.Blob(200, "image/png", []byte(big)) })
	r.Get("/err", func(c *http.Context) error { return http.ErrForbidden })
	r.Get("/stream", func(c *http.Context) error {
		c.SetHeader("Content-Type", "text/plain")
		c.Response().Write([]byte("part1 "))
		c.Response().Flush()
		c.Response().Write([]byte("part2"))
		return nil
	})

	get := func(path string, gz bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if gz {
			req.Header.Set("Accept-Encoding", "gzip, deflate, br")
		}
		return serve(r, req)
	}

	rec := get("/big", true)
	if rec.Header().Get("Content-Encoding") != "gzip" || gunzip(t, rec.Body.Bytes()) != big || rec.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("big: %v", rec.Header())
	}
	if rec.Body.Len() >= len(big) {
		t.Fatal("compressed body should be smaller")
	}
	if rec := get("/big", false); rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != big {
		t.Fatal("clients without gzip must get plain bodies")
	}
	if rec := get("/small", true); rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != "tiny" {
		t.Fatal("bodies under MinLength must not be compressed")
	}
	if rec := get("/png", true); rec.Header().Get("Content-Encoding") != "" {
		t.Fatal("images must not be compressed")
	}
	if rec := get("/err", true); rec.Code != 403 {
		t.Fatalf("errors pass through: %d", rec.Code)
	}
	rec = get("/stream", true)
	if rec.Header().Get("Content-Encoding") != "gzip" || gunzip(t, rec.Body.Bytes()) != "part1 part2" {
		t.Fatalf("stream: %v %q", rec.Header(), rec.Body.String())
	}
}

func TestTimeout(t *testing.T) {
	r, _ := newRouter()
	r.Use(middleware.Timeout(20 * time.Millisecond))
	r.Get("/slow", func(c *http.Context) error {
		select {
		case <-time.After(time.Second):
			return c.String(200, "too late")
		case <-c.Done():
			return c.Err()
		}
	})
	start := time.Now()
	req := httptest.NewRequest("GET", "/slow", nil)
	req.Header.Set("Accept", "application/json")
	rec := serve(r, req)
	if rec.Code != 503 || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("got %d after %v", rec.Code, time.Since(start))
	}
	var body map[string]string
	json.Unmarshal(rec.Body.Bytes(), &body)
	if body["message"] != "The request timed out." {
		t.Fatalf("body: %v", body)
	}
}

func TestBodyLimit(t *testing.T) {
	r, _ := newRouter()
	r.Use(middleware.BodyLimit(16))
	r.Post("/", func(c *http.Context) error {
		var v map[string]any
		if err := c.Bind(&v); err != nil {
			return err
		}
		return c.NoContent(204)
	})
	post := func(body string, chunked bool) int {
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if chunked {
			req.ContentLength = -1
		}
		return serve(r, req).Code
	}
	if code := post(`{"a":1}`, false); code != 204 {
		t.Fatalf("small body: %d", code)
	}
	if code := post(`{"a":"`+strings.Repeat("x", 100)+`"}`, false); code != 413 {
		t.Fatalf("declared large body: %d", code)
	}
	if code := post(`{"a":"`+strings.Repeat("x", 100)+`"}`, true); code != 413 {
		t.Fatalf("streamed large body: %d", code)
	}
}

func TestTimeoutRestoresRequest(t *testing.T) {
	r, _ := newRouter()
	var after context.Context
	r.Use(func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			err := next(c)
			after = c.Request().Context()
			return err
		}
	})
	r.Use(middleware.Timeout(time.Second))
	r.Get("/", func(c *http.Context) error { return nil })
	serve(r, httptest.NewRequest("GET", "/", nil))
	if after == nil || errors.Is(after.Err(), context.Canceled) {
		t.Fatal("outer middleware should see the original, uncancelled request context")
	}
}

func TestMethodOverride(t *testing.T) {
	r := http.NewRouter()
	r.Pre(middleware.MethodOverride())
	r.Delete("/posts/{id}", func(c *http.Context) error { return c.String(200, "deleted "+c.Param("id")) })
	r.Post("/posts/{id}", func(c *http.Context) error { return c.String(200, "posted") })
	r.Build()
	send := func(body, header string) string {
		req := httptest.NewRequest("POST", "/posts/7", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if header != "" {
			req.Header.Set("X-HTTP-Method-Override", header)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	if got := send("_method=DELETE", ""); got != "deleted 7" {
		t.Errorf("form override = %q", got)
	}
	if got := send("", "delete"); got != "deleted 7" {
		t.Errorf("header override = %q", got)
	}
	if got := send("_method=GET", ""); got != "posted" {
		t.Errorf("GET must not be an override target, got %q", got)
	}
}

func TestAPIVersion(t *testing.T) {
	r := http.NewRouter()
	r.Use(middleware.APIVersion(middleware.VersionConfig{Default: "1", Supported: []string{"1", "2"}}))
	r.Get("/", func(c *http.Context) error { return c.String(200, http.APIVersion(c)) })
	for _, tc := range []struct {
		header, value, want string
		code                int
	}{
		{"", "", "1", 200},
		{"X-API-Version", "2", "2", 200},
		{"X-API-Version", "v2", "2", 200},
		{"Accept", "application/json; version=2", "2", 200},
		{"Accept", "application/vnd.acme.v2+json", "2", 200},
		{"X-API-Version", "9", "", 400},
	} {
		req := httptest.NewRequest("GET", "/", nil)
		if tc.header != "" {
			req.Header.Set(tc.header, tc.value)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != tc.code || (tc.code == 200 && (rec.Body.String() != tc.want || rec.Header().Get("X-API-Version") != tc.want)) {
			t.Errorf("%s: %s -> %d %q", tc.header, tc.value, rec.Code, rec.Body)
		}
	}
}

func TestDeprecated(t *testing.T) {
	r := http.NewRouter()
	r.Use(middleware.Deprecated(middleware.DeprecationConfig{
		Since:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Sunset: time.Date(2027, 6, 30, 0, 0, 0, 0, time.UTC),
		Link:   "https://example.com/docs/v2",
	}))
	r.Get("/", func(c *http.Context) error { return c.String(200, "ok") })
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	h := rec.Header()
	if h.Get("Deprecation") != "@1767225600" || h.Get("Sunset") != "Wed, 30 Jun 2027 00:00:00 GMT" ||
		h.Get("Link") != `<https://example.com/docs/v2>; rel="deprecation"` {
		t.Errorf("headers = %v", h)
	}
}
