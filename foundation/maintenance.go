package foundation

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/http"
)

// Maintenance describes maintenance mode, as `down` sets it.
type Maintenance struct {
	Time time.Time `json:"time"`
	// Secret, when set, lets you in: visiting /<secret> sets a cookie that
	// bypasses maintenance mode. It is stored hashed.
	SecretHash string `json:"secret_hash,omitempty"`
	// Retry is the Retry-After header, in seconds (0: none).
	Retry int `json:"retry,omitempty"`
	// Refresh asks browsers to reload after this many seconds (0: none).
	Refresh int `json:"refresh,omitempty"`
	// Redirect sends browsers there instead of showing the 503 page.
	Redirect string `json:"redirect,omitempty"`
	// Status is the response status (default 503).
	Status int `json:"status,omitempty"`
	// Except lists path prefixes that keep working, such as /health.
	Except []string `json:"except,omitempty"`
	// Message is shown on the page.
	Message string `json:"message,omitempty"`
}

const maintenanceCookie = "cogwheel_maintenance"

// maintenanceState caches the down file, checked at most once a second.
type maintenanceState struct {
	mu      sync.Mutex
	checked time.Time
	info    *Maintenance
}

func (a *Application) maintenanceFile() string { return a.StoragePath("framework", "down") }

// MaintenanceMode reports whether the app is down for maintenance, and how.
func (a *Application) MaintenanceMode() (*Maintenance, bool) {
	a.maint.mu.Lock()
	defer a.maint.mu.Unlock()
	if time.Since(a.maint.checked) >= time.Second {
		a.maint.info = readMaintenance(a.maintenanceFile())
		a.maint.checked = time.Now()
	}
	return a.maint.info, a.maint.info != nil
}

// IsDownForMaintenance reports whether the app is in maintenance mode.
func (a *Application) IsDownForMaintenance() bool {
	_, down := a.MaintenanceMode()
	return down
}

func readMaintenance(path string) *Maintenance {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m Maintenance
	if json.Unmarshal(raw, &m) != nil {
		return &Maintenance{} // a down file we can't read still means down
	}
	return &m
}

// Down puts the app in maintenance mode, with secret (if any) as the way in.
// Every process sharing the storage directory notices within a second.
func (a *Application) Down(m Maintenance, secret string) error {
	if m.Time.IsZero() {
		m.Time = time.Now().UTC()
	}
	if secret != "" {
		m.SecretHash = hashSecret(secret)
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	path := a.maintenanceFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // the app's storage directory
		return err
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return err
	}
	a.maint.mu.Lock()
	a.maint.info, a.maint.checked = &m, time.Now()
	a.maint.mu.Unlock()
	return nil
}

// Up takes the app out of maintenance mode.
func (a *Application) Up() error {
	err := os.Remove(a.maintenanceFile())
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	a.maint.mu.Lock()
	a.maint.info, a.maint.checked = nil, time.Now()
	a.maint.mu.Unlock()
	return err
}

func hashSecret(s string) string {
	sum := sha256.Sum256([]byte("cogwheel-maintenance:" + s))
	return hex.EncodeToString(sum[:])
}

// maintenanceMiddleware answers 503 while the app is down, except for its
// exceptions, the secret path and visitors holding the bypass cookie.
func (a *Application) maintenanceMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(c *http.Context) error {
		m, down := a.MaintenanceMode()
		if !down {
			return next(c)
		}
		path := c.Request().URL.Path
		for _, p := range m.Except {
			if strings.HasPrefix(path, p) {
				return next(c)
			}
		}
		if m.SecretHash != "" {
			if v, ok := c.Cookie(maintenanceCookie); ok && subtle.ConstantTimeCompare([]byte(v), []byte(m.SecretHash)) == 1 {
				return next(c)
			}
			if len(path) > 1 && subtle.ConstantTimeCompare([]byte(hashSecret(path[1:])), []byte(m.SecretHash)) == 1 {
				c.SetCookie(&http.Cookie{Name: maintenanceCookie, Value: m.SecretHash, Path: "/", HttpOnly: true,
					SameSite: http.SameSiteLaxMode, Secure: c.Request().TLS != nil, MaxAge: 12 * 3600})
				return c.Redirect("/")
			}
		}
		if m.Redirect != "" && path != m.Redirect && !c.WantsJSON() {
			return c.Redirect(m.Redirect)
		}
		if m.Retry > 0 {
			c.SetHeader("Retry-After", strconv.Itoa(m.Retry))
		}
		if m.Refresh > 0 {
			c.SetHeader("Refresh", strconv.Itoa(m.Refresh))
		}
		status := m.Status
		if status == 0 {
			status = http.StatusServiceUnavailable
		}
		msg := m.Message
		if msg == "" {
			msg = "Down for maintenance. Back soon."
		}
		return http.NewError(status, msg)
	}
}

// ---- down and up --------------------------------------------------------------------------------

type downCommand struct{ app *Application }

func (*downCommand) Signature() string {
	return `down
		{--secret= : A path that lets you in: visit /<secret> to get a bypass cookie}
		{--retry= : Seconds clients should wait before retrying (Retry-After)}
		{--refresh= : Seconds after which browsers reload the page}
		{--redirect= : Send browsers to this path instead of the 503 page}
		{--status=503 : The status code to answer with}
		{--message= : The message on the page}
		{--except=* : Path prefixes that keep working (besides /health)}`
}
func (*downCommand) Description() string { return "Put the application into maintenance mode" }
func (*downCommand) skipBoot()           {}

func (cmd *downCommand) Handle(c *console.Context) error {
	m := Maintenance{Redirect: c.Option("redirect"), Message: c.Option("message"),
		Except: append([]string{"/health"}, c.Options("except")...)}
	for flag, dst := range map[string]*int{"retry": &m.Retry, "refresh": &m.Refresh, "status": &m.Status} {
		if v := c.Option(flag); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				return errors.New("--" + flag + " must be a number")
			}
			*dst = n
		}
	}
	secret := c.Option("secret")
	if err := cmd.app.Down(m, secret); err != nil {
		return err
	}
	c.Warn("The application is now in maintenance mode.")
	if secret != "" {
		c.Println("  Visit %s to bypass it.", c.Bold("/"+secret))
	}
	c.Println("  Queue workers pause and scheduled tasks are skipped until %s.", c.Bold("up"))
	return nil
}

type upCommand struct{ app *Application }

func (*upCommand) Signature() string   { return `up` }
func (*upCommand) Description() string { return "Bring the application out of maintenance mode" }
func (*upCommand) skipBoot()           {}

func (cmd *upCommand) Handle(c *console.Context) error {
	if !cmd.app.IsDownForMaintenance() {
		c.Info("The application is not in maintenance mode.")
		return nil
	}
	if err := cmd.app.Up(); err != nil {
		return err
	}
	c.Success("The application is up.")
	return nil
}
