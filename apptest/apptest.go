// Package apptest tests a Cogwheel application the way Laravel's feature tests
// do: boot the app, make requests to it in-process, and assert on the
// responses, the database, and faked mail, queues, events, storage and time.
//
//	func TestCreatePost(t *testing.T) {
//		app := apptest.New(t, bootstrap.App).RefreshDatabase(migrations.All()...)
//		user := factories.User().MustCreate(app)
//
//		app.ActingAs(user).
//			Post("/posts", apptest.Form{"title": "Hello"}).
//			AssertRedirect("/posts/1")
//
//		app.AssertDatabaseHas("posts", apptest.Row{"title": "Hello"})
//	}
//
// New sets the environment for testing: a fresh SQLite database file per test
// (unless .env.testing names another database), memory sessions and cache, the
// sync queue, the array mailer and quiet logs. Because it sets environment
// variables, tests that use it can't call t.Parallel.
package apptest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/migrate"
	"github.com/isurutmv/cogwheel/database/seed"
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/ratelimit"
)

// App is a booted application under test. It is a context.Context (the test's),
// so it can be passed wherever one is wanted: factories.User().MustCreate(app).
// Requests go through its default Client; NewClient makes others.
type App struct {
	context.Context
	*Client

	// T is the test.
	T testing.TB
	// App is the application.
	App *foundation.Application

	frozen bool
}

// Option changes how New prepares the application.
type Option func(*settings)

type settings struct {
	env map[string]string
}

// Env sets an environment variable for the test, over the defaults and
// .env.testing.
func Env(key, value string) Option {
	return func(s *settings) { s.env[key] = value }
}

// testKey is a valid APP_KEY for tests (32 zero bytes).
const testKey = "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// New boots the application boot returns, configured for testing, and shuts it
// down when the test ends.
func New(t testing.TB, boot func() *foundation.Application, opts ...Option) *App {
	t.Helper()
	s := &settings{env: map[string]string{}}
	for _, o := range opts {
		o(s)
	}
	vars := map[string]string{
		"APP_ENV":                "testing",
		"APP_DEBUG":              "false",
		"APP_KEY":                testKey,
		"APP_URL":                baseURL,
		"LOG_CHANNEL":            "stderr",
		"LOG_LEVEL":              "error",
		"DB_CONNECTION":          "sqlite",
		"SESSION_DRIVER":         "memory",
		"CACHE_STORE":            "memory",
		"QUEUE_CONNECTION":       "sync",
		"MAIL_MAILER":            "array",
		"BROADCAST_CONNECTION":   "local",
		"HASH_PBKDF2_ITERATIONS": "1000",
	}
	if root := projectRoot(); root != "" {
		if f, err := os.Open(filepath.Join(root, ".env.testing")); err == nil {
			parsed, err := env.Parse(f)
			_ = f.Close()
			if err != nil {
				t.Fatalf("apptest: .env.testing: %v", err)
			}
			for k, v := range parsed {
				vars[k] = v
			}
		}
	}
	for k, v := range s.env {
		vars[k] = v
	}
	if _, ok := vars["DB_DATABASE"]; !ok && isSQLite(vars["DB_CONNECTION"]) {
		vars["DB_DATABASE"] = filepath.Join(t.TempDir(), "test.sqlite")
	}
	for k, v := range vars {
		t.Setenv(k, v)
	}
	ratelimit.Use(nil) // attempts counted by an earlier test don't carry over

	fa := boot()
	a := &App{Context: t.Context(), T: t, App: fa}
	fa.WithMiddleware(a.middleware)
	h, err := fa.Handler()
	if err != nil {
		t.Fatalf("apptest: booting the application: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fa.Shutdown(ctx)
	})
	a.Client = newClient(a, h)
	return a
}

func isSQLite(driver string) bool {
	switch strings.ToLower(driver) {
	case "sqlite", "sqlite3":
		return true
	}
	return false
}

// projectRoot finds the directory with go.mod above the working directory.
func projectRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// ---- the container and the database -----------------------------------------------------

// Make resolves a service from the application's container.
func Make[T any](a *App) T {
	a.T.Helper()
	v, err := container.Make[T](a.App.Container())
	if err != nil {
		a.T.Fatalf("apptest: %v", err)
	}
	return v
}

// DB returns the default database connection.
func (a *App) DB() *database.DB {
	a.T.Helper()
	m, err := container.Make[*database.Manager](a.App.Container())
	if err != nil {
		a.T.Fatalf("apptest: no database: %v", err)
	}
	db, err := m.Connection("")
	if err != nil {
		a.T.Fatalf("apptest: %v", err)
	}
	return db
}

// RefreshDatabase drops every table and runs the migrations, so the test starts
// from an empty schema.
func (a *App) RefreshDatabase(migrations ...migrate.Entry) *App {
	a.T.Helper()
	if _, err := migrate.New(a.DB(), migrations).Fresh(a); err != nil {
		a.T.Fatalf("apptest: migrating: %v", err)
	}
	return a
}

// Seed runs seeders.
func (a *App) Seed(seeders ...seed.Seeder) *App {
	a.T.Helper()
	if err := seed.Call(a, a.DB(), seeders...); err != nil {
		a.T.Fatalf("apptest: seeding: %v", err)
	}
	return a
}

// ---- time ---------------------------------------------------------------------------------------

// Freeze stops the clock (package clock) at t, or now, for the rest of the test.
func (a *App) Freeze(t ...time.Time) *App {
	a.resetClockAtEnd()
	clock.Freeze(t...)
	return a
}

// Travel moves the clock by d and freezes it there for the rest of the test:
// links, sessions, cache entries and tokens expire as if the time had passed.
func (a *App) Travel(d time.Duration) *App {
	a.resetClockAtEnd()
	clock.Travel(d)
	return a
}

// TravelTo moves the clock to t and freezes it there.
func (a *App) TravelTo(t time.Time) *App { return a.Freeze(t) }

func (a *App) resetClockAtEnd() {
	if !a.frozen {
		a.frozen = true
		a.T.Cleanup(clock.Reset)
	}
}
