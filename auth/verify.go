package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/http"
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
	link, err := m.signer.Route(m.o.Router, m.o.VerifyRoute, clock.Now().Add(m.o.VerifyExpiry), u.AuthID(), emailHash(v.AuthEmail()))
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

// VerifyLink verifies the email address of the user a link's {id} names, for
// apps whose users open the link without being logged in (API-only apps). Put
// the route behind ValidSignature; the {hash} must match the user's address.
func (m *Manager) VerifyLink(c *http.Context) (Authenticatable, error) {
	u, err := m.o.Provider.ByID(c, c.Param("id"))
	if errors.Is(err, ErrUserNotFound) {
		return nil, http.NewError(http.StatusForbidden, "This verification link is invalid.")
	}
	if err != nil {
		return nil, err
	}
	v, ok := u.(Verifiable)
	if !ok {
		return nil, fmt.Errorf("auth: %T doesn't implement Verifiable", u)
	}
	if subtle.ConstantTimeCompare([]byte(c.Param("hash")), []byte(emailHash(v.AuthEmail()))) != 1 {
		return nil, http.NewError(http.StatusForbidden, "This verification link is invalid.")
	}
	if !v.AuthEmailVerified() {
		v.MarkAuthEmailVerified()
		if err := m.o.Provider.Save(c, u, FieldEmailVerifiedAt); err != nil {
			return nil, err
		}
	}
	return u, nil
}
