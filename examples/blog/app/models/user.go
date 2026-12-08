package models

import (
	"strconv"
	"time"

	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/notify"
	"github.com/isurutmv/cogwheel/orm"
)

// User is an account holder, stored in the "users" table.
type User struct {
	orm.Model
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	EmailVerifiedAt *time.Time `json:"email_verified_at"`
	Password        string     `json:"-"`
	RememberToken   *string    `json:"-"`
	IsAdmin         bool       `json:"is_admin"`
}

// The methods below let the auth package log users in, remember them, reset
// their passwords and verify their email addresses.

// AuthID returns the primary key.
func (u *User) AuthID() any { return u.ID }

// AuthPassword returns the password hash.
func (u *User) AuthPassword() string { return u.Password }

// SetAuthPassword stores a new password hash.
func (u *User) SetAuthPassword(hash string) { u.Password = hash }

// AuthRememberToken returns the "remember me" token.
func (u *User) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}
	return *u.RememberToken
}

// SetAuthRememberToken stores a new "remember me" token.
func (u *User) SetAuthRememberToken(token string) { u.RememberToken = &token }

// AuthEmail returns the address verification links go to.
func (u *User) AuthEmail() string { return u.Email }

// AuthEmailVerified reports whether the email address is verified.
func (u *User) AuthEmailVerified() bool { return u.EmailVerifiedAt != nil }

// MarkAuthEmailVerified records that the email address is verified.
func (u *User) MarkAuthEmailVerified() {
	now := time.Now()
	u.EmailVerifiedAt = &now
}

// RouteNotificationFor says where notifications go: notify.Send(ctx, user, n).
func (u *User) RouteNotificationFor(channel string) any {
	switch channel {
	case "mail":
		return mail.Addr(u.Email, u.Name)
	case "database":
		return notify.DatabaseRoute{Type: "users", ID: strconv.FormatInt(u.ID, 10)}
	}
	return nil
}
