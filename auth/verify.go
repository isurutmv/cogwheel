package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/isurutmv/torque/http"
)

func emailHash(email string) string { return sha256Hex(email)[:40] }

// VerificationURL returns a signed, expiring link that verifies u's email.
func (m *Manager) VerificationURL(u Authenticatable) (string, error) {
	v, ok := u.(Verifiable)
	if !ok {
		return "", fmt.Errorf("auth: %T doesn't implement Verifiable", u)
	}
	if m.signer == nil {
		return "", errors.New("auth: verification links need Options.Encrypter")
	}
	link, err := m.signer.Route(m.o.Router, m.o.VerifyRoute, time.Now().Add(m.o.VerifyExpiry), u.AuthID(), emailHash(v.AuthEmail()))
	if err != nil {
		return "", err
	}
	return m.absolute(link), nil
}

// SendVerificationLink sends u a verification link through the Notifier.
func (m *Manager) SendVerificationLink(ctx context.Context, u Authenticatable) error {
	link, err := m.VerificationURL(u)
	if err != nil {
		return err
	}
	return m.o.Notifier.VerificationLink(ctx, u, link)
}

// VerifyEmail handles a click on a verification link: the route's {id} and
// {hash} must match the logged-in user. Protect the route with the signer's
// middleware (m.Signer().Middleware()) and Authenticate.
func (m *Manager) VerifyEmail(c *http.Context) error {
	u := Current(c)
	if u == nil {
		return ErrUnauthenticated
	}
	v, ok := u.(Verifiable)
	if !ok {
		return fmt.Errorf("auth: %T doesn't implement Verifiable", u)
	}
	if c.Param("id") != fmt.Sprint(u.AuthID()) ||
		subtle.ConstantTimeCompare([]byte(c.Param("hash")), []byte(emailHash(v.AuthEmail()))) != 1 {
		return http.NewError(http.StatusForbidden, "This verification link is for another account.")
	}
	if v.AuthEmailVerified() {
		return nil
	}
	v.MarkAuthEmailVerified()
	return m.o.Provider.Save(c, u, FieldEmailVerifiedAt)
}
