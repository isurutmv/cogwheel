package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
)

// Manager opens the configured connections on first use and keeps them for the
// life of the application. It is safe for concurrent use.
type Manager struct {
	cfg      Config
	logger   *slog.Logger
	basePath string

	mu    sync.Mutex
	conns map[string]*DB
	hooks []func(QueryEvent)
}

// Option configures a Manager or a connection opened with Open.
type Option func(*options)

type options struct {
	logger   *slog.Logger
	basePath string
	name     string
	log      bool
	slow     int64
}

// WithLogger sets the logger used for query logging (LogQueries, slow queries).
func WithLogger(l *slog.Logger) Option { return func(o *options) { o.logger = l } }

// WithBasePath resolves relative SQLite file paths against dir.
func WithBasePath(dir string) Option { return func(o *options) { o.basePath = dir } }

// NewManager creates a manager. Connections are opened lazily.
func NewManager(cfg Config, opts ...Option) *Manager {
	o := options{}
	for _, fn := range opts {
		fn(&o)
	}
	return &Manager{cfg: cfg, logger: o.logger, basePath: o.basePath, conns: map[string]*DB{}}
}

// Config returns the manager's configuration.
func (m *Manager) Config() Config { return m.cfg }

// Names returns the configured connection names, sorted.
func (m *Manager) Names() []string {
	names := make([]string, 0, len(m.cfg.Connections))
	for n := range m.cfg.Connections {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// DefaultName returns the name of the default connection.
func (m *Manager) DefaultName() string { return m.cfg.Default }

// Connection returns the named connection ("" for the default), opening it on
// first use.
func (m *Manager) Connection(name string) (*DB, error) {
	if name == "" {
		name = m.cfg.Default
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if db, ok := m.conns[name]; ok {
		return db, nil
	}
	conn, ok := m.cfg.Connections[name]
	if !ok {
		if name == "" {
			return nil, errors.New("database: no default connection configured")
		}
		return nil, fmt.Errorf("database: connection %q is not configured", name)
	}
	db, err := open(conn, options{
		logger:   m.logger,
		basePath: m.basePath,
		name:     name,
		log:      m.cfg.LogQueries,
		slow:     int64(m.cfg.SlowQueryThreshold),
	})
	if err != nil {
		return nil, err
	}
	for _, h := range m.hooks {
		db.Listen(h)
	}
	m.conns[name] = db
	return db, nil
}

// Listen registers fn for query events on every connection, current and future.
func (m *Manager) Listen(fn func(QueryEvent)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hooks = append(m.hooks, fn)
	for _, db := range m.conns {
		db.Listen(fn)
	}
}

// Close closes every open connection.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var errs []error
	for name, db := range m.conns {
		errs = append(errs, db.Close())
		delete(m.conns, name)
	}
	return errors.Join(errs...)
}

// CountMatching is DB.CountMatching on the default connection, so the manager can
// be the validation package's PresenceVerifier.
func (m *Manager) CountMatching(ctx context.Context, table, column string, value any, ignoreColumn string, ignoreValue any) (int64, error) {
	db, err := m.Connection("")
	if err != nil {
		return 0, err
	}
	return db.CountMatching(ctx, table, column, value, ignoreColumn, ignoreValue)
}
