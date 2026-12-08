// Package auth authenticates users: sessions with remember-me for browsers, API
// tokens and JWTs for clients, password resets and email verification.
//
//	r.Middleware(auth.Authenticate()).Group("/dashboard", ...)
//
//	ok, err := auth.Attempt(c, email, password, remember)
//	user := auth.User[*models.User](c)
//	auth.Logout(c)
//
// A user model implements Authenticatable (and optionally the other interfaces below),
// and a Provider loads it; auth.ORM builds one from a generated table.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/hash"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/orm"
	"github.com/isurutmv/cogwheel/signedurl"
)

// Authenticatable is implemented by the user model (on its pointer type).
type Authenticatable interface {
	AuthID() any          // the primary key
	AuthPassword() string // the password hash
}

// PasswordSetter lets password resets and rehashing store a new hash.
type PasswordSetter interface{ SetAuthPassword(hash string) }

// Rememberable users support "remember me" logins.
type Rememberable interface {
	AuthRememberToken() string
	SetAuthRememberToken(token string)
}

// Verifiable users have an email address to verify.
type Verifiable interface {
	AuthEmail() string
	AuthEmailVerified() bool
	MarkAuthEmailVerified()
}

// Fields name what a Provider saves; providers map them to columns.
const (
	FieldPassword        = "password"
	FieldRememberToken   = "remember_token"
	FieldEmailVerifiedAt = "email_verified_at"
)

// Errors.
var (
	ErrUserNotFound       = errors.New("auth: user not found")
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	// ErrUnauthenticated renders as 401.
	ErrUnauthenticated = http.NewError(http.StatusUnauthorized, "Unauthenticated.")
	// ErrUnverified renders as 403.
	ErrUnverified = http.NewError(http.StatusForbidden, "Your email address is not verified.")
)

// Provider loads and saves users.
type Provider interface {
	// ByID returns the user with this ID (which may arrive as a string), or
	// ErrUserNotFound.
	ByID(ctx context.Context, id any) (Authenticatable, error)
	// ByLogin returns the user with this login (usually an email address), or
	// ErrUserNotFound.
	ByLogin(ctx context.Context, login string) (Authenticatable, error)
	// Save persists the given fields of u (see the Field constants).
	Save(ctx context.Context, u Authenticatable, fields ...string) error
}

// Notifier delivers links to users. LogNotifier logs them; the mail package
// (Phase 6) will send them by email.
type Notifier interface {
	PasswordResetLink(ctx context.Context, u Authenticatable, link string) error
	VerificationLink(ctx context.Context, u Authenticatable, link string) error
}

// Options configures a Manager.
type Options struct {
	Provider  Provider
	Hasher    *hash.Manager    // default: the hash package's manager
	Encrypter *crypt.Encrypter // remember-me cookies, signed URLs and JWTs
	// DB is the connection for API tokens and password resets (default: the
	// ORM's default connection).
	DB     func() (*database.DB, error)
	Router *http.Router // for links to named routes
	// BaseURL makes emailed links absolute (APP_URL).
	BaseURL  string
	Notifier Notifier // default: LogNotifier on slog.Default()

	RememberLifetime time.Duration // default 400 days
	SecureCookies    bool

	LoginRoute  string // default "login"
	NoticeRoute string // default "verification.notice"
	VerifyRoute string // default "verification.verify"
	ResetRoute  string // default "password.reset"

	TokensTable   string        // default "personal_access_tokens"
	ResetsTable   string        // default "password_reset_tokens"
	ResetExpiry   time.Duration // default 60 minutes
	ResetThrottle time.Duration // default 60 seconds
	VerifyExpiry  time.Duration // default 60 minutes

	JWTTTL time.Duration // default 1 hour
	Issuer string        // JWT iss claim
}

// Manager holds the guards and the services auth needs.
type Manager struct {
	o      Options
	guards map[string]Guard
	signer *signedurl.Signer

	dummyOnce sync.Once
	dummy     string
}

// NewManager creates a manager with three guards: "web" (sessions), "api" (API
// tokens) and "jwt" (when Options.Encrypter is set).
func NewManager(o Options) (*Manager, error) {
	if o.Provider == nil {
		return nil, errors.New("auth: Options.Provider is required")
	}
	def := func(s *string, v string) {
		if *s == "" {
			*s = v
		}
	}
	def(&o.LoginRoute, "login")
	def(&o.NoticeRoute, "verification.notice")
	def(&o.VerifyRoute, "verification.verify")
	def(&o.ResetRoute, "password.reset")
	def(&o.TokensTable, "personal_access_tokens")
	def(&o.ResetsTable, "password_reset_tokens")
	dur := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	dur(&o.RememberLifetime, 400*24*time.Hour)
	dur(&o.ResetExpiry, time.Hour)
	dur(&o.ResetThrottle, time.Minute)
	dur(&o.VerifyExpiry, time.Hour)
	dur(&o.JWTTTL, time.Hour)
	if o.Notifier == nil {
		o.Notifier = LogNotifier{}
	}
	m := &Manager{o: o, guards: map[string]Guard{}}
	m.guards["web"] = &SessionGuard{m: m, name: "web"}
	m.guards["api"] = &TokenGuard{m: m, name: "api"}
	if o.Encrypter != nil {
		m.signer = signedurl.New(o.Encrypter)
		m.guards["jwt"] = &JWTGuard{m: m, name: "jwt"}
	}
	return m, nil
}

func (m *Manager) hasher() *hash.Manager {
	if m.o.Hasher != nil {
		return m.o.Hasher
	}
	return nil
}

func (m *Manager) hashCheck(password, encoded string) bool {
	if h := m.hasher(); h != nil {
		return h.Check(password, encoded)
	}
	return hash.Check(password, encoded)
}

func (m *Manager) hashMake(password string) (string, error) {
	if h := m.hasher(); h != nil {
		return h.Make(password)
	}
	return hash.Make(password)
}

func (m *Manager) needsRehash(encoded string) bool {
	if h := m.hasher(); h != nil {
		return h.NeedsRehash(encoded)
	}
	return hash.NeedsRehash(encoded)
}

// SetNotifier replaces how reset and verification links are delivered, for
// example with a mailer, or with a recorder in tests.
func (m *Manager) SetNotifier(n Notifier) { m.o.Notifier = n }

// Provider returns the user provider.
func (m *Manager) Provider() Provider { return m.o.Provider }

// Signer returns the URL signer (nil without an Encrypter).
func (m *Manager) Signer() *signedurl.Signer { return m.signer }

// Guard returns a guard by name, or nil.
func (m *Manager) Guard(name string) Guard { return m.guards[name] }

// Extend adds or replaces a guard.
func (m *Manager) Extend(name string, g Guard) { m.guards[name] = g }

// Validate checks credentials without logging in. A matching password whose hash
// is outdated (another algorithm or cost) is rehashed and saved.
func (m *Manager) Validate(ctx context.Context, login, password string) (Authenticatable, error) {
	u, err := m.o.Provider.ByLogin(ctx, login)
	if errors.Is(err, ErrUserNotFound) {
		m.hashCheck(password, m.dummyHash()) // keep the timing of a real check
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	if !m.hashCheck(password, u.AuthPassword()) {
		return nil, ErrInvalidCredentials
	}
	if ps, ok := u.(PasswordSetter); ok && m.needsRehash(u.AuthPassword()) {
		if h, err := m.hashMake(password); err == nil {
			ps.SetAuthPassword(h)
			if err := m.o.Provider.Save(ctx, u, FieldPassword); err != nil {
				return nil, err
			}
		}
	}
	return u, nil
}

func (m *Manager) dummyHash() string {
	m.dummyOnce.Do(func() {
		m.dummy, _ = m.hashMake("cogwheel-timing-dummy")
	})
	return m.dummy
}

func (m *Manager) url(name string, params ...any) (string, error) {
	if m.o.Router == nil {
		return "", errors.New("auth: Options.Router is required for links")
	}
	return m.o.Router.URL(name, params...)
}

func (m *Manager) absolute(u string) string {
	if strings.HasPrefix(u, "/") && m.o.BaseURL != "" {
		return strings.TrimRight(m.o.BaseURL, "/") + u
	}
	return u
}

func (m *Manager) db() (*database.DB, error) {
	if m.o.DB == nil {
		return orm.DB()
	}
	return m.o.DB()
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- the default manager and request helpers --------------------------------------------

var (
	mgrMu sync.RWMutex
	mgr   *Manager
)

// Use makes m the manager behind the package-level functions (the application's
// AuthServiceProvider calls it).
func Use(m *Manager) {
	mgrMu.Lock()
	mgr = m
	mgrMu.Unlock()
}

// Default returns the manager set with Use.
func Default() *Manager {
	mgrMu.RLock()
	defer mgrMu.RUnlock()
	return mgr
}

const (
	guardKey = "cogwheel.auth.guard"
	userKey  = "cogwheel.auth.user."
	tokenKey = "cogwheel.auth.token" //nolint:gosec // a context key, not a credential
)

// cached wraps a resolved user so a guest result can be cached too.
type cached struct{ u Authenticatable }

func httpContext(ctx context.Context) *http.Context {
	return http.FromContext(ctx)
}

func currentGuard(c *http.Context) Guard {
	m := Default()
	if m == nil {
		return nil
	}
	if v, ok := c.Get(guardKey); ok {
		if g := m.Guard(v.(string)); g != nil {
			return g
		}
	}
	return m.Guard("web")
}

// Current returns the authenticated user of the request (through the guard that
// authenticated it, or the session guard), or nil.
func Current(ctx context.Context) Authenticatable {
	c := httpContext(ctx)
	if c == nil {
		return nil
	}
	g := currentGuard(c)
	if g == nil {
		return nil
	}
	u, err := g.User(c)
	if err != nil {
		c.Logger().Error("auth: resolving user failed", "error", err)
		return nil
	}
	return u
}

// User returns the authenticated user as T (the zero T for guests):
//
//	user := auth.User[*models.User](c)
func User[T any](ctx context.Context) T {
	t, _ := Current(ctx).(T)
	return t
}

// Check reports whether the request is authenticated.
func Check(ctx context.Context) bool { return Current(ctx) != nil }

// ID returns the authenticated user's ID, or nil.
func ID(ctx context.Context) any {
	if u := Current(ctx); u != nil {
		return u.AuthID()
	}
	return nil
}

func sessionGuard() (*SessionGuard, error) {
	m := Default()
	if m == nil {
		return nil, errors.New("auth: no manager; call auth.Use (the AuthServiceProvider does)")
	}
	return m.Guard("web").(*SessionGuard), nil
}

// Login logs u in with the session guard; remember sets a long-lived cookie.
func Login(c *http.Context, u Authenticatable, remember bool) error {
	g, err := sessionGuard()
	if err != nil {
		return err
	}
	return g.Login(c, u, remember)
}

// Attempt checks credentials and logs the user in when they match.
func Attempt(c *http.Context, login, password string, remember bool) (bool, error) {
	g, err := sessionGuard()
	if err != nil {
		return false, err
	}
	return g.Attempt(c, login, password, remember)
}

// Logout logs the session user out and invalidates the session.
func Logout(c *http.Context) error {
	g, err := sessionGuard()
	if err != nil {
		return err
	}
	return g.Logout(c)
}

// LogNotifier logs password reset and verification links instead of emailing
// them. It is the default until the mail package arrives.
type LogNotifier struct{ Logger *slog.Logger }

func (n LogNotifier) logger() *slog.Logger {
	if n.Logger != nil {
		return n.Logger
	}
	return slog.Default()
}

// PasswordResetLink implements Notifier.
func (n LogNotifier) PasswordResetLink(ctx context.Context, u Authenticatable, link string) error {
	n.logger().InfoContext(ctx, "password reset link", "user", fmt.Sprint(u.AuthID()), "link", link)
	return nil
}

// VerificationLink implements Notifier.
func (n LogNotifier) VerificationLink(ctx context.Context, u Authenticatable, link string) error {
	n.logger().InfoContext(ctx, "email verification link", "user", fmt.Sprint(u.AuthID()), "link", link)
	return nil
}
