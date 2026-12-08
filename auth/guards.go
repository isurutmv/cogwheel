package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	nethttp "net/http"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/session"
)

// Guard authenticates requests one way (session, token, JWT...).
type Guard interface {
	Name() string
	// User returns the request's user, or nil for guests.
	User(c *http.Context) (Authenticatable, error)
}

func cachedUser(c *http.Context, guard string) (Authenticatable, bool) {
	if v, ok := c.Get(userKey + guard); ok {
		return v.(cached).u, true
	}
	return nil, false
}

func cacheUser(c *http.Context, guard string, u Authenticatable) { c.Set(userKey+guard, cached{u}) }

// SetUser makes u the request's user for the named guards (every guard when
// none are named) without touching the session or tokens: the test client's
// ActingAs uses it.
func SetUser(c *http.Context, u Authenticatable, guards ...string) {
	if len(guards) == 0 {
		if m := Default(); m != nil {
			for name := range m.guards {
				guards = append(guards, name)
			}
		}
	}
	for _, g := range guards {
		cacheUser(c, g, u)
	}
}

// ---- session ------------------------------------------------------------------------

// SessionGuard keeps the user's ID in the session, with an optional encrypted
// remember-me cookie that logs them back in after the session expires.
type SessionGuard struct {
	m    *Manager
	name string
}

// Name implements Guard.
func (g *SessionGuard) Name() string { return g.name }

func (g *SessionGuard) sessionKey() string { return "_auth_" + g.name }
func (g *SessionGuard) cookieName() string { return "remember_" + g.name }

// User implements Guard.
func (g *SessionGuard) User(c *http.Context) (Authenticatable, error) {
	if u, ok := cachedUser(c, g.name); ok {
		return u, nil
	}
	s := session.From(c)
	if s == nil {
		return nil, nil
	}
	var u Authenticatable
	if id := s.Get(g.sessionKey()); id != nil {
		found, err := g.m.o.Provider.ByID(c, id)
		switch {
		case err == nil:
			u = found
		case errors.Is(err, ErrUserNotFound):
			s.Forget(g.sessionKey()) // the user was deleted
		default:
			return nil, err
		}
	}
	if u == nil {
		var err error
		if u, err = g.fromRememberCookie(c, s); err != nil {
			return nil, err
		}
	}
	cacheUser(c, g.name, u)
	return u, nil
}

// Login logs u in: the session gets a new ID (preventing fixation) and the user's
// ID; remember also sets a long-lived cookie.
func (g *SessionGuard) Login(c *http.Context, u Authenticatable, remember bool) error {
	s := session.From(c)
	if s == nil {
		return errors.New("auth: logging in needs the session middleware")
	}
	s.Regenerate()
	s.Put(g.sessionKey(), u.AuthID())
	if remember {
		if err := g.remember(c, u); err != nil {
			return err
		}
	}
	cacheUser(c, g.name, u)
	return nil
}

// Attempt validates credentials and logs the user in when they match.
func (g *SessionGuard) Attempt(c *http.Context, login, password string, remember bool) (bool, error) {
	u, err := g.m.Validate(c, login, password)
	if errors.Is(err, ErrInvalidCredentials) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, g.Login(c, u, remember)
}

// Logout ends the session: it invalidates it, issues a new CSRF token, rotates the
// user's remember token (signing out remembered devices) and clears the cookie.
func (g *SessionGuard) Logout(c *http.Context) error {
	u, err := g.User(c)
	if err != nil {
		return err
	}
	if r, ok := u.(Rememberable); ok && r.AuthRememberToken() != "" {
		r.SetAuthRememberToken(randomToken(30))
		if err := g.m.o.Provider.Save(c, u, FieldRememberToken); err != nil {
			return err
		}
	}
	c.SetCookie(&nethttp.Cookie{Name: g.cookieName(), Path: "/", MaxAge: -1, HttpOnly: true, Secure: g.m.o.SecureCookies, SameSite: nethttp.SameSiteLaxMode}) //nolint:gosec // Secure is configurable: local development runs over plain HTTP
	if s := session.From(c); s != nil {
		s.Invalidate()
		s.RegenerateToken()
	}
	cacheUser(c, g.name, nil)
	return nil
}

type rememberPayload struct {
	ID    any    `json:"id"`
	Token string `json:"t"`
	Pass  string `json:"p"` // fingerprint of the password hash: a password change ends remembered logins
}

func fingerprint(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func (g *SessionGuard) remember(c *http.Context, u Authenticatable) error {
	r, ok := u.(Rememberable)
	if !ok {
		return fmt.Errorf("auth: %T doesn't implement Rememberable", u)
	}
	if g.m.o.Encrypter == nil {
		return errors.New("auth: remember me needs Options.Encrypter")
	}
	token := r.AuthRememberToken()
	if token == "" {
		token = randomToken(30)
		r.SetAuthRememberToken(token)
		if err := g.m.o.Provider.Save(c, u, FieldRememberToken); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(rememberPayload{ID: u.AuthID(), Token: token, Pass: fingerprint(u.AuthPassword())})
	if err != nil {
		return err
	}
	val, err := g.m.o.Encrypter.Encrypt(raw, []byte(g.cookieName()))
	if err != nil {
		return err
	}
	c.SetCookie(&nethttp.Cookie{ //nolint:gosec // Secure is configurable: local development runs over plain HTTP
		Name: g.cookieName(), Value: val, Path: "/", HttpOnly: true, Secure: g.m.o.SecureCookies,
		SameSite: nethttp.SameSiteLaxMode, MaxAge: int(g.m.o.RememberLifetime / time.Second),
	})
	return nil
}

func (g *SessionGuard) fromRememberCookie(c *http.Context, s *session.Session) (Authenticatable, error) {
	val, ok := c.Cookie(g.cookieName())
	if !ok || val == "" || g.m.o.Encrypter == nil {
		return nil, nil
	}
	raw, err := g.m.o.Encrypter.Decrypt(val, []byte(g.cookieName()))
	if err != nil {
		return nil, nil //nolint:nilerr // a cookie we can't read means a guest
	}
	var p rememberPayload
	if json.Unmarshal(raw, &p) != nil || p.ID == nil {
		return nil, nil //nolint:nilerr // a malformed cookie means a guest
	}
	u, err := g.m.o.Provider.ByID(c, p.ID)
	if errors.Is(err, ErrUserNotFound) {
		return nil, nil //nolint:nilerr // a deleted user is a guest
	}
	if err != nil {
		return nil, err
	}
	r, ok := u.(Rememberable)
	if !ok || r.AuthRememberToken() == "" ||
		subtle.ConstantTimeCompare([]byte(r.AuthRememberToken()), []byte(p.Token)) != 1 ||
		subtle.ConstantTimeCompare([]byte(fingerprint(u.AuthPassword())), []byte(p.Pass)) != 1 {
		return nil, nil
	}
	s.Regenerate()
	s.Put(g.sessionKey(), u.AuthID())
	return u, nil
}

// bearer returns the Authorization: Bearer token.
func bearer(c *http.Context) string {
	h := c.Header("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// ---- API tokens -----------------------------------------------------------------------

// Token is a personal access token (Sanctum style). The plain text is shown
// once, at creation; the database keeps its SHA-256.
type Token struct {
	ID         int64
	UserID     string
	Name       string
	Abilities  []string
	LastUsedAt *time.Time
	ExpiresAt  *time.Time
	CreatedAt  time.Time
}

// Can reports whether the token grants an ability ("*" grants all).
func (t *Token) Can(ability string) bool {
	if t == nil {
		return false
	}
	for _, a := range t.Abilities {
		if a == "*" || a == ability {
			return true
		}
	}
	return false
}

type tokenRow struct {
	ID         int64
	UserID     string
	Name       string
	Token      string
	Abilities  string
	LastUsedAt *time.Time
	ExpiresAt  *time.Time
	CreatedAt  time.Time
}

func (r tokenRow) token() *Token {
	t := &Token{ID: r.ID, UserID: r.UserID, Name: r.Name, LastUsedAt: r.LastUsedAt, ExpiresAt: r.ExpiresAt, CreatedAt: r.CreatedAt}
	_ = json.Unmarshal([]byte(r.Abilities), &t.Abilities)
	return t
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// CreateToken issues an API token for u and returns its plain text ("id|secret"),
// to show the user once. Zero expiresAt means it never expires.
func (m *Manager) CreateToken(ctx context.Context, u Authenticatable, name string, abilities []string, expiresAt time.Time) (string, *Token, error) {
	db, err := m.db()
	if err != nil {
		return "", nil, err
	}
	if len(abilities) == 0 {
		abilities = []string{"*"}
	}
	secret := randomToken(20)
	abil, _ := json.Marshal(abilities)
	now := clock.Now().UTC().Truncate(time.Second)
	row := map[string]any{
		"user_id": fmt.Sprint(u.AuthID()), "name": name, "token": sha256Hex(secret),
		"abilities": string(abil), "created_at": now, "updated_at": now,
	}
	var exp *time.Time
	if !expiresAt.IsZero() {
		e := expiresAt.UTC().Truncate(time.Second)
		exp = &e
		row["expires_at"] = e
	} else {
		row["expires_at"] = nil
	}
	id, err := db.Table(m.o.TokensTable).InsertGetID(ctx, row)
	if err != nil {
		return "", nil, err
	}
	t := &Token{ID: id, UserID: fmt.Sprint(u.AuthID()), Name: name, Abilities: abilities, ExpiresAt: exp, CreatedAt: now}
	return fmt.Sprintf("%d|%s", id, secret), t, nil
}

// Tokens lists u's tokens, newest first.
func (m *Manager) Tokens(ctx context.Context, u Authenticatable) ([]*Token, error) {
	db, err := m.db()
	if err != nil {
		return nil, err
	}
	var rows []tokenRow
	if err := db.Table(m.o.TokensTable).Where("user_id", fmt.Sprint(u.AuthID())).OrderByDesc("id").Scan(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]*Token, len(rows))
	for i, r := range rows {
		out[i] = r.token()
	}
	return out, nil
}

// RevokeToken deletes one of u's tokens.
func (m *Manager) RevokeToken(ctx context.Context, u Authenticatable, id int64) error {
	db, err := m.db()
	if err != nil {
		return err
	}
	_, err = db.Table(m.o.TokensTable).Where("id", id).Where("user_id", fmt.Sprint(u.AuthID())).Delete(ctx)
	return err
}

// RevokeTokens deletes all of u's tokens.
func (m *Manager) RevokeTokens(ctx context.Context, u Authenticatable) error {
	db, err := m.db()
	if err != nil {
		return err
	}
	_, err = db.Table(m.o.TokensTable).Where("user_id", fmt.Sprint(u.AuthID())).Delete(ctx)
	return err
}

// TokenGuard authenticates "Authorization: Bearer <id>|<secret>" API tokens.
type TokenGuard struct {
	m    *Manager
	name string
}

// Name implements Guard.
func (g *TokenGuard) Name() string { return g.name }

// User implements Guard.
func (g *TokenGuard) User(c *http.Context) (Authenticatable, error) {
	if u, ok := cachedUser(c, g.name); ok {
		return u, nil
	}
	u, t, err := g.resolve(c)
	if err != nil {
		return nil, err
	}
	if t != nil {
		c.Set(tokenKey, t)
	}
	cacheUser(c, g.name, u)
	return u, nil
}

func (g *TokenGuard) resolve(c *http.Context) (Authenticatable, *Token, error) {
	plain := bearer(c)
	idPart, secret, ok := strings.Cut(plain, "|")
	if !ok || secret == "" {
		return nil, nil, nil
	}
	var id int64
	if _, err := fmt.Sscan(idPart, &id); err != nil {
		return nil, nil, nil //nolint:nilerr // a malformed token authenticates nobody
	}
	db, err := g.m.db()
	if err != nil {
		return nil, nil, err
	}
	var row tokenRow
	err = db.Table(g.m.o.TokensTable).Where("id", id).Scan(c, &row)
	if err != nil {
		if isNotFound(err) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	if subtle.ConstantTimeCompare([]byte(row.Token), []byte(sha256Hex(secret))) != 1 {
		return nil, nil, nil
	}
	if row.ExpiresAt != nil && clock.Now().After(*row.ExpiresAt) {
		return nil, nil, nil
	}
	u, err := g.m.o.Provider.ByID(c, row.UserID)
	if errors.Is(err, ErrUserNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	now := clock.Now().UTC().Truncate(time.Second)
	if row.LastUsedAt == nil || now.Sub(*row.LastUsedAt) > time.Minute {
		_, _ = db.Table(g.m.o.TokensTable).Where("id", id).Update(c, map[string]any{"last_used_at": now})
	}
	return u, row.token(), nil
}

// CurrentToken returns the API token that authenticated the request, or nil.
func CurrentToken(ctx context.Context) *Token {
	c := httpContext(ctx)
	if c == nil {
		return nil
	}
	if v, ok := c.Get(tokenKey); ok {
		return v.(*Token)
	}
	return nil
}

// TokenCan reports whether the request's API token grants an ability. Requests
// authenticated another way (a session) have every ability.
func TokenCan(ctx context.Context, ability string) bool {
	if t := CurrentToken(ctx); t != nil {
		return t.Can(ability)
	}
	return Check(ctx)
}
