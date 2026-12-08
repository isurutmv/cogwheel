package controllers

import (
	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/event"
	"github.com/isurutmv/cogwheel/hash"
	"github.com/isurutmv/cogwheel/http"

	"github.com/isurutmv/cogwheel/examples/blog/app/events"
	"github.com/isurutmv/cogwheel/examples/blog/app/http/requests"
	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// RegisterController creates accounts.
type RegisterController struct{}

// Show renders the registration form.
func (RegisterController) Show(c *http.Context) error {
	return c.View("auth/register", nil)
}

// Store creates the account, sends the email verification link and logs the
// new user in.
func (RegisterController) Store(c *http.Context) error {
	var req requests.RegisterRequest
	if err := c.Validate(&req); err != nil {
		return err
	}
	password, err := hash.Make(req.Password)
	if err != nil {
		return err
	}
	user := &models.User{Name: req.Name, Email: req.Email, Password: password}
	if err := models.Users.Save(c, user); err != nil {
		return err
	}
	if err := auth.Default().SendVerificationLink(c, user); err != nil {
		return err
	}
	// The queued SendWelcomeEmail listener sends the welcome email.
	if err := event.Dispatch(c, events.UserRegistered{UserID: user.ID}); err != nil {
		return err
	}
	if err := auth.Login(c, user, false); err != nil {
		return err
	}
	return c.Redirect("/dashboard")
}
