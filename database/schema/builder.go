package schema

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/isurutmv/cogwheel/database"
)

// Builder runs schema changes on a connection. Migrations receive one; create
// your own with New.
type Builder struct {
	db      *database.DB
	ctx     context.Context
	pretend bool
	log     *[]string
}

// New returns a schema builder for db. Statements run with ctx, so a context
// carrying a transaction makes them part of it.
func New(ctx context.Context, db *database.DB) *Builder {
	return &Builder{db: db, ctx: ctx, log: new([]string)}
}

// Pretend returns a builder that records statements instead of running them.
// Data changes made with its Context() are recorded too.
func (s *Builder) Pretend() *Builder {
	c := *s
	c.pretend = true
	log := new([]string)
	c.log = log
	c.ctx = database.Pretend(s.ctx, func(query string, args []any) {
		if len(args) > 0 {
			query += " " + fmt.Sprint(args)
		}
		*log = append(*log, query)
	})
	return &c
}

// Statements returns the statements recorded in pretend mode.
func (s *Builder) Statements() []string { return slices.Clone(*s.log) }

// DB returns the connection.
func (s *Builder) DB() *database.DB { return s.db }

// Context returns the context statements run with. Use it for data changes inside
// a migration so they share the migration's transaction:
//
//	s.DB().Table("users").Where("role", nil).Update(s.Context(), database.Map{"role": "member"})
func (s *Builder) Context() context.Context { return s.ctx }

// Driver returns "sqlite", "postgres" or "mysql".
func (s *Builder) Driver() string { return s.db.Driver() }

// Exec runs a raw statement (or records it in pretend mode).
func (s *Builder) Exec(query string, args ...any) error {
	_, err := s.db.Exec(s.ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%w\n  in: %s", err, query)
	}
	return nil
}

func (s *Builder) run(stmts []string) error {
	for _, st := range stmts {
		if err := s.Exec(st); err != nil {
			return err
		}
	}
	return nil
}

func (s *Builder) compile(bp *Blueprint) ([]string, error) {
	d := &ddl{g: s.db.Grammar(), driver: s.db.Driver(), bp: bp}
	if bp.create {
		return d.createStatements()
	}
	return d.alterStatements()
}

// Create creates a table.
func (s *Builder) Create(table string, fn func(t *Blueprint)) error {
	bp := &Blueprint{table: table, create: true}
	fn(bp)
	stmts, err := s.compile(bp)
	if err != nil {
		return err
	}
	return s.run(stmts)
}

// Table changes an existing table: add, change, rename or drop columns, indexes
// and foreign keys.
func (s *Builder) Table(table string, fn func(t *Blueprint)) error {
	bp := &Blueprint{table: table}
	fn(bp)
	stmts, err := s.compile(bp)
	if err != nil {
		return err
	}
	return s.run(stmts)
}

// Drop drops a table.
func (s *Builder) Drop(table string) error {
	return s.Exec("drop table " + s.db.Grammar().Quote(table))
}

// DropIfExists drops a table if it exists.
func (s *Builder) DropIfExists(table string) error {
	return s.Exec("drop table if exists " + s.db.Grammar().Quote(table))
}

// Rename renames a table.
func (s *Builder) Rename(from, to string) error {
	g := s.db.Grammar()
	if s.db.Driver() == database.MySQL {
		return s.Exec("rename table " + g.Quote(from) + " to " + g.Quote(to))
	}
	return s.Exec("alter table " + g.Quote(from) + " rename to " + g.Quote(to))
}

// HasTable reports whether a table exists.
func (s *Builder) HasTable(table string) (bool, error) {
	var query string
	switch s.db.Driver() {
	case database.Postgres:
		query = "select count(*) from information_schema.tables where table_schema = current_schema() and table_name = ?"
	case database.MySQL:
		query = "select count(*) from information_schema.tables where table_schema = database() and table_name = ?"
	default:
		query = "select count(*) from sqlite_master where type = 'table' and name = ?"
	}
	var n int
	err := s.db.QueryRow(s.ctx, query, table).Scan(&n)
	return n > 0, err
}

// Tables returns the names of all tables, sorted.
func (s *Builder) Tables() ([]string, error) {
	var query string
	switch s.db.Driver() {
	case database.Postgres:
		query = "select table_name from information_schema.tables where table_schema = current_schema() and table_type = 'BASE TABLE' order by table_name"
	case database.MySQL:
		query = "select table_name from information_schema.tables where table_schema = database() and table_type = 'BASE TABLE' order by table_name"
	default:
		query = "select name from sqlite_master where type = 'table' and name not like 'sqlite_%' order by name"
	}
	var names []string
	err := s.db.Scan(s.ctx, &names, query)
	return names, err
}

// Columns returns a table's column names in order.
func (s *Builder) Columns(table string) ([]string, error) {
	var query string
	switch s.db.Driver() {
	case database.Postgres:
		query = "select column_name from information_schema.columns where table_schema = current_schema() and table_name = ? order by ordinal_position"
	case database.MySQL:
		query = "select column_name from information_schema.columns where table_schema = database() and table_name = ? order by ordinal_position"
	default:
		query = "select name from pragma_table_info(?) order by cid"
	}
	var names []string
	err := s.db.Scan(s.ctx, &names, query, table)
	return names, err
}

// HasColumn reports whether a table has a column.
func (s *Builder) HasColumn(table, column string) (bool, error) {
	return s.HasColumns(table, column)
}

// HasColumns reports whether a table has all of the columns.
func (s *Builder) HasColumns(table string, columns ...string) (bool, error) {
	have, err := s.Columns(table)
	if err != nil {
		return false, err
	}
	for _, c := range columns {
		if !slices.ContainsFunc(have, func(h string) bool { return strings.EqualFold(h, c) }) {
			return false, nil
		}
	}
	return true, nil
}

// WithoutForeignKeyConstraints runs fn with foreign key checks disabled on one
// pinned connection (MySQL and SQLite; on PostgreSQL constraints are deferred,
// which only affects DEFERRABLE constraints). On SQLite this has no effect
// inside a transaction.
func (s *Builder) WithoutForeignKeyConstraints(fn func(s *Builder) error) error {
	if s.pretend {
		return fn(s)
	}
	return s.db.WithConn(s.ctx, func(ctx context.Context) error {
		pinned := *s
		pinned.ctx = ctx
		var off, on string
		switch s.db.Driver() {
		case database.MySQL:
			off, on = "set foreign_key_checks = 0", "set foreign_key_checks = 1"
		case database.SQLite:
			off, on = "pragma foreign_keys = off", "pragma foreign_keys = on"
		default:
			off = "set constraints all deferred"
		}
		if err := pinned.Exec(off); err != nil {
			return err
		}
		err := fn(&pinned)
		if on != "" {
			if e := pinned.Exec(on); err == nil {
				err = e
			}
		}
		return err
	})
}

// DropAllTables drops every table in the database. Used by migrate:fresh.
func (s *Builder) DropAllTables() error {
	tables, err := s.Tables()
	if err != nil || len(tables) == 0 {
		return err
	}
	g := s.db.Grammar()
	if s.db.Driver() == database.Postgres {
		quoted := make([]string, len(tables))
		for i, t := range tables {
			quoted[i] = g.Quote(t)
		}
		return s.Exec("drop table if exists " + strings.Join(quoted, ", ") + " cascade")
	}
	return s.WithoutForeignKeyConstraints(func(s *Builder) error {
		for _, t := range tables {
			if err := s.Exec("drop table if exists " + g.Quote(t)); err != nil {
				return err
			}
		}
		return nil
	})
}
