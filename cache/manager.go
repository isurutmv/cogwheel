package cache

import (
	"fmt"
	"sync"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/redis"
)

// StoreConfig configures one named store.
type StoreConfig struct {
	// Driver is "memory", "file", "database", "redis" or "null".
	Driver string
	// Path is the file driver's directory.
	Path string
	// Table is the database driver's table (default "cache"); Connection names
	// the database or Redis connection ("" for the default).
	Table      string
	Connection string
}

// Config lists the stores.
type Config struct {
	Default string // the store Store("") returns
	Prefix  string // prepended to every key, so apps can share a store
	Stores  map[string]StoreConfig
}

// Manager builds named repositories on first use.
type Manager struct {
	cfg   Config
	db    func(name string) (*database.DB, error)
	redis func(name string) (*redis.Client, error)

	mu    sync.Mutex
	repos map[string]*Repository
}

// Option configures a Manager.
type Option func(*Manager)

// WithDatabase supplies connections for the database driver.
func WithDatabase(fn func(name string) (*database.DB, error)) Option {
	return func(m *Manager) { m.db = fn }
}

// WithRedis supplies connections for the redis driver.
func WithRedis(fn func(name string) (*redis.Client, error)) Option {
	return func(m *Manager) { m.redis = fn }
}

// NewManager returns a manager for cfg.
func NewManager(cfg Config, opts ...Option) *Manager {
	m := &Manager{cfg: cfg, repos: map[string]*Repository{}}
	for _, o := range opts {
		o(m)
	}
	return m
}

// Store returns the named repository ("" for the default store).
func (m *Manager) Store(name string) (*Repository, error) {
	if name == "" {
		name = m.cfg.Default
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.repos[name]; ok {
		return r, nil
	}
	sc, ok := m.cfg.Stores[name]
	if !ok {
		return nil, fmt.Errorf("cache: no store named %q", name)
	}
	var store Store
	switch sc.Driver {
	case "memory", "array":
		store = NewMemoryStore()
	case "null":
		store = NullStore{}
	case "file":
		path := sc.Path
		if path == "" {
			path = "storage/framework/cache/data"
		}
		store = NewFileStore(path)
	case "database":
		if m.db == nil {
			return nil, fmt.Errorf("cache: store %q uses the database driver; pass cache.WithDatabase", name)
		}
		conn := sc.Connection
		store = NewDatabaseStore(func() (*database.DB, error) { return m.db(conn) }, sc.Table)
	case "redis":
		if m.redis == nil {
			return nil, fmt.Errorf("cache: store %q uses the redis driver; pass cache.WithRedis", name)
		}
		conn := sc.Connection
		store = NewRedisStore(func() (*redis.Client, error) { return m.redis(conn) }, m.cfg.Prefix)
	default:
		return nil, fmt.Errorf("cache: store %q has unknown driver %q (use memory, file, database, redis or null)", name, sc.Driver)
	}
	r := New(store, m.cfg.Prefix)
	m.repos[name] = r
	return r, nil
}

// MustStore is Store that panics on a configuration error.
func (m *Manager) MustStore(name string) *Repository {
	r, err := m.Store(name)
	if err != nil {
		panic(err)
	}
	return r
}

// Names returns the configured store names.
func (m *Manager) Names() []string {
	names := make([]string, 0, len(m.cfg.Stores))
	for n := range m.cfg.Stores {
		names = append(names, n)
	}
	return names
}
