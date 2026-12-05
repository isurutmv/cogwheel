package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

type notFoundErr struct{}

func (notFoundErr) Error() string   { return "record not found" }
func (notFoundErr) StatusCode() int { return 404 }

func quietRouter(debug bool) (*Router, *bytes.Buffer) {
	var logs bytes.Buffer
	r := NewRouter()
	r.SetDebug(debug)
	r.SetLogger(slog.New(slog.NewTextHandler(&logs, nil)))
	return r, &logs
}

func recoverMW(next HandlerFunc) HandlerFunc {
	return func(c *Context) (err error) {
		defer func() {
			if v := recover(); v != nil {
				err = NewPanicError(v)
			}
		}()
		return next(c)
	}
}

func TestErrorClassification(t *testing.T) {
	r, logs := quietRouter(false)
	r.Get("/abort", func(c *Context) error { return Abort(403, "Not your post.") })
	r.Get("/coder", func(c *Context) error { return fmt.Errorf("loading: %w", notFoundErr{}) })
	r.Get("/plain", func(c *Context) error { return errors.New("db password is hunter2") })
	r.Get("/timeout", func(c *Context) error { return context.DeadlineExceeded })

	cases := []struct {
		path    string
		status  int
		message string
	}{
		{"/abort", 403, "Not your post."},
		{"/coder", 404, "Not Found"},
		{"/plain", 500, "Internal Server Error"},
		{"/timeout", 503, "The request timed out."},
		{"/missing", 404, "Not Found"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		var body map[string]any
		json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != tc.status || body["message"] != tc.message {
			t.Errorf("%s: got %d %v", tc.path, rec.Code, body)
		}
		if _, leaked := body["error"]; leaked {
			t.Errorf("%s: internal error details must not be exposed outside debug mode", tc.path)
		}
	}
	if !strings.Contains(logs.String(), "hunter2") || !strings.Contains(logs.String(), "status=500") {
		t.Errorf("5xx errors should be logged with details, logs: %s", logs.String())
	}
	if strings.Contains(logs.String(), "status=404") {
		t.Errorf("4xx errors should not be logged as failures")
	}
}

func TestProductionHTMLErrorPageHidesDetails(t *testing.T) {
	r, _ := quietRouter(false)
	r.Get("/plain", func(c *Context) error { return errors.New("db password is hunter2") })
	rec := do(t, r, "GET", "/plain")
	body := rec.Body.String()
	if rec.Code != 500 || !strings.Contains(body, "Internal Server Error") || strings.Contains(body, "hunter2") {
		t.Fatalf("got %d %s", rec.Code, body)
	}
}

func TestDebugPageForPanics(t *testing.T) {
	r, logs := quietRouter(true)
	r.Use(recoverMW)
	r.Get("/boom/{id}", func(c *Context) error {
		panic("something <script>alert(1)</script> broke")
	}).Name("boom")

	req := httptest.NewRequest("GET", "/boom/7", nil)
	token := strings.Repeat("Q", 12) // built at runtime so it can't appear in the source snippets
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	body := rec.Body.String()

	if rec.Code != 500 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("got %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, want := range []string{"something &lt;script&gt;", "TestDebugPageForPanics", "errors_test.go", "/boom/{id}", "boom", "[redacted]"} {
		if !strings.Contains(body, want) {
			t.Errorf("debug page missing %q", want)
		}
	}
	if strings.Contains(body, "<script>alert(1)") {
		t.Error("panic message must be HTML-escaped")
	}
	if strings.Contains(body, token) {
		t.Error("Authorization header must be redacted")
	}
	if !strings.Contains(logs.String(), "stack=") {
		t.Error("panics should be logged with a stack trace")
	}
}

func TestDebugJSONIncludesTrace(t *testing.T) {
	r, _ := quietRouter(true)
	r.Use(recoverMW)
	r.Get("/boom", func(c *Context) error {
		var m map[string]int
		m["x"] = 1 //nolint:staticcheck // deliberate nil map write
		return nil
	})
	req := httptest.NewRequest("GET", "/boom", nil)
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	var body struct {
		Message string   `json:"message"`
		Error   string   `json:"error"`
		Trace   []string `json:"trace"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Message != "Internal Server Error" || !strings.Contains(body.Error, "nil map") || len(body.Trace) == 0 {
		t.Fatalf("%+v", body)
	}
	if !strings.Contains(body.Trace[0], "TestDebugJSONIncludesTrace") {
		t.Fatalf("first frame should be the panicking function, got %s", body.Trace[0])
	}
}

func TestErrorAfterCommitDoesNotWriteTwice(t *testing.T) {
	r, _ := quietRouter(false)
	r.Get("/", func(c *Context) error {
		c.String(200, "partial")
		return errors.New("late failure")
	})
	rec := do(t, r, "GET", "/")
	if rec.Code != 200 || rec.Body.String() != "partial" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestCustomErrorHandlerAndNotFound(t *testing.T) {
	r, _ := quietRouter(false)
	r.SetNotFound(func(c *Context) error { return c.String(404, "nothing here") })
	r.SetErrorHandler(func(c *Context, err error) { c.String(599, "custom: "+err.Error()) })
	r.Get("/err", func(c *Context) error { return errors.New("x") })

	if rec := do(t, r, "GET", "/missing"); rec.Body.String() != "nothing here" {
		t.Fatalf("not found: %q", rec.Body.String())
	}
	if rec := do(t, r, "GET", "/err"); rec.Code != 599 || rec.Body.String() != "custom: x" {
		t.Fatalf("handler: %d %q", rec.Code, rec.Body.String())
	}
}

func TestHeadErrorsHaveNoBody(t *testing.T) {
	r, _ := quietRouter(false)
	rec := do(t, r, "HEAD", "/missing")
	if rec.Code != 404 || rec.Body.Len() != 0 {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestExpectJSON(t *testing.T) {
	r, _ := quietRouter(false)
	r.Middleware(ExpectJSON()).Get("/api/x", func(c *Context) error { return ErrForbidden })
	rec := do(t, r, "GET", "/api/x")
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("API errors should be JSON, got %q", rec.Header().Get("Content-Type"))
	}
}
