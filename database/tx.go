package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type ctxKey struct{ db *DB }

// connState is what a context carries for a DB: a transaction or a pinned
// connection.
type connState struct {
	q     queryer
	tx    *sql.Tx
	conn  *sql.Conn
	depth int // savepoint nesting
}

func (db *DB) state(ctx context.Context) *connState {
	if ctx == nil {
		return nil
	}
	st, _ := ctx.Value(ctxKey{db}).(*connState)
	return st
}

// InTransaction reports whether ctx carries a transaction on db.
func (db *DB) InTransaction(ctx context.Context) bool {
	st := db.state(ctx)
	return st != nil && st.tx != nil
}

// Transaction runs fn in a transaction. Use the context passed to fn for every
// query that should be part of it, including ORM calls. The transaction commits
// when fn returns nil and rolls back when it returns an error or panics.
//
// Calling Transaction with a context that already carries a transaction creates
// a savepoint, so helpers can use transactions without knowing their caller.
func (db *DB) Transaction(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if st := db.state(ctx); st != nil && st.tx != nil {
		return db.savepoint(ctx, st, fn)
	}
	tx, txCtx, err := db.begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	if err := fn(txCtx); err != nil {
		if rb := tx.Rollback(); rb != nil && !errors.Is(rb, sql.ErrTxDone) {
			return errors.Join(err, fmt.Errorf("database: rollback: %w", rb))
		}
		return err
	}
	return tx.Commit()
}

func (db *DB) begin(ctx context.Context) (*sql.Tx, context.Context, error) {
	var (
		tx  *sql.Tx
		err error
	)
	if st := db.state(ctx); st != nil && st.conn != nil {
		tx, err = st.conn.BeginTx(ctx, nil)
	} else {
		tx, err = db.writer.BeginTx(ctx, nil)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("database: begin transaction: %w", err)
	}
	return tx, context.WithValue(ctx, ctxKey{db}, &connState{q: tx, tx: tx}), nil
}

func (db *DB) savepoint(ctx context.Context, st *connState, fn func(ctx context.Context) error) (err error) {
	st.depth++
	name := fmt.Sprintf("cogwheel_sp_%d", st.depth)
	defer func() { st.depth-- }()
	if _, err := db.exec(ctx, "SAVEPOINT "+name, nil); err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_, _ = db.exec(ctx, "ROLLBACK TO SAVEPOINT "+name, nil)
			panic(p)
		}
	}()
	if err := fn(ctx); err != nil {
		if _, rb := db.exec(ctx, "ROLLBACK TO SAVEPOINT "+name, nil); rb != nil {
			return errors.Join(err, rb)
		}
		return err
	}
	_, err = db.exec(ctx, "RELEASE SAVEPOINT "+name, nil)
	return err
}

// Tx is a transaction started with Begin. Run queries with Context().
type Tx struct {
	tx  *sql.Tx
	ctx context.Context
}

// Begin starts a transaction you commit or roll back yourself. Prefer
// Transaction, which can't leak an open transaction.
func (db *DB) Begin(ctx context.Context) (*Tx, error) {
	tx, txCtx, err := db.begin(ctx)
	if err != nil {
		return nil, err
	}
	return &Tx{tx: tx, ctx: txCtx}, nil
}

// Context returns a context whose queries run in the transaction.
func (t *Tx) Context() context.Context { return t.ctx }

// Commit commits the transaction.
func (t *Tx) Commit() error { return t.tx.Commit() }

// Rollback rolls the transaction back. It is safe to call after Commit.
func (t *Tx) Rollback() error {
	if err := t.tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return err
	}
	return nil
}

// WithConn runs fn with one connection pinned in its context. Session settings
// (SET ..., PRAGMA ...) made through that context then apply to every query fn
// makes.
func (db *DB) WithConn(ctx context.Context, fn func(ctx context.Context) error) error {
	if st := db.state(ctx); st != nil {
		return fn(ctx) // already pinned (or in a transaction)
	}
	conn, err := db.writer.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return fn(context.WithValue(ctx, ctxKey{db}, &connState{q: conn, conn: conn}))
}

type pretendKey struct{}

// Pretend returns a context in which statements that change data are passed to
// record instead of running. Reads still run. `migrate --pretend` uses it so a
// migration's data changes are printed along with its schema changes.
func Pretend(ctx context.Context, record func(query string, args []any)) context.Context {
	return context.WithValue(ctx, pretendKey{}, record)
}

func pretending(ctx context.Context) func(string, []any) {
	if ctx == nil {
		return nil
	}
	rec, _ := ctx.Value(pretendKey{}).(func(string, []any))
	return rec
}

type pretendResult struct{}

func (pretendResult) LastInsertId() (int64, error) { return 0, nil }
func (pretendResult) RowsAffected() (int64, error) { return 0, nil }
