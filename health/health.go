// Package health answers the questions load balancers and orchestrators ask:
// is the process alive (/health), and can it serve traffic (/ready), which
// checks the database, Redis, the cache and anything else you register.
//
//	health.Routes(r, health.Config{Checks: []health.Check{
//		health.Database(dbs),
//		health.Redis(redisManager),
//		health.Func("payments", func(ctx context.Context) error { return stripe.Ping(ctx) }),
//	}})
//
// GET /ready answers 200 when every check passes, 503 otherwise:
//
//	{"status": "ok", "checks": {"database": {"status": "ok", "duration_ms": 1.2}}}
package health

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/cache"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/queue"
	"github.com/isurutmv/cogwheel/redis"
)

// Check is a dependency the app needs to serve traffic.
type Check struct {
	Name string
	Run  func(ctx context.Context) error
}

// Func makes a check from a function.
func Func(name string, fn func(ctx context.Context) error) Check { return Check{Name: name, Run: fn} }

// Database checks that a database connection answers ("" for the default).
func Database(m *database.Manager, connections ...string) Check {
	if len(connections) == 0 {
		connections = []string{""}
	}
	return Func("database", func(ctx context.Context) error {
		for _, name := range connections {
			db, err := m.Connection(name)
			if err != nil {
				return err
			}
			if err := db.Ping(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

// Redis checks that a Redis connection answers ("" for the default).
func Redis(m *redis.Manager, connection ...string) Check {
	name := ""
	if len(connection) > 0 {
		name = connection[0]
	}
	return Func("redis", func(ctx context.Context) error {
		c, err := m.Connection(name)
		if err != nil {
			return err
		}
		return c.Ping(ctx)
	})
}

// Cache checks that the cache stores and returns a value.
func Cache(c *cache.Repository) Check {
	return Func("cache", func(ctx context.Context) error {
		const key = "cogwheel:health"
		want := time.Now().UnixNano()
		if err := c.Put(ctx, key, want, time.Minute); err != nil {
			return err
		}
		var got int64
		ok, err := c.Get(ctx, key, &got)
		switch {
		case err != nil:
			return err
		case !ok || got != want:
			return errors.New("the value written wasn't read back")
		}
		return c.Forget(ctx, key)
	})
}

// Queue checks that the queue connection's storage answers ("" for the
// default; sync connections always pass).
func Queue(m *queue.Manager, connection ...string) Check {
	name := ""
	if len(connection) > 0 {
		name = connection[0]
	}
	return Func("queue", func(ctx context.Context) error {
		d, err := m.Driver(name)
		if err != nil || d == nil {
			return err
		}
		_, err = d.Size(ctx, "default")
		return err
	})
}

// Config configures the routes.
type Config struct {
	// Checks run for /ready.
	Checks []Check
	// Timeout bounds each check (default 3s).
	Timeout time.Duration
	// LivePath and ReadyPath default to /health and /ready.
	LivePath, ReadyPath string
	// Down reports that the app is in maintenance mode: /ready answers 503
	// (so traffic drains) while /health still answers 200.
	Down func() bool
}

// Result is a check's outcome.
type Result struct {
	Status   string  `json:"status"` // "ok" or "fail"
	Error    string  `json:"error,omitempty"`
	Duration float64 `json:"duration_ms"`
}

// Report is the answer to /ready.
type Report struct {
	Status string            `json:"status"`
	Checks map[string]Result `json:"checks"`
}

// Run runs the checks concurrently, each bounded by timeout.
func Run(ctx context.Context, checks []Check, timeout time.Duration) Report {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	rep := Report{Status: "ok", Checks: map[string]Result{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, ch := range checks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			start := time.Now()
			err := runOne(cctx, ch)
			res := Result{Status: "ok", Duration: float64(time.Since(start).Microseconds()) / 1000}
			if err != nil {
				res.Status, res.Error = "fail", err.Error()
			}
			mu.Lock()
			rep.Checks[ch.Name] = res
			if err != nil {
				rep.Status = "fail"
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return rep
}

func runOne(ctx context.Context, ch Check) error {
	done := make(chan error, 1)
	go func() {
		defer func() {
			if v := recover(); v != nil {
				done <- errors.New("the check panicked")
			}
		}()
		done <- ch.Run(ctx)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return errors.New("timed out")
	}
}

// Names returns the checks' names, sorted.
func Names(checks []Check) []string {
	out := make([]string, len(checks))
	for i, c := range checks {
		out[i] = c.Name
	}
	sort.Strings(out)
	return out
}

// Routes registers the liveness and readiness routes.
func Routes(r *http.Router, cfg Config) {
	if cfg.LivePath == "" {
		cfg.LivePath = "/health"
	}
	if cfg.ReadyPath == "" {
		cfg.ReadyPath = "/ready"
	}
	r.Get(cfg.LivePath, func(c *http.Context) error {
		c.SetHeader("Cache-Control", "no-store")
		return c.JSON(http.StatusOK, http.Map{"status": "ok"})
	}).Name("health").Undocumented()
	r.Get(cfg.ReadyPath, func(c *http.Context) error {
		c.SetHeader("Cache-Control", "no-store")
		if cfg.Down != nil && cfg.Down() {
			return c.JSON(http.StatusServiceUnavailable, Report{Status: "down", Checks: map[string]Result{}})
		}
		rep := Run(c, cfg.Checks, cfg.Timeout)
		code := http.StatusOK
		if rep.Status != "ok" {
			code = http.StatusServiceUnavailable
		}
		return c.JSON(code, rep)
	}).Name("ready").Undocumented()
}
