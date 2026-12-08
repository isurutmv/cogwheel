package controllers

import (
	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/i18n"
	"github.com/isurutmv/cogwheel/session"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// EmailVerificationController confirms that users own their email address.
type EmailVerificationController struct{}

// Notice asks the user to click the link in the email.
func (EmailVerificationController) Notice(c *http.Context) error {
	if auth.User[*models.User](c).AuthEmailVerified() {
		return c.Redirect("/dashboard")
	}
	return c.View("auth/verify-email", nil)
}

// Send emails a new verification link.
func (EmailVerificationController) Send(c *http.Context) error {
	user := auth.User[*models.User](c)
	if user.AuthEmailVerified() {
		return c.Redirect("/dashboard")
	}
	if err := auth.Default().SendVerificationLink(c, user); err != nil {
		return err
	}
	session.From(c).Flash("status", i18n.T(c, "A new verification link has been sent to your email address."))
	return c.RedirectRoute("verification.notice")
}

// Verify handles the signed link from the email.
func (EmailVerificationController) Verify(c *http.Context) error {
	if err := auth.Default().VerifyEmail(c); err != nil {
		return err
	}
	session.From(c).Flash("status", i18n.T(c, "Thanks! Your email address is verified."))
	return c.Redirect("/dashboard")
}
