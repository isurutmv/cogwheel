package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	nethttp "net/http"
	"net/url"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/redis"
	"github.com/isurutmv/cogwheel/validation"
)

// Config configures sessions.
type Config struct {
	// Driver is "file" (default), "cookie", "database", "redis" or "memory".
	Driver string
	// Lifetime is how long an idle session lives (default 2 hours).
	Lifetime time.Duration
	// ExpireOnClose makes the cookie last until the browser closes.
	ExpireOnClose bool
	// Cookie names the session cookie (default "cogwheel_session").
	Cookie string
	Path   string // default "/"
	Domain string
	// Secure sends the cookie over HTTPS only. Turn it on in production.
	Secure bool
	// SameSite is "lax" (default), "strict" or "none".
	SameSite string
	// Files is the directory of the file driver (default storage/framework/sessions).
	Files string
	// Table is the database driver's table (default "sessions").
	Table string
}

// Manager loads and saves sessions around requests.
type Manager struct {
	cfg   Config
	store Store
	enc   *crypt.Encrypter
	db    func() (*database.DB, error)
	redis func() (*redis.Client, error)
}

// Option configures a Manager.
type Option func(*Manager)

// WithEncrypter supplies the encrypter the cookie driver needs (crypt.FromAppKey).
func WithEncrypter(e *crypt.Encrypter) Option { return func(m *Manager) { m.enc = e } }

// WithDatabase supplies the connection for the database driver.
func WithDatabase(db func() (*database.DB, error)) Option { return func(m *Manager) { m.db = db } }

// WithRedis supplies the connection for the redis driver.
func WithRedis(client func() (*redis.Client, error)) Option {
	return func(m *Manager) { m.redis = client }
}

// WithStore uses a custom store, whatever Config.Driver says.
func WithStore(s Store) Option { return func(m *Manager) { m.store = s } }

// NewManager creates a manager for cfg.
func NewManager(cfg Config, opts ...Option) (*Manager, error) {
	if cfg.Lifetime <= 0 {
		cfg.Lifetime = 2 * time.Hour
	}
	if cfg.Cookie == "" {
		cfg.Cookie = "cogwheel_session"
	}
	if cfg.Path == "" {
		cfg.Path = "/"
	}
	if cfg.Driver == "" {
		cfg.Driver = "file"
	}
	m := &Manager{cfg: cfg}
	for _, o := range opts {
		o(m)
	}
	if m.store != nil {
		return m, nil
	}
	switch cfg.Driver {
	case "file":
		dir := cfg.Files
		if dir == "" {
			dir = "storage/framework/sessions"
		}
		m.store = NewFileStore(dir, cfg.Lifetime)
	case "memory", "array":
		m.store = NewMemoryStore()
	case "database":
		if m.db == nil {
			return nil, errors.New("session: the database driver needs session.WithDatabase")
		}
		m.store = NewDatabaseStore(m.db, cfg.Table, cfg.Lifetime)
	case "redis":
		if m.redis == nil {
			return nil, errors.New("session: the redis driver needs session.WithRedis")
		}
		m.store = NewRedisStore(m.redis)
	case "cookie":
		if m.enc == nil {
			return nil, errors.New("session: the cookie driver needs session.WithEncrypter (it encrypts with APP_KEY)")
		}
	default:
		return nil, fmt.Errorf("session: unknown driver %q (use file, cookie, database, redis or memory)", cfg.Driver)
	}
	return m, nil
}

// Config returns the manager's configuration.
func (m *Manager) Config() Config { return m.cfg }

// Store returns the store (nil for the cookie driver).
func (m *Manager) Store() Store { return m.store }

// Middleware starts the session for each request and saves it, with its cookie,
// just before the response headers are sent. Failed validation in a handler then
// redirects back to the form with the errors and input flashed.
func (m *Manager) Middleware() http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			s := m.load(c)
			c.Set(contextKey, s)
			c.SetValidationResponder(m.respond)
			c.Response().BeforeWrite(func() { m.save(c, s) })
			err := next(c)
			if err == nil {
				c.Response().Commit() // the handler wrote nothing; still save
			}
			return err
		}
	}
}

func (m *Manager) bg(c *http.Context) context.Context {
	return context.WithoutCancel(c.Request().Context())
}

func (m *Manager) load(c *http.Context) *Session {
	val, ok := c.Cookie(m.cfg.Cookie)
	if !ok || val == "" {
		return newSession(newID(), nil)
	}
	var raw []byte
	id := val
	if m.cfg.Driver == "cookie" && m.store == nil {
		plain, err := m.enc.Decrypt(val, []byte(m.cfg.Cookie))
		if err != nil {
			return newSession(newID(), nil)
		}
		raw, id = plain, newID()
	} else {
		if !validID(val) {
			return newSession(newID(), nil)
		}
		data, err := m.store.Read(m.bg(c), val)
		if err != nil {
			c.Logger().Error("session read failed", "error", err)
		}
		if data == nil {
			// Unknown or expired: start fresh with a new ID rather than adopting the
			// client's (session fixation).
			return newSession(newID(), nil)
		}
		raw = data
	}
	values := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &values); err != nil {
		return newSession(newID(), nil)
	}
	return newSession(id, values)
}

func (m *Manager) cookie(value string) *nethttp.Cookie {
	ck := &nethttp.Cookie{ //nolint:gosec // Secure is configurable: local development runs over plain HTTP
		Name:     m.cfg.Cookie,
		Value:    value,
		Path:     m.cfg.Path,
		Domain:   m.cfg.Domain,
		Secure:   m.cfg.Secure,
		HttpOnly: true,
		SameSite: sameSite(m.cfg.SameSite),
	}
	if !m.cfg.ExpireOnClose {
		ck.MaxAge = int(m.cfg.Lifetime / time.Second)
		ck.Expires = clock.Now().Add(m.cfg.Lifetime)
	}
	return ck
}

func sameSite(s string) nethttp.SameSite {
	switch strings.ToLower(s) {
	case "strict":
		return nethttp.SameSiteStrictMode
	case "none":
		return nethttp.SameSiteNoneMode
	}
	return nethttp.SameSiteLaxMode
}

type toucher interface {
	Touch(ctx context.Context, id string) error
}

// save persists the session and sets its cookie. It runs once, from the
// response's BeforeWrite hook.
func (m *Manager) save(c *http.Context, s *Session) {
	if s.saved {
		return
	}
	s.saved = true
	if uri := c.Request().URL.RequestURI(); isPageLoad(c) && http.IsLocalPath(uri) {
		s.SetPreviousURL(uri)
	}
	s.ageFlash()
	payload, err := json.Marshal(s.values)
	if err != nil {
		c.Logger().Error("session encode failed", "error", err)
		return
	}
	ctx := m.bg(c)
	if m.cfg.Driver == "cookie" && m.store == nil {
		val, err := m.enc.Encrypt(payload, []byte(m.cfg.Cookie))
		if err != nil {
			c.Logger().Error("session encrypt failed", "error", err)
			return
		}
		if len(val) > 4000 {
			c.Logger().Warn("session cookie exceeds 4 KB; browsers will drop it (use the file or database driver)", "bytes", len(val))
		}
		c.SetCookie(m.cookie(val))
		return
	}
	switch {
	case s.dirty || s.oldID != "":
		err = m.store.Write(ctx, s.id, payload, m.cfg.Lifetime)
	default:
		if t, ok := m.store.(toucher); ok {
			err = t.Touch(ctx, s.id)
		}
	}
	if err != nil {
		c.Logger().Error("session write failed", "error", err)
	}
	if s.oldID != "" {
		if err := m.store.Destroy(ctx, s.oldID); err != nil {
			c.Logger().Error("session destroy failed", "error", err)
		}
	}
	c.SetCookie(m.cookie(s.id))
	if mrand.IntN(100) < 2 { //nolint:gosec // a cleanup lottery, not a secret
		store, life := m.store, m.cfg.Lifetime
		go func() {
			gctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			_ = store.GC(gctx, life)
		}()
	}
}

// respond sends a browser that failed validation back to the form.
func (m *Manager) respond(c *http.Context, errs *validation.Errors) error {
	s := From(c)
	if s == nil {
		return errors.New("session: no session")
	}
	s.FlashErrors(errs)
	req := c.Request()
	switch {
	case req.MultipartForm != nil:
		s.FlashInput(url.Values(req.MultipartForm.Value))
	case len(req.PostForm) > 0:
		s.FlashInput(req.PostForm)
	}
	back := s.PreviousURL()
	if !http.IsLocalPath(back) {
		back = ""
	}
	if back == "" {
		back = sameHostReferer(c)
	}
	if back == "" {
		back = "/"
	}
	return c.Redirect(back, nethttp.StatusSeeOther)
}

func sameHostReferer(c *http.Context) string {
	ref := c.Request().Referer()
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil || u.Host != c.Request().Host || !http.IsLocalPath(u.RequestURI()) {
		return ""
	}
	return u.RequestURI()
}

// isPageLoad reports whether the request loads a page the visitor could be sent
// back to: a GET answered with HTML that isn't a background fetch (XHR, prefetch,
// or a browser loading an image, script or stylesheet).
func isPageLoad(c *http.Context) bool {
	req := c.Request()
	if req.Method != nethttp.MethodGet || c.WantsJSON() ||
		req.Header.Get("X-Requested-With") == "XMLHttpRequest" ||
		req.Header.Get("Sec-Purpose") != "" || req.Header.Get("Purpose") != "" {
		return false
	}
	if dest := req.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "document" {
		return false
	}
	return strings.HasPrefix(c.Response().Header().Get("Content-Type"), "text/html")
}
