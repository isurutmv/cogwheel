package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/isurutmv/cogwheel/validation"
)

type storePost struct {
	Title string `json:"title" form:"title" validate:"required|max:10"`
	Body  string `json:"body" form:"body" validate:"required"`
	Slug  string `json:"slug" form:"slug"`
}

func (s *storePost) Prepare(c *Context) error {
	s.Slug = strings.ToLower(strings.ReplaceAll(s.Title, " ", "-"))
	return nil
}

func (s *storePost) Authorize(c *Context) bool { return c.Header("X-Deny") == "" }

func validateRouter() *Router {
	r := NewRouter()
	r.Post("/posts", func(c *Context) error {
		var req storePost
		if err := c.Validate(&req); err != nil {
			return err
		}
		return c.JSON(StatusCreated, Map{"slug": req.Slug})
	})
	r.Build()
	return r
}

func TestValidateJSON(t *testing.T) {
	r := validateRouter()
	req := httptest.NewRequest("POST", "/posts", strings.NewReader(`{"title":"A very long title"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var body struct {
		Message string              `json:"message"`
		Errors  map[string][]string `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 422 || body.Message != "The title field must not be greater than 10 characters. (and 1 more error)" ||
		body.Errors["body"][0] != "The body field is required." {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}

	req = httptest.NewRequest("POST", "/posts", strings.NewReader(`{"title":"Hello Go","body":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"slug":"hello-go"`) {
		t.Errorf("valid: %d %s", rec.Code, rec.Body)
	}

	req = httptest.NewRequest("POST", "/posts", strings.NewReader(`{"title":"x","body":"y"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Deny", "1")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("unauthorized: %d", rec.Code)
	}
}

func TestValidateBrowser(t *testing.T) {
	r := validateRouter()
	form := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/posts", strings.NewReader("title="))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	if rec := form(); rec.Code != 422 || !strings.Contains(rec.Body.String(), "The title field is required.") {
		t.Errorf("without a session: %d %s", rec.Code, rec.Body)
	}

	// The session middleware installs a responder that redirects back.
	var got *validation.Errors
	r2 := NewRouter()
	r2.Use(func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			c.SetValidationResponder(func(c *Context, errs *validation.Errors) error {
				got = errs
				return c.Redirect("/posts/create", StatusSeeOther)
			})
			return next(c)
		}
	})
	r2.Post("/posts", func(c *Context) error {
		var req storePost
		return c.Validate(&req)
	})
	r2.Build()
	req := httptest.NewRequest("POST", "/posts", strings.NewReader("title="))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	r2.ServeHTTP(rec, req)
	if rec.Code != 303 || rec.Header().Get("Location") != "/posts/create" || !got.Has("title") {
		t.Errorf("responder: %d %v", rec.Code, got)
	}
}

func TestAsValidationUnwraps(t *testing.T) {
	v := validation.NewErrors()
	v.Add("x", "bad")
	wrapped := fmt.Errorf("saving: %w", v)
	joined := errors.Join(errors.New("other"), wrapped)
	for _, err := range []error{v, wrapped, joined} {
		if asValidation(err) != v {
			t.Errorf("asValidation(%v) didn't find the errors", err)
		}
	}
	if asValidation(ErrNotFound) != nil || asValidation(nil) != nil {
		t.Error("false positive")
	}
}
