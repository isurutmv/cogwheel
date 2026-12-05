package auth

import (
	"strings"

	"github.com/isurutmv/torque/http"
	"github.com/isurutmv/torque/session"
	"github.com/isurutmv/torque/signedurl"
)

const intendedKey = "url.intended"

// Authenticate requires an authenticated user, trying the named guards in order
// (default "web"). Guests get 401 when they want JSON; browsers are redirected to
// the login route, which sends them back with Intended after logging in.
func Authenticate(guards ...string) http.Middleware {
	if len(guards) == 0 {
		guards = []string{"web"}
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			m := Default()
			if m == nil {
				return ErrUnauthenticated
			}
			for _, name := range guards {
				g := m.Guard(name)
				if g == nil {
					continue
				}
				u, err := g.User(c)
				if err != nil {
					return err
				}
				if u != nil {
					c.Set(guardKey, name)
					return next(c)
				}
			}
			return m.unauthenticated(c)
		}
	}
}

func (m *Manager) unauthenticated(c *http.Context) error {
	s := session.From(c)
	if c.WantsJSON() || s == nil {
		return ErrUnauthenticated
	}
	if c.Method() == http.MethodGet {
		s.Put(intendedKey, c.Request().URL.RequestURI())
	}
	login, err := m.url(m.o.LoginRoute)
	if err != nil {
		return ErrUnauthenticated
	}
	return c.Redirect(login)
}

// Intended redirects to the page a guest tried to open before logging in, or to
// fallback.
func Intended(c *http.Context, fallback string) error {
	if s := session.From(c); s != nil {
		if to, ok := s.Pull(intendedKey).(string); ok && strings.HasPrefix(to, "/") && !strings.HasPrefix(to, "//") {
			return c.Redirect(to)
		}
	}
	return c.Redirect(fallback)
}

// Guest lets only guests through (login and register pages); logged-in users
// are redirected to home (default "/").
func Guest(home ...string) http.Middleware {
	to := "/"
	if len(home) > 0 && home[0] != "" {
		to = home[0]
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if Check(c) {
				if c.WantsJSON() {
					return http.NewError(http.StatusForbidden, "Already authenticated.")
				}
				return c.Redirect(to)
			}
			return next(c)
		}
	}
}

// Verified requires a verified email address. Unverified users get 403 when they
// want JSON, and are redirected to the verification notice route otherwise.
func Verified() http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			u := Current(c)
			if u == nil {
				if m := Default(); m != nil {
					return m.unauthenticated(c)
				}
				return ErrUnauthenticated
			}
			if v, ok := u.(Verifiable); ok && !v.AuthEmailVerified() {
				if c.WantsJSON() {
					return ErrUnverified
				}
				if m := Default(); m != nil {
					if notice, err := m.url(m.o.NoticeRoute); err == nil {
						return c.Redirect(notice)
					}
				}
				return ErrUnverified
			}
			return next(c)
		}
	}
}

// Abilities requires the request's API token to grant every ability. Requests
// authenticated by a session pass.
func Abilities(abilities ...string) http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if !Check(c) {
				return ErrUnauthenticated
			}
			for _, a := range abilities {
				if !TokenCan(c, a) {
					return http.NewError(http.StatusForbidden, "This token can't "+a+".")
				}
			}
			return next(c)
		}
	}
}

// ValidSignature rejects requests whose URL isn't signed by the default
// manager's signer (or has expired) with 403, as email verification links need.
func ValidSignature() http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			m := Default()
			if m == nil || m.signer == nil || !m.signer.Valid(c.Request()) {
				return signedurl.ErrInvalidSignature
			}
			return next(c)
		}
	}
}
