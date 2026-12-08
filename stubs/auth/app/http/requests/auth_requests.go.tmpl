package requests

import (
	"strings"

	"github.com/isurutmv/cogwheel/http"
)

// LoginRequest is the login form.
type LoginRequest struct {
	Email    string `form:"email" json:"email" validate:"required|email"`
	Password string `form:"password" json:"password" validate:"required"`
	Remember bool   `form:"remember" json:"remember"`
}

// Prepare lower-cases the address, as registration does.
func (r *LoginRequest) Prepare(c *http.Context) error {
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
	return nil
}

// RegisterRequest is the registration form.
type RegisterRequest struct {
	Name                 string `form:"name" json:"name" validate:"required|max:255"`
	Email                string `form:"email" json:"email" validate:"required|email|max:255|unique:users,email"`
	Password             string `form:"password" json:"password" validate:"required|min:8|max:255|confirmed"`
	PasswordConfirmation string `form:"password_confirmation" json:"password_confirmation"`
}

// Prepare stores email addresses in lower case, so "Ann@Example.com" and
// "ann@example.com" are one account.
func (r *RegisterRequest) Prepare(c *http.Context) error {
	r.Name = strings.TrimSpace(r.Name)
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
	return nil
}

// ForgotPasswordRequest asks for a password reset link.
type ForgotPasswordRequest struct {
	Email string `form:"email" json:"email" validate:"required|email"`
}

// Prepare lower-cases the address, as registration does.
func (r *ForgotPasswordRequest) Prepare(c *http.Context) error {
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
	return nil
}

// ResetPasswordRequest chooses a new password.
type ResetPasswordRequest struct {
	Token                string `form:"token" json:"token" validate:"required"`
	Email                string `form:"email" json:"email" validate:"required|email"`
	Password             string `form:"password" json:"password" validate:"required|min:8|max:255|confirmed"`
	PasswordConfirmation string `form:"password_confirmation" json:"password_confirmation"`
}

// Prepare lower-cases the address, as registration does.
func (r *ResetPasswordRequest) Prepare(c *http.Context) error {
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
	return nil
}
