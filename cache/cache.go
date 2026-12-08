// Package cache stores values for a while: query results, rendered fragments,
// API responses. Stores keep the bytes (memory, file, database, redis, null);
// a Repository encodes values as JSON, prefixes keys, and adds Remember, tags
// and atomic locks.
//
//	posts, err := cache.Remember(ctx, "posts:popular", time.Hour, func(ctx context.Context) ([]models.Post, error) {
//		return models.Posts.Query().Latest().Limit(10).Get(ctx)
//	})
//
//	cache.Tags("posts").Flush(ctx) // forget everything tagged "posts"
//
//	lock := cache.NewLock("reports:daily", time.Minute)
//	if ok, _ := lock.Get(ctx); ok {
//		defer lock.Release(ctx)
//		...
//	}
package cache

import (
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // a namespace for tag versions, not security
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Store keeps raw values by key. Keys arrive fully prefixed.
type Store interface {
	// Get returns a value, or found=false when it is missing or expired.
	Get(ctx context.Context, key string) (value []byte, found bool, err error)
	// Put stores a value; ttl 0 keeps it until deleted.
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// Add stores a value only if the key is missing (or expired), atomically,
	// and reports whether it did.
	Add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error)
	// Increment adds by to an integer value (a missing key starts at 0, kept
	// without expiry) and returns the result.
	Increment(ctx context.Context, key string, by int64) (int64, error)
	// Forget deletes a key.
	Forget(ctx context.Context, key string) error
	// ForgetIf deletes a key only if it holds value, atomically, and reports
	// whether it did. Locks release with it.
	ForgetIf(ctx context.Context, key string, value []byte) (bool, error)
	// Flush deletes everything in the store (with its prefix, for shared stores).
	Flush(ctx context.Context) error
}

// Repository is a cache on a store, with JSON encoding, a key prefix, tags and
// locks. It is safe for concurrent use.
type Repository struct {
	store  Store
	prefix string
	tags   []string
	flight *group
}

// New returns a repository on store; every key gets prefix.
func New(store Store, prefix string) *Repository {
	return &Repository{store: store, prefix: prefix, flight: &group{}}
}

// Store returns the underlying store.
func (r *Repository) Store() Store { return r.store }

// key turns a user key into a store key, namespaced by the current tag
// versions for tagged repositories.
func (r *Repository) key(ctx context.Context, key string) (string, error) {
	if len(r.tags) == 0 {
		return r.prefix + key, nil
	}
	ns, err := r.namespace(ctx)
	if err != nil {
		return "", err
	}
	return r.prefix + "tagged:" + ns + ":" + key, nil
}

// Get decodes a value into dst (a pointer) and reports whether it was found.
func (r *Repository) Get(ctx context.Context, key string, dst any) (bool, error) {
	k, err := r.key(ctx, key)
	if err != nil {
		return false, err
	}
	raw, ok, err := r.store.Get(ctx, k)
	if err != nil || !ok {
		if err == nil {
			emit(ctx, "miss", key)
		}
		return false, err
	}
	emit(ctx, "hit", key)
	if err := json.Unmarshal(raw, dst); err != nil {
		return false, fmt.Errorf("cache: decoding %q: %w", key, err)
	}
	return true, nil
}

// Has reports whether a key holds a value.
func (r *Repository) Has(ctx context.Context, key string) (bool, error) {
	k, err := r.key(ctx, key)
	if err != nil {
		return false, err
	}
	_, ok, err := r.store.Get(ctx, k)
	return ok, err
}

// Put stores a value for ttl (0: until deleted).
func (r *Repository) Put(ctx context.Context, key string, value any, ttl time.Duration) error {
	k, err := r.key(ctx, key)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("cache: encoding %q: %w", key, err)
	}
	emit(ctx, "write", key)
	return r.store.Put(ctx, k, raw, ttl)
}

// Forever stores a value until deleted.
func (r *Repository) Forever(ctx context.Context, key string, value any) error {
	return r.Put(ctx, key, value, 0)
}

// Add stores a value only if the key is empty, and reports whether it did.
func (r *Repository) Add(ctx context.Context, key string, value any, ttl time.Duration) (bool, error) {
	k, err := r.key(ctx, key)
	if err != nil {
		return false, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return false, fmt.Errorf("cache: encoding %q: %w", key, err)
	}
	added, err := r.store.Add(ctx, k, raw, ttl)
	if added {
		emit(ctx, "write", key)
	}
	return added, err
}

// Pull decodes a value into dst and deletes it.
func (r *Repository) Pull(ctx context.Context, key string, dst any) (bool, error) {
	ok, err := r.Get(ctx, key, dst)
	if err != nil || !ok {
		return ok, err
	}
	return true, r.Forget(ctx, key)
}

// Forget deletes a key.
func (r *Repository) Forget(ctx context.Context, key string) error {
	k, err := r.key(ctx, key)
	if err != nil {
		return err
	}
	emit(ctx, "forget", key)
	return r.store.Forget(ctx, k)
}

// Increment adds by (default 1) to an integer value and returns the result.
func (r *Repository) Increment(ctx context.Context, key string, by ...int64) (int64, error) {
	n := int64(1)
	if len(by) > 0 {
		n = by[0]
	}
	k, err := r.key(ctx, key)
	if err != nil {
		return 0, err
	}
	return r.store.Increment(ctx, k, n)
}

// Decrement subtracts by (default 1) from an integer value.
func (r *Repository) Decrement(ctx context.Context, key string, by ...int64) (int64, error) {
	n := int64(1)
	if len(by) > 0 {
		n = by[0]
	}
	return r.Increment(ctx, key, -n)
}

// Flush deletes everything in the store. On a tagged repository it deletes only
// the values with those tags.
func (r *Repository) Flush(ctx context.Context) error {
	emit(ctx, "flush", "")
	if len(r.tags) == 0 {
		return r.store.Flush(ctx)
	}
	for _, t := range r.tags {
		if err := r.store.Put(ctx, r.tagKey(t), []byte(strconv.Quote(randomID())), 0); err != nil {
			return err
		}
	}
	return nil
}

// ---- tags --------------------------------------------------------------------------

// Tags returns a repository whose values belong to the tags. Reading needs the
// same tags; flushing it forgets every value with any of them:
//
//	cache.Tags("people", "authors").Put(ctx, "ann", ann, time.Hour)
//	cache.Tags("authors").Flush(ctx)
//
// Each tag has a version; values are stored under a namespace made from their
// tags' versions, and flushing a tag gives it a new version, so old values are
// never read again and expire on their own. It works on every store.
func (r *Repository) Tags(names ...string) *Repository {
	cp := *r
	cp.tags = append(append([]string(nil), r.tags...), names...)
	return &cp
}

func (r *Repository) tagKey(tag string) string { return r.prefix + "tag:" + tag + ":version" }

func (r *Repository) namespace(ctx context.Context) (string, error) {
	versions := make([]string, len(r.tags))
	for i, t := range r.tags {
		raw, ok, err := r.store.Get(ctx, r.tagKey(t))
		if err != nil {
			return "", err
		}
		if !ok {
			raw = []byte(strconv.Quote(randomID()))
			added, err := r.store.Add(ctx, r.tagKey(t), raw, 0)
			if err != nil {
				return "", err
			}
			if !added { // someone else created it first
				if raw, _, err = r.store.Get(ctx, r.tagKey(t)); err != nil {
					return "", err
				}
			}
		}
		versions[i] = string(raw)
	}
	sum := sha1.Sum([]byte(strings.Join(versions, "|"))) //nolint:gosec // a namespace, not security
	return hex.EncodeToString(sum[:10]), nil
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- Remember ------------------------------------------------------------------------

// RememberIn returns the cached value for key, or calls fn, caches its result
// for ttl (0: until deleted) and returns it. Concurrent misses in this process
// call fn once. Errors from fn aren't cached.
func RememberIn[T any](r *Repository, ctx context.Context, key string, ttl time.Duration, fn func(context.Context) (T, error)) (T, error) {
	var v T
	ok, err := r.Get(ctx, key, &v)
	if err != nil || ok {
		return v, err
	}
	res, err := r.flight.do(r.prefix+strings.Join(r.tags, ",")+"\x00"+key, func() (any, error) {
		var v T
		if ok, err := r.Get(ctx, key, &v); err != nil || ok {
			return v, err
		}
		v, err := fn(ctx)
		if err != nil {
			return v, err
		}
		return v, r.Put(ctx, key, v, ttl)
	})
	if res != nil {
		v = res.(T)
	}
	return v, err
}

// GetIn decodes a cached value as T.
func GetIn[T any](r *Repository, ctx context.Context, key string) (T, bool, error) {
	var v T
	ok, err := r.Get(ctx, key, &v)
	return v, ok, err
}

// group runs one call per key at a time and shares its result (singleflight).
type group struct {
	mu    sync.Mutex
	calls map[string]*call
}

type call struct {
	wg  sync.WaitGroup
	val any
	err error
}

func (g *group) do(key string, fn func() (any, error)) (any, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = map[string]*call{}
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.val, c.err
	}
	c := &call{}
	c.wg.Add(1)
	g.calls[key] = c
	g.mu.Unlock()

	func() {
		defer func() {
			if p := recover(); p != nil {
				c.err = fmt.Errorf("cache: panic in Remember: %v", p)
			}
		}()
		c.val, c.err = fn()
	}()
	c.wg.Done()
	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()
	return c.val, c.err
}

// ---- locks ------------------------------------------------------------------------------

// ErrLockTimeout is returned by Block when the lock stays taken.
var ErrLockTimeout = errors.New("cache: timed out waiting for the lock")

// Lock is an atomic lock shared by every process using the store: only its
// owner can release it, and it expires after its ttl in case the owner dies.
type Lock struct {
	r     *Repository
	name  string
	owner string
	ttl   time.Duration
}

// Lock returns a lock with a random owner; ttl 0 means it never expires.
func (r *Repository) Lock(name string, ttl time.Duration) *Lock {
	return &Lock{r: r, name: name, owner: randomID(), ttl: ttl}
}

// RestoreLock returns a lock with a known owner, for releasing it elsewhere
// (another goroutine, a queued job).
func (r *Repository) RestoreLock(name, owner string) *Lock {
	return &Lock{r: r, name: name, owner: owner}
}

func (l *Lock) key() string { return l.r.prefix + "lock:" + l.name }

// Owner returns the token that identifies this lock's holder.
func (l *Lock) Owner() string { return l.owner }

// Get takes the lock if it is free and reports whether it did.
func (l *Lock) Get(ctx context.Context) (bool, error) {
	return l.r.store.Add(ctx, l.key(), []byte(l.owner), l.ttl)
}

// Block waits up to wait for the lock, retrying every 100ms.
func (l *Lock) Block(ctx context.Context, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		ok, err := l.Get(ctx)
		if err != nil || ok {
			return err
		}
		if time.Now().After(deadline) {
			return ErrLockTimeout
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Release frees the lock if this owner holds it, and reports whether it did.
func (l *Lock) Release(ctx context.Context) (bool, error) {
	return l.r.store.ForgetIf(ctx, l.key(), []byte(l.owner))
}

// ForceRelease frees the lock whoever holds it.
func (l *Lock) ForceRelease(ctx context.Context) error {
	return l.r.store.Forget(ctx, l.key())
}

// Run takes the lock, runs fn and releases it. It reports whether fn ran.
func (l *Lock) Run(ctx context.Context, fn func(context.Context) error) (bool, error) {
	ok, err := l.Get(ctx)
	if err != nil || !ok {
		return false, err
	}
	defer func() { _, _ = l.Release(context.WithoutCancel(ctx)) }()
	return true, fn(ctx)
}

// ---- the default repository -----------------------------------------------------------------

var (
	defMu sync.RWMutex
	def   = New(NewMemoryStore(), "")
)

// Default returns the default repository (an in-memory one until Use).
func Default() *Repository {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Use replaces the default repository.
func Use(r *Repository) {
	if r == nil {
		r = New(NewMemoryStore(), "")
	}
	defMu.Lock()
	def = r
	defMu.Unlock()
}

// Remember is RememberIn on the default repository.
func Remember[T any](ctx context.Context, key string, ttl time.Duration, fn func(context.Context) (T, error)) (T, error) {
	return RememberIn(Default(), ctx, key, ttl, fn)
}

// RememberForever caches fn's result until deleted.
func RememberForever[T any](ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	return RememberIn(Default(), ctx, key, 0, fn)
}

// Get decodes a value from the default repository as T.
func Get[T any](ctx context.Context, key string) (T, bool, error) {
	return GetIn[T](Default(), ctx, key)
}

// Put stores a value in the default repository.
func Put(ctx context.Context, key string, value any, ttl time.Duration) error {
	return Default().Put(ctx, key, value, ttl)
}

// Has reports whether the default repository holds key.
func Has(ctx context.Context, key string) (bool, error) { return Default().Has(ctx, key) }

// Add stores a value in the default repository if the key is empty.
func Add(ctx context.Context, key string, value any, ttl time.Duration) (bool, error) {
	return Default().Add(ctx, key, value, ttl)
}

// Forget deletes a key from the default repository.
func Forget(ctx context.Context, key string) error { return Default().Forget(ctx, key) }

// Increment adds to an integer in the default repository.
func Increment(ctx context.Context, key string, by ...int64) (int64, error) {
	return Default().Increment(ctx, key, by...)
}

// Flush empties the default repository.
func Flush(ctx context.Context) error { return Default().Flush(ctx) }

// Tags returns a tagged view of the default repository.
func Tags(names ...string) *Repository { return Default().Tags(names...) }

// NewLock returns a lock on the default repository.
func NewLock(name string, ttl time.Duration) *Lock { return Default().Lock(name, ttl) }
