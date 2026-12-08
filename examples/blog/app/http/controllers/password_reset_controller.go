package controllers

import (
	"errors"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/i18n"
	"github.com/isurutmv/cogwheel/session"

	"github.com/isurutmv/cogwheel/examples/blog/app/http/requests"
)

// PasswordResetController lets users who forgot their password choose a new
// one through a link sent to their email address.
type PasswordResetController struct{}

// Request renders the "forgot your password?" form.
func (PasswordResetController) Request(c *http.Context) error {
	return c.View("auth/forgot-password", nil)
}

// Email sends the reset link. The answer is the same whether or not the address
// has an account, so the form doesn't reveal who is registered.
func (PasswordResetController) Email(c *http.Context) error {
	var req requests.ForgotPasswordRequest
	if err := c.Validate(&req); err != nil {
		return err
	}
	err := auth.Default().SendResetLink(c, req.Email)
	if err != nil && !errors.Is(err, auth.ErrUserNotFound) && !errors.Is(err, auth.ErrResetThrottled) {
		return err
	}
	session.From(c).Flash("status", i18n.T(c, "If that address has an account, we have emailed it a password reset link."))
	return c.RedirectRoute("password.request")
}

// Reset renders the form for choosing a new password, reached from the link.
func (PasswordResetController) Reset(c *http.Context) error {
	return c.View("auth/reset-password", http.Map{"token": c.Param("token"), "email": c.Query("email")})
}

// Store sets the new password.
func (PasswordResetController) Store(c *http.Context) error {
	var req requests.ResetPasswordRequest
	if err := c.Validate(&req); err != nil {
		return err
	}
	if _, err := auth.Default().ResetPassword(c, req.Email, req.Token, req.Password); err != nil {
		if errors.Is(err, auth.ErrInvalidResetToken) || errors.Is(err, auth.ErrUserNotFound) {
			return fieldError("email", i18n.T(c, "This password reset link is invalid or has expired."))
		}
		return err
	}
	session.From(c).Flash("status", i18n.T(c, "Your password has been reset. You can log in with it now."))
	return c.RedirectRoute("login")
}
