// Package container is Cogwheel's type-safe dependency injection container.
//
// Bindings are keyed by Go type, plus an optional name for when you need several
// values of the same type (for example two database connections). Generic helpers do
// the lookups, so application code never deals with string keys or type assertions:
//
//	container.Singleton(c, func(c *container.Container) (*sql.DB, error) {
//		return sql.Open("pgx", dsn)
//	})
//
//	db, err := container.Make[*sql.DB](c)
//
// Interfaces work the same way, which is how drivers are swapped:
//
//	container.Singleton(c, func(c *container.Container) (cache.Store, error) {
//		return redis.New(cfg), nil
//	})
//
// Resolve services while the application boots and keep the result. The container
// is safe for concurrent use, but it is not meant to be hit on every request.
package container

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
)

// ErrNotBound is reported (inside a *ResolveError) when nothing is bound for a type.
var ErrNotBound = errors.New("no binding registered")

// ErrCircular is reported (inside a *ResolveError) when a factory depends on itself,
// directly or through other bindings.
var ErrCircular = errors.New("circular dependency")

// ResolveError describes a failed resolution and the dependency path that led to it.
type ResolveError struct {
	// Path lists the bindings being resolved, outermost first. The last entry failed.
	Path []string
	Err  error
}

func (e *ResolveError) Error() string {
	return fmt.Sprintf("container: resolving %s: %v", strings.Join(e.Path, " -> "), e.Err)
}

func (e *ResolveError) Unwrap() error { return e.Err }

type key struct {
	typ  reflect.Type
	name string
}

func (k key) String() string {
	if k.name == "" {
		return k.typ.String()
	}
	return fmt.Sprintf("%s[%s]", k.typ, k.name)
}

func keyOf[T any](name string) key {
	return key{typ: reflect.TypeFor[T](), name: name}
}

type binding struct {
	shared  bool
	factory func(*Container) (any, error)

	mu    sync.Mutex
	done  bool
	value any
}

type registry struct {
	mu       sync.RWMutex
	bindings map[key]*binding
}

// Container holds service bindings. Create one with New.
//
// Factories receive a *Container that tracks the current resolution path, which is
// how circular dependencies are detected and reported.
type Container struct {
	reg   *registry
	stack []key
}

// New returns an empty container.
func New() *Container {
	return &Container{reg: &registry{bindings: make(map[key]*binding)}}
}

// Bind registers a transient binding: factory runs on every Make.
func Bind[T any](c *Container, factory func(*Container) (T, error)) {
	BindNamed(c, "", factory)
}

// BindNamed registers a named transient binding.
func BindNamed[T any](c *Container, name string, factory func(*Container) (T, error)) {
	c.set(keyOf[T](name), &binding{factory: erase(factory)})
}

// Singleton registers a shared binding: factory runs once, on first Make, and the
// result is reused. If the factory fails, the next Make tries again.
func Singleton[T any](c *Container, factory func(*Container) (T, error)) {
	SingletonNamed(c, "", factory)
}

// SingletonNamed registers a named shared binding.
func SingletonNamed[T any](c *Container, name string, factory func(*Container) (T, error)) {
	c.set(keyOf[T](name), &binding{shared: true, factory: erase(factory)})
}

// Instance registers an already-built value.
func Instance[T any](c *Container, value T) {
	InstanceNamed(c, "", value)
}

// InstanceNamed registers an already-built value under a name.
func InstanceNamed[T any](c *Container, name string, value T) {
	c.set(keyOf[T](name), &binding{shared: true, done: true, value: value})
}

// Make resolves the binding for T.
func Make[T any](c *Container) (T, error) {
	return MakeNamed[T](c, "")
}

// MakeNamed resolves the named binding for T.
func MakeNamed[T any](c *Container, name string) (T, error) {
	v, err := c.resolve(keyOf[T](name))
	if err != nil || v == nil {
		var zero T
		return zero, err
	}
	return v.(T), nil
}

// MustMake is like Make but panics on failure. Use it during boot, where a missing
// service is a programming error.
func MustMake[T any](c *Container) T {
	return MustMakeNamed[T](c, "")
}

// MustMakeNamed is like MakeNamed but panics on failure.
func MustMakeNamed[T any](c *Container, name string) T {
	v, err := MakeNamed[T](c, name)
	if err != nil {
		panic(err)
	}
	return v
}

// Has reports whether a binding exists for T.
func Has[T any](c *Container) bool {
	return HasNamed[T](c, "")
}

// HasNamed reports whether a named binding exists for T.
func HasNamed[T any](c *Container, name string) bool {
	_, ok := c.get(keyOf[T](name))
	return ok
}

func erase[T any](factory func(*Container) (T, error)) func(*Container) (any, error) {
	if factory == nil {
		panic("container: nil factory")
	}
	return func(c *Container) (any, error) {
		v, err := factory(c)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
}

func (c *Container) set(k key, b *binding) {
	c.reg.mu.Lock()
	c.reg.bindings[k] = b
	c.reg.mu.Unlock()
}

func (c *Container) get(k key) (*binding, bool) {
	c.reg.mu.RLock()
	b, ok := c.reg.bindings[k]
	c.reg.mu.RUnlock()
	return b, ok
}

func (c *Container) resolve(k key) (any, error) {
	for _, s := range c.stack {
		if s == k {
			return nil, c.fail(k, ErrCircular)
		}
	}
	b, ok := c.get(k)
	if !ok {
		return nil, c.fail(k, ErrNotBound)
	}

	// Factories get a view of the container that knows the resolution path.
	child := &Container{reg: c.reg, stack: append(c.stack[:len(c.stack):len(c.stack)], k)}
	if !b.shared {
		return child.call(b)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done {
		return b.value, nil
	}
	v, err := child.call(b)
	if err != nil {
		return nil, err
	}
	b.value, b.done = v, true
	return v, nil
}

func (c *Container) call(b *binding) (any, error) {
	v, err := b.factory(c)
	if err == nil {
		return v, nil
	}
	var re *ResolveError
	if errors.As(err, &re) {
		return nil, err // a nested resolution already recorded the full path
	}
	return nil, &ResolveError{Path: c.path(), Err: err}
}

func (c *Container) fail(k key, err error) error {
	return &ResolveError{Path: append(c.path(), k.String()), Err: err}
}

func (c *Container) path() []string {
	p := make([]string, 0, len(c.stack)+1)
	for _, s := range c.stack {
		p = append(p, s.String())
	}
	return p
}
