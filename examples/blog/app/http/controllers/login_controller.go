package controllers

import (
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/i18n"
	"github.com/isurutmv/cogwheel/ratelimit"
	"github.com/isurutmv/cogwheel/validation"

	"github.com/isurutmv/cogwheel/examples/blog/app/http/requests"
)

// LoginController logs users in and out.
type LoginController struct{}

// Show renders the login form.
func (LoginController) Show(c *http.Context) error {
	return c.View("auth/login", nil)
}

// Store logs the user in. Five failed attempts a minute for one email address
// and IP lock that pair out for the rest of the minute.
func (LoginController) Store(c *http.Context) error {
	var req requests.LoginRequest
	if err := c.Validate(&req); err != nil {
		return err
	}
	key := "login:" + strings.ToLower(req.Email) + "|" + c.IP()
	if ratelimit.TooManyAttempts(c, key, 5) {
		seconds := int(ratelimit.AvailableIn(c, key).Seconds()) + 1
		return fieldError("email", i18n.T(c, "Too many login attempts. Please try again in :seconds seconds.", "seconds", seconds))
	}
	ok, err := auth.Attempt(c, req.Email, req.Password, req.Remember)
	if err != nil {
		return err
	}
	if !ok {
		if _, err := ratelimit.Hit(c, key, time.Minute); err != nil {
			return err
		}
		return fieldError("email", i18n.T(c, "These credentials do not match our records."))
	}
	if err := ratelimit.Clear(c, key); err != nil {
		return err
	}
	return auth.Intended(c, "/dashboard")
}

// Destroy logs the user out.
func (LoginController) Destroy(c *http.Context) error {
	if err := auth.Logout(c); err != nil {
		return err
	}
	return c.Redirect("/")
}

// fieldError fails a form with a message on one field: the browser goes back to
// the form, which shows it.
func fieldError(field, message string) error {
	errs := validation.NewErrors()
	errs.Add(field, message)
	return errs
}
