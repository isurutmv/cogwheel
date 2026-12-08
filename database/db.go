package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
)

// DB is one configured database connection: a pool for the primary and, when
// configured, pools for read replicas. It is safe for concurrent use.
type DB struct {
	name    string
	g       *Grammar
	writer  *sql.DB
	readers []*sql.DB
	rr      atomic.Uint64
	hooks   atomic.Pointer[[]func(QueryEvent)]
	logger  *slog.Logger
	logAll  bool
	slow    time.Duration
}

// QueryEvent describes a query that ran. Listen to receive them.
type QueryEvent struct {
	// Ctx is the context the query ran with: the request or job it belongs to.
	Ctx        context.Context
	Connection string
	SQL        string
	Args       []any
	Duration   time.Duration
	Err        error
}

// Open opens a single connection without a Manager.
func Open(conn Connection, opts ...Option) (*DB, error) {
	o := options{name: "default"}
	for _, fn := range opts {
		fn(&o)
	}
	return open(conn, o)
}

func open(conn Connection, o options) (*DB, error) {
	g, err := GrammarFor(conn.Driver)
	if err != nil {
		return nil, err
	}
	driverName, err := conn.sqlDriverName(g.driver)
	if err != nil {
		return nil, err
	}
	dsn, err := conn.dsn(g.driver, "", o.basePath)
	if err != nil {
		return nil, err
	}
	w, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("database: open %s: %w", o.name, err)
	}
	conn.configure(w, g.driver)
	db := &DB{name: o.name, g: g, writer: w, logger: o.logger, logAll: o.log, slow: time.Duration(o.slow)}
	var readDSNs []string
	for _, h := range conn.ReadHosts {
		d, err := conn.dsn(g.driver, h, o.basePath)
		if err != nil {
			w.Close()
			return nil, err
		}
		readDSNs = append(readDSNs, d)
	}
	readDSNs = append(readDSNs, conn.ReadURLs...)
	for _, d := range readDSNs {
		r, err := sql.Open(driverName, d)
		if err != nil {
			db.Close()
			return nil, fmt.Errorf("database: open %s replica: %w", o.name, err)
		}
		conn.configure(r, g.driver)
		db.readers = append(db.readers, r)
	}
	return db, nil
}

// Wrap adapts an existing *sql.DB. driver is "sqlite", "postgres" or "mysql".
func Wrap(driver string, sqlDB *sql.DB) (*DB, error) {
	g, err := GrammarFor(driver)
	if err != nil {
		return nil, err
	}
	return &DB{name: "default", g: g, writer: sqlDB}, nil
}

// Name returns the connection name.
func (db *DB) Name() string { return db.name }

// Driver returns "sqlite", "postgres" or "mysql".
func (db *DB) Driver() string { return db.g.driver }

// Grammar returns the connection's SQL grammar.
func (db *DB) Grammar() *Grammar { return db.g }

// SQL returns the primary *sql.DB pool.
func (db *DB) SQL() *sql.DB { return db.writer }

// Ping checks that the primary is reachable.
func (db *DB) Ping(ctx context.Context) error { return db.writer.PingContext(ctx) }

// Close closes the primary and replica pools.
func (db *DB) Close() error {
	errs := []error{db.writer.Close()}
	for _, r := range db.readers {
		errs = append(errs, r.Close())
	}
	return errors.Join(errs...)
}

// Listen registers fn to receive an event after every query on this connection.
// Register listeners at startup; fn must be fast and safe for concurrent use.
func (db *DB) Listen(fn func(QueryEvent)) {
	for {
		old := db.hooks.Load()
		var next []func(QueryEvent)
		if old != nil {
			next = append(next, *old...)
		}
		next = append(next, fn)
		if db.hooks.CompareAndSwap(old, &next) {
			return
		}
	}
}

// queryer is satisfied by *sql.DB, *sql.Tx and *sql.Conn.
type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// pick returns the transaction or pinned connection carried by ctx, a replica for
// reads, or the primary.
func (db *DB) pick(ctx context.Context, write bool) queryer {
	if st := db.state(ctx); st != nil {
		return st.q
	}
	if !write && len(db.readers) > 0 {
		return db.readers[db.rr.Add(1)%uint64(len(db.readers))]
	}
	return db.writer
}

func (db *DB) observe(ctx context.Context, query string, args []any, start time.Time, err error) {
	hooks := db.hooks.Load()
	if hooks == nil && db.logger == nil {
		return
	}
	d := time.Since(start)
	if hooks != nil {
		ev := QueryEvent{Ctx: ctx, Connection: db.name, SQL: query, Args: args, Duration: d, Err: err}
		for _, h := range *hooks {
			h(ev)
		}
	}
	if db.logger == nil {
		return
	}
	if db.slow > 0 && d >= db.slow {
		db.logger.LogAttrs(ctx, slog.LevelWarn, "slow query",
			slog.String("sql", query), slog.Duration("duration", d), slog.String("connection", db.name))
	} else if db.logAll && db.logger.Enabled(ctx, slog.LevelDebug) {
		db.logger.LogAttrs(ctx, slog.LevelDebug, "query",
			slog.String("sql", query), slog.Any("bindings", args), slog.Duration("duration", d), slog.String("connection", db.name))
	}
}

// exec, query and queryRow run SQL that is already rebound.
func (db *DB) exec(ctx context.Context, query string, args []any) (sql.Result, error) {
	if rec := pretending(ctx); rec != nil {
		rec(query, args)
		return pretendResult{}, nil
	}
	start := time.Now()
	res, err := db.pick(ctx, true).ExecContext(ctx, query, args...)
	db.observe(ctx, query, args, start, err)
	return res, err
}

func (db *DB) query(ctx context.Context, write bool, query string, args []any) (*sql.Rows, error) {
	start := time.Now()
	rows, err := db.pick(ctx, write).QueryContext(ctx, query, args...)
	db.observe(ctx, query, args, start, err)
	return rows, err
}

func (db *DB) queryRow(ctx context.Context, write bool, query string, args []any) *sql.Row {
	start := time.Now()
	row := db.pick(ctx, write).QueryRowContext(ctx, query, args...)
	db.observe(ctx, query, args, start, row.Err())
	return row
}

// Exec runs a statement on the primary (or the transaction in ctx). Write `?`
// placeholders on every driver.
func (db *DB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return db.exec(ctx, db.g.Rebind(query), args)
}

// Query runs a query and returns its rows; the caller must close them. Reads go to
// a replica when one is configured and ctx carries no transaction.
func (db *DB) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return db.query(ctx, false, db.g.Rebind(query), args)
}

// QueryRow runs a query that returns at most one row.
func (db *DB) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return db.queryRow(ctx, false, db.g.Rebind(query), args)
}

// Select runs a query and returns its rows as maps.
func (db *DB) Select(ctx context.Context, query string, args ...any) ([]Map, error) {
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanMaps(rows)
}

// Scan runs a query and scans the result into dest: a pointer to a struct (first
// row), a slice of structs or struct pointers, a slice of scalars (first column),
// or a scalar (first column of the first row). Struct fields map to columns by
// their `db` tag or their snake_case name. One-row destinations return
// ErrNotFound when there are no rows.
func (db *DB) Scan(ctx context.Context, dest any, query string, args ...any) error {
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	return scanInto(rows, dest)
}

// CountMatching counts rows of table whose column equals value, skipping rows
// whose ignoreColumn equals ignoreValue when ignoreColumn is set. It makes *DB a
// validation.PresenceVerifier, for the unique and exists rules.
func (db *DB) CountMatching(ctx context.Context, table, column string, value any, ignoreColumn string, ignoreValue any) (int64, error) {
	q := db.Table(table).Where(column, value)
	if ignoreColumn != "" {
		q.Where(ignoreColumn, "<>", ignoreValue)
	}
	return q.Count(ctx)
}
