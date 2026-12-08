package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/url"
	"time"

	"github.com/isurutmv/cogwheel/clock"
)

// Password reset errors.
var (
	ErrResetThrottled    = errors.New("auth: a reset link was sent recently; wait before asking again")
	ErrInvalidResetToken = errors.New("auth: this password reset link is invalid or has expired")
)

type resetRow struct {
	Email     string
	Token     string
	CreatedAt time.Time
}

// SendResetLink emails (through the Notifier) a link to reset the password of
// the user with this login. It returns ErrUserNotFound for unknown addresses;
// show the same message either way so the form doesn't reveal who has an
// account.
func (m *Manager) SendResetLink(ctx context.Context, email string) error {
	u, err := m.o.Provider.ByLogin(ctx, email)
	if err != nil {
		return err
	}
	db, err := m.db()
	if err != nil {
		return err
	}
	var existing resetRow
	err = db.Table(m.o.ResetsTable).Where("email", email).UseWriter().Scan(ctx, &existing)
	switch {
	case err == nil && clock.Since(existing.CreatedAt) < m.o.ResetThrottle:
		return ErrResetThrottled
	case err != nil && !isNotFound(err):
		return err
	}
	token := randomToken(32)
	_, err = db.Table(m.o.ResetsTable).Upsert(ctx, []map[string]any{{
		"email": email, "token": sha256Hex(token), "created_at": clock.Now().UTC().Truncate(time.Second),
	}}, []string{"email"}, "token", "created_at")
	if err != nil {
		return err
	}
	link, err := m.url(m.o.ResetRoute, token)
	if err != nil {
		return err
	}
	link += "?email=" + url.QueryEscape(email)
	return m.o.Notifier.PasswordResetLink(ctx, u, m.absolute(link))
}

// ResetPassword checks a reset token and sets a new password. It also rotates the
// remember token, signing the user out of remembered devices.
func (m *Manager) ResetPassword(ctx context.Context, email, token, password string) (Authenticatable, error) {
	db, err := m.db()
	if err != nil {
		return nil, err
	}
	var row resetRow
	err = db.Table(m.o.ResetsTable).Where("email", email).UseWriter().Scan(ctx, &row)
	if isNotFound(err) {
		return nil, ErrInvalidResetToken
	}
	if err != nil {
		return nil, err
	}
	if clock.Since(row.CreatedAt) > m.o.ResetExpiry {
		_, _ = db.Table(m.o.ResetsTable).Where("email", email).Delete(ctx)
		return nil, ErrInvalidResetToken
	}
	if subtle.ConstantTimeCompare([]byte(row.Token), []byte(sha256Hex(token))) != 1 {
		return nil, ErrInvalidResetToken
	}
	u, err := m.o.Provider.ByLogin(ctx, email)
	if err != nil {
		return nil, err
	}
	ps, ok := u.(PasswordSetter)
	if !ok {
		return nil, errors.New("auth: the user model doesn't implement PasswordSetter")
	}
	h, err := m.hashMake(password)
	if err != nil {
		return nil, err
	}
	ps.SetAuthPassword(h)
	fields := []string{FieldPassword}
	if r, ok := u.(Rememberable); ok {
		r.SetAuthRememberToken(randomToken(30))
		fields = append(fields, FieldRememberToken)
	}
	if err := m.o.Provider.Save(ctx, u, fields...); err != nil {
		return nil, err
	}
	_, err = db.Table(m.o.ResetsTable).Where("email", email).Delete(ctx)
	return u, err
}
