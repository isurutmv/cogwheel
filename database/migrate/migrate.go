// Package migrate runs schema migrations: Go types with Up and Down methods,
// compiled into the application binary.
//
//	type CreatePostsTable struct{}
//
//	func (CreatePostsTable) Up(s *schema.Builder) error {
//		return s.Create("posts", func(t *schema.Blueprint) {
//			t.ID()
//			t.String("title")
//			t.Timestamps()
//		})
//	}
//
//	func (CreatePostsTable) Down(s *schema.Builder) error { return s.DropIfExists("posts") }
//
// Migrations are listed with names that sort in the order they run:
//
//	var All = []migrate.Entry{
//		{Name: "2025_01_15_093000_create_posts_table", Migration: CreatePostsTable{}},
//	}
//
// The migrator records what ran in a "migrations" table, runs each migration in
// a transaction where the database supports transactional DDL (PostgreSQL and
// SQLite), and takes a lock so two deploys can't migrate at once.
package migrate

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"sort"
	"time"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/schema"
)

// Migration changes the schema. Down reverses Up.
type Migration interface {
	Up(s *schema.Builder) error
	Down(s *schema.Builder) error
}

// Transactional is implemented by migrations that must not run in a
// transaction (return false), such as PostgreSQL's CREATE INDEX CONCURRENTLY.
type Transactional interface {
	Transactional() bool
}

// Entry is a named migration.
type Entry struct {
	Name      string
	Migration Migration
}

// Event reports one migration that ran (or would run, in pretend mode).
type Event struct {
	Name      string
	Direction string // "up" or "down"
	Duration  time.Duration
	SQL       []string // pretend mode only
}

// Status describes one migration for migrate:status.
type Status struct {
	Name    string
	Ran     bool
	Batch   int
	Missing bool // recorded as run but no longer in the code
}

// Migrator runs migrations on one connection.
type Migrator struct {
	db      *database.DB
	entries []Entry
	table   string
	onEvent func(Event)
	err     error
}

// Option configures a Migrator.
type Option func(*Migrator)

// WithTable changes the name of the table that records migrations.
func WithTable(name string) Option { return func(m *Migrator) { m.table = name } }

// OnEvent registers a callback for each migration run.
func OnEvent(fn func(Event)) Option { return func(m *Migrator) { m.onEvent = fn } }

// New creates a migrator. Entries are sorted by name.
func New(db *database.DB, entries []Entry, opts ...Option) *Migrator {
	m := &Migrator{db: db, entries: slices.Clone(entries), table: "migrations"}
	for _, o := range opts {
		o(m)
	}
	sort.SliceStable(m.entries, func(i, j int) bool { return m.entries[i].Name < m.entries[j].Name })
	seen := map[string]bool{}
	for _, e := range m.entries {
		switch {
		case e.Name == "":
			m.err = errors.New("migrate: a migration has no name")
		case e.Migration == nil:
			m.err = fmt.Errorf("migrate: migration %s is nil", e.Name)
		case seen[e.Name]:
			m.err = fmt.Errorf("migrate: duplicate migration name %s", e.Name)
		}
		seen[e.Name] = true
	}
	return m
}

func (m *Migrator) emit(ev Event) {
	if m.onEvent != nil {
		m.onEvent(ev)
	}
}

func (m *Migrator) entry(name string) (Entry, bool) {
	for _, e := range m.entries {
		if e.Name == name {
			return e, true
		}
	}
	return Entry{}, false
}

// record is a row of the migrations table.
type record struct {
	ID        int64
	Migration string
	Batch     int
}

func (m *Migrator) repoExists(ctx context.Context) (bool, error) {
	return schema.New(ctx, m.db).HasTable(m.table)
}

func (m *Migrator) ensureRepo(ctx context.Context) error {
	ok, err := m.repoExists(ctx)
	if err != nil || ok {
		return err
	}
	return schema.New(ctx, m.db).Create(m.table, func(t *schema.Blueprint) {
		t.Increments("id")
		t.String("migration")
		t.Integer("batch")
	})
}

func (m *Migrator) records(ctx context.Context) ([]record, error) {
	ok, err := m.repoExists(ctx)
	if err != nil || !ok {
		return nil, err
	}
	var rows []record
	err = m.db.Table(m.table).UseWriter().OrderBy("batch").OrderBy("id").Scan(ctx, &rows)
	return rows, err
}

// Pending returns the names of migrations that haven't run.
func (m *Migrator) Pending(ctx context.Context) ([]string, error) {
	if m.err != nil {
		return nil, m.err
	}
	recs, err := m.records(ctx)
	if err != nil {
		return nil, err
	}
	ran := map[string]bool{}
	for _, r := range recs {
		ran[r.Migration] = true
	}
	var out []string
	for _, e := range m.entries {
		if !ran[e.Name] {
			out = append(out, e.Name)
		}
	}
	return out, nil
}

// Status lists every migration and whether it ran.
func (m *Migrator) Status(ctx context.Context) ([]Status, error) {
	if m.err != nil {
		return nil, m.err
	}
	recs, err := m.records(ctx)
	if err != nil {
		return nil, err
	}
	batch := map[string]int{}
	for _, r := range recs {
		batch[r.Migration] = r.Batch
	}
	var out []Status
	for _, e := range m.entries {
		b, ran := batch[e.Name]
		out = append(out, Status{Name: e.Name, Ran: ran, Batch: b})
		delete(batch, e.Name)
	}
	for _, r := range recs {
		if _, missing := batch[r.Migration]; missing {
			out = append(out, Status{Name: r.Migration, Ran: true, Batch: r.Batch, Missing: true})
		}
	}
	return out, nil
}

// RunOptions configures Run.
type RunOptions struct {
	Step    bool // give each migration its own batch, so rollback undoes one at a time
	Pretend bool // print the SQL instead of running it
}

// Run runs pending migrations and returns their names.
func (m *Migrator) Run(ctx context.Context, opts RunOptions) ([]string, error) {
	if m.err != nil {
		return nil, m.err
	}
	var ran []string
	err := m.withLock(ctx, func() error {
		var err error
		ran, err = m.run(ctx, opts)
		return err
	})
	return ran, err
}

func (m *Migrator) run(ctx context.Context, opts RunOptions) ([]string, error) {
	if !opts.Pretend {
		if err := m.ensureRepo(ctx); err != nil {
			return nil, err
		}
	}
	pending, err := m.Pending(ctx)
	if err != nil || len(pending) == 0 {
		return nil, err
	}
	recs, err := m.records(ctx)
	if err != nil {
		return nil, err
	}
	batch := 1
	if len(recs) > 0 {
		batch = recs[len(recs)-1].Batch + 1
	}
	var ran []string
	for _, name := range pending {
		e, _ := m.entry(name)
		if err := m.apply(ctx, e, "up", batch, opts.Pretend); err != nil {
			return ran, err
		}
		ran = append(ran, name)
		if opts.Step {
			batch++
		}
	}
	return ran, nil
}

func (m *Migrator) transactional(e Entry) bool {
	if m.db.Driver() == database.MySQL { // MySQL commits DDL implicitly
		return false
	}
	if t, ok := e.Migration.(Transactional); ok {
		return t.Transactional()
	}
	return true
}

// apply runs one migration in direction "up" or "down" and updates the record.
func (m *Migrator) apply(ctx context.Context, e Entry, dir string, batch int, pretend bool) error {
	start := time.Now()
	if pretend {
		s := schema.New(ctx, m.db).Pretend()
		var err error
		if dir == "up" {
			err = e.Migration.Up(s)
		} else {
			err = e.Migration.Down(s)
		}
		if err != nil {
			return fmt.Errorf("migrate: %s (%s): %w", e.Name, dir, err)
		}
		m.emit(Event{Name: e.Name, Direction: dir, SQL: s.Statements()})
		return nil
	}
	work := func(ctx context.Context) error {
		s := schema.New(ctx, m.db)
		if dir == "up" {
			if err := e.Migration.Up(s); err != nil {
				return err
			}
			return m.db.Table(m.table).Insert(ctx, database.Map{"migration": e.Name, "batch": batch})
		}
		if err := e.Migration.Down(s); err != nil {
			return err
		}
		_, err := m.db.Table(m.table).Where("migration", e.Name).Delete(ctx)
		return err
	}
	var err error
	if m.transactional(e) {
		err = m.db.Transaction(ctx, work)
	} else {
		err = work(ctx)
	}
	if err != nil {
		return fmt.Errorf("migrate: %s (%s): %w", e.Name, dir, err)
	}
	m.emit(Event{Name: e.Name, Direction: dir, Duration: time.Since(start)})
	return nil
}

// RollbackOptions configures Rollback.
type RollbackOptions struct {
	Steps   int  // roll back this many migrations instead of the last batch
	Batch   int  // roll back a specific batch
	Pretend bool // print the SQL instead of running it
}

// Rollback reverses the last batch of migrations (or Steps migrations, or a
// given Batch) and returns their names.
func (m *Migrator) Rollback(ctx context.Context, opts RollbackOptions) ([]string, error) {
	if m.err != nil {
		return nil, m.err
	}
	var done []string
	err := m.withLock(ctx, func() error {
		recs, err := m.records(ctx)
		if err != nil || len(recs) == 0 {
			return err
		}
		var target []record
		switch {
		case opts.Steps > 0:
			for i := len(recs) - 1; i >= 0 && len(target) < opts.Steps; i-- {
				target = append(target, recs[i])
			}
		default:
			batch := opts.Batch
			if batch == 0 {
				batch = recs[len(recs)-1].Batch
			}
			for i := len(recs) - 1; i >= 0; i-- {
				if recs[i].Batch == batch {
					target = append(target, recs[i])
				}
			}
		}
		done, err = m.rollback(ctx, target, opts.Pretend)
		return err
	})
	return done, err
}

func (m *Migrator) rollback(ctx context.Context, target []record, pretend bool) ([]string, error) {
	var done []string
	for _, r := range target {
		e, ok := m.entry(r.Migration)
		if !ok {
			return done, fmt.Errorf("migrate: migration %s ran but is not in the code; restore it to roll back", r.Migration)
		}
		if err := m.apply(ctx, e, "down", r.Batch, pretend); err != nil {
			return done, err
		}
		done = append(done, r.Migration)
	}
	return done, nil
}

// Reset rolls back every migration.
func (m *Migrator) Reset(ctx context.Context, pretend bool) ([]string, error) {
	if m.err != nil {
		return nil, m.err
	}
	var done []string
	err := m.withLock(ctx, func() error {
		recs, err := m.records(ctx)
		if err != nil {
			return err
		}
		slices.Reverse(recs)
		done, err = m.rollback(ctx, recs, pretend)
		return err
	})
	return done, err
}

// Refresh rolls back every migration and runs them all again.
func (m *Migrator) Refresh(ctx context.Context) ([]string, error) {
	if _, err := m.Reset(ctx, false); err != nil {
		return nil, err
	}
	return m.Run(ctx, RunOptions{})
}

// Fresh drops every table (not only those created by migrations) and runs all
// migrations.
func (m *Migrator) Fresh(ctx context.Context) ([]string, error) {
	if m.err != nil {
		return nil, m.err
	}
	var ran []string
	err := m.withLock(ctx, func() error {
		if err := schema.New(ctx, m.db).DropAllTables(); err != nil {
			return err
		}
		var err error
		ran, err = m.run(ctx, RunOptions{})
		return err
	})
	return ran, err
}

// withLock holds a database-wide lock while fn runs, so concurrent deploys
// don't run the same migrations twice. SQLite serializes writers itself.
func (m *Migrator) withLock(ctx context.Context, fn func() error) error {
	driver := m.db.Driver()
	if driver == database.SQLite {
		return fn()
	}
	conn, err := m.db.SQL().Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	h := fnv.New64a()
	h.Write([]byte("cogwheel:migrate:" + m.table))
	key := int64(h.Sum64() >> 1)
	name := fmt.Sprintf("cogwheel_migrate_%x", h.Sum64())

	lockCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if driver == database.Postgres {
		if _, err := conn.ExecContext(lockCtx, "select pg_advisory_lock($1)", key); err != nil {
			return fmt.Errorf("migrate: waiting for the migration lock: %w", err)
		}
		defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), "select pg_advisory_unlock($1)", key) }()
		return fn()
	}
	var got int
	if err := conn.QueryRowContext(lockCtx, "select get_lock(?, 120)", name).Scan(&got); err != nil || got != 1 {
		if err == nil {
			err = errors.New("timed out")
		}
		return fmt.Errorf("migrate: waiting for the migration lock: %w", err)
	}
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), "select release_lock(?)", name) }()
	return fn()
}
