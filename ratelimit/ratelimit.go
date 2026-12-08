// Package ratelimit limits how often something may happen: requests per client,
// login attempts per email, messages per user.
//
//	ratelimit.For("api", func(c *http.Context) ratelimit.Limit {
//		return ratelimit.PerMinute(60) // per user when logged in, else per IP
//	})
//	api.Middleware(ratelimit.Throttle("api"))
//
//	if ratelimit.TooManyAttempts(ctx, "login:"+email, 5) { ... }
//
// Counts live in a Store. The memory store suits a single server; a shared
// store (Redis, arriving with the cache package) limits across servers.
package ratelimit

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/http"
)

// Store keeps hit counts in fixed windows.
type Store interface {
	// Hit adds one hit to key. A key without a current window starts one that
	// lasts decay. It returns the hits in the window and when it ends.
	Hit(ctx context.Context, key string, decay time.Duration) (hits int, resetAt time.Time, err error)
	// Get returns the hits in key's current window (0 when there is none).
	Get(ctx context.Context, key string) (hits int, resetAt time.Time, err error)
	// Clear forgets key.
	Clear(ctx context.Context, key string) error
}

// Limit allows Max hits per Decay for one key.
type Limit struct {
	Max   int
	Decay time.Duration
	// Key separates clients. Empty means the user's ID when logged in, otherwise
	// the client's IP address.
	Key string
	// Response replaces the 429 error.
	Response func(c *http.Context, retryAfter time.Duration) error

	unlimited bool
	also      []Limit
}

// PerSecond allows n hits per second.
func PerSecond(n int) Limit { return Limit{Max: n, Decay: time.Second} }

// PerMinute allows n hits per minute.
func PerMinute(n int) Limit { return Limit{Max: n, Decay: time.Minute} }

// PerHour allows n hits per hour.
func PerHour(n int) Limit { return Limit{Max: n, Decay: time.Hour} }

// PerDay allows n hits per day.
func PerDay(n int) Limit { return Limit{Max: n, Decay: 24 * time.Hour} }

// Every allows n hits per d.
func Every(n int, d time.Duration) Limit { return Limit{Max: n, Decay: d} }

// None doesn't limit, for example for admins.
func None() Limit { return Limit{unlimited: true} }

// By sets the key that separates clients.
func (l Limit) By(key string) Limit { l.Key = key; return l }

// WithResponse replaces the 429 error.
func (l Limit) WithResponse(fn func(c *http.Context, retryAfter time.Duration) error) Limit {
	l.Response = fn
	return l
}

// And combines limits, all of which apply: PerMinute(10).And(PerDay(1000)).
func (l Limit) And(others ...Limit) Limit {
	l.also = append(append([]Limit(nil), l.also...), others...)
	return l
}

// ErrTooManyRequests is the default response: 429 "Too Many Attempts."
var ErrTooManyRequests = http.NewError(http.StatusTooManyRequests, "Too Many Attempts.")

// Limiter counts hits in a store and holds named limits.
type Limiter struct {
	store Store
	mu    sync.RWMutex
	named map[string]func(c *http.Context) Limit
	now   func() time.Time
}

// New returns a limiter on store (default: a new memory store).
func New(store Store) *Limiter {
	if store == nil {
		store = NewMemoryStore()
	}
	return &Limiter{store: store, named: map[string]func(*http.Context) Limit{}, now: clock.Now}
}

// Store returns the limiter's store.
func (l *Limiter) Store() Store { return l.store }

// For names a limit computed per request, for Throttle.
func (l *Limiter) For(name string, fn func(c *http.Context) Limit) {
	l.mu.Lock()
	l.named[name] = fn
	l.mu.Unlock()
}

// Hit records one attempt for key and returns the attempts in the window.
func (l *Limiter) Hit(ctx context.Context, key string, decay time.Duration) (int, error) {
	n, _, err := l.store.Hit(ctx, key, decay)
	return n, err
}

// Attempts returns the attempts recorded for key in its current window.
func (l *Limiter) Attempts(ctx context.Context, key string) int {
	n, _, _ := l.store.Get(ctx, key)
	return n
}

// TooManyAttempts reports whether key has used its max attempts.
func (l *Limiter) TooManyAttempts(ctx context.Context, key string, maxAttempts int) bool {
	return l.Attempts(ctx, key) >= maxAttempts
}

// Remaining returns how many attempts key has left.
func (l *Limiter) Remaining(ctx context.Context, key string, maxAttempts int) int {
	return max(0, maxAttempts-l.Attempts(ctx, key))
}

// AvailableIn returns how long until key's window ends (0 when there is none).
func (l *Limiter) AvailableIn(ctx context.Context, key string) time.Duration {
	n, reset, _ := l.store.Get(ctx, key)
	if n == 0 {
		return 0
	}
	return max(0, reset.Sub(l.now()))
}

// Clear resets key, for example after a successful login.
func (l *Limiter) Clear(ctx context.Context, key string) error { return l.store.Clear(ctx, key) }

// Attempt runs fn unless key has used its max attempts per decay, and counts the
// attempt. It reports whether fn ran.
func (l *Limiter) Attempt(ctx context.Context, key string, maxAttempts int, decay time.Duration, fn func() error) (bool, error) {
	if l.TooManyAttempts(ctx, key, maxAttempts) {
		return false, nil
	}
	if _, err := l.Hit(ctx, key, decay); err != nil {
		return false, err
	}
	return true, fn()
}

// defaultKey is the user's ID, or the client's IP for guests.
func defaultKey(c *http.Context) string {
	if id := auth.ID(c); id != nil {
		return "user:" + fmt.Sprint(id)
	}
	return "ip:" + c.IP()
}

// Throttle applies the limit named with For.
func (l *Limiter) Throttle(name string) http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if err := l.throttle(c, name); err != nil {
				return err
			}
			return next(c)
		}
	}
}

func (l *Limiter) throttle(c *http.Context, name string) error {
	l.mu.RLock()
	fn := l.named[name]
	l.mu.RUnlock()
	if fn == nil {
		return fmt.Errorf("ratelimit: no limit named %q; define it with For", name)
	}
	return l.check(c, name, fn(c))
}

// Middleware applies fixed limits, keyed per user or IP:
// Middleware("uploads", PerMinute(10)). The prefix separates these counts from
// other routes'.
func (l *Limiter) Middleware(prefix string, limits ...Limit) http.Middleware {
	limit := combine(limits)
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if err := l.check(c, prefix, limit); err != nil {
				return err
			}
			return next(c)
		}
	}
}

func combine(limits []Limit) Limit {
	if len(limits) == 0 {
		return None()
	}
	return limits[0].And(limits[1:]...)
}

// check counts the request against every limit and sets the X-RateLimit headers
// of the tightest one.
func (l *Limiter) check(c *http.Context, name string, limit Limit) error {
	all := append([]Limit{limit}, limit.also...)
	remaining := -1
	for i, lim := range all {
		if lim.unlimited || lim.Max <= 0 {
			continue
		}
		key := lim.Key
		if key == "" {
			key = defaultKey(c)
		}
		key = "ratelimit:" + name + ":" + strconv.Itoa(i) + ":" + lim.Decay.String() + ":" + key
		hits, reset, err := l.store.Hit(c, key, lim.Decay)
		if err != nil {
			return err
		}
		left := max(0, lim.Max-hits)
		if remaining < 0 || left < remaining {
			remaining = left
			c.SetHeader("X-RateLimit-Limit", strconv.Itoa(lim.Max))
			c.SetHeader("X-RateLimit-Remaining", strconv.Itoa(left))
		}
		if hits > lim.Max {
			retry := max(time.Second, reset.Sub(l.now()).Round(time.Second))
			c.SetHeader("Retry-After", strconv.Itoa(int(retry/time.Second)))
			c.SetHeader("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
			if lim.Response != nil {
				return lim.Response(c, retry)
			}
			return ErrTooManyRequests
		}
	}
	return nil
}

// ---- the default limiter ---------------------------------------------------------

var (
	defMu sync.RWMutex
	def   = New(nil)
)

// Default returns the default limiter.
func Default() *Limiter {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Use replaces the default limiter, for example with one on a shared store.
func Use(l *Limiter) {
	if l == nil {
		l = New(nil)
	}
	defMu.Lock()
	def = l
	defMu.Unlock()
}

// For names a limit on the default limiter.
func For(name string, fn func(c *http.Context) Limit) { Default().For(name, fn) }

// Throttle applies a named limit from the default limiter.
func Throttle(name string) http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if err := Default().throttle(c, name); err != nil {
				return err
			}
			return next(c)
		}
	}
}

// Middleware applies fixed limits with the default limiter.
func Middleware(prefix string, limits ...Limit) http.Middleware {
	limit := combine(limits)
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if err := Default().check(c, prefix, limit); err != nil {
				return err
			}
			return next(c)
		}
	}
}

// Hit records an attempt on the default limiter.
func Hit(ctx context.Context, key string, decay time.Duration) (int, error) {
	return Default().Hit(ctx, key, decay)
}

// TooManyAttempts checks key on the default limiter.
func TooManyAttempts(ctx context.Context, key string, maxAttempts int) bool {
	return Default().TooManyAttempts(ctx, key, maxAttempts)
}

// Remaining returns key's remaining attempts on the default limiter.
func Remaining(ctx context.Context, key string, maxAttempts int) int {
	return Default().Remaining(ctx, key, maxAttempts)
}

// AvailableIn returns how long until key can try again on the default limiter.
func AvailableIn(ctx context.Context, key string) time.Duration {
	return Default().AvailableIn(ctx, key)
}

// Clear resets key on the default limiter.
func Clear(ctx context.Context, key string) error { return Default().Clear(ctx, key) }

// Attempt runs fn within a limit on the default limiter.
func Attempt(ctx context.Context, key string, maxAttempts int, decay time.Duration, fn func() error) (bool, error) {
	return Default().Attempt(ctx, key, maxAttempts, decay, fn)
}
