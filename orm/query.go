package orm

import (
	"context"
	"errors"
	"iter"

	"github.com/isurutmv/cogwheel/database"
)

// Query is a typed query for model T. Methods chain; it is not safe for
// concurrent use.
type Query[T any] struct {
	t        *Table[T]
	db       *database.DB
	b        *database.Builder
	err      error
	eager    []Eager[T]
	trashed  int8 // 0: exclude soft-deleted rows, 1: include them, 2: only them
	noScopes bool
	orders   []database.Order
}

func (t *Table[T]) newQuery(db *database.DB, err error) *Query[T] {
	q := &Query[T]{t: t, db: db, err: err}
	if db != nil {
		q.b = db.Table(t.s.Table)
	} else {
		q.b = database.From(t.s.Table)
	}
	q.b.Select(t.s.Table + ".*")
	return q
}

// Clone returns an independent copy.
func (q *Query[T]) Clone() *Query[T] {
	c := *q
	c.b = q.b.Clone()
	c.eager = append([]Eager[T](nil), q.eager...)
	c.orders = append([]database.Order(nil), q.orders...)
	return &c
}

// Where adds conditions joined with AND: Where(posts.Published.IsTrue(), posts.Views.Gt(10)).
func (q *Query[T]) Where(conds ...database.Condition) *Query[T] {
	for _, c := range conds {
		q.b.Where(c)
	}
	return q
}

// OrWhere adds conditions (joined with AND among themselves) with OR.
func (q *Query[T]) OrWhere(conds ...database.Condition) *Query[T] {
	if len(conds) > 0 {
		q.b.OrWhere(database.And(conds...))
	}
	return q
}

// WhereRaw adds a raw predicate with `?` bindings.
func (q *Query[T]) WhereRaw(sql string, args ...any) *Query[T] {
	q.b.WhereRaw(sql, args...)
	return q
}

// WhereKey matches primary keys.
func (q *Query[T]) WhereKey(ids ...any) *Query[T] {
	q.b.Where(database.In(q.t.qualified(q.t.s.PrimaryKey), ids...))
	return q
}

// OrderBy adds ORDER BY terms: OrderBy(posts.CreatedAt.Desc(), posts.ID.Asc()).
func (q *Query[T]) OrderBy(orders ...database.Order) *Query[T] {
	q.b.Order(orders...)
	q.orders = append(q.orders, orders...)
	return q
}

// Latest orders by created_at (or the given column) descending.
func (q *Query[T]) Latest(column ...Columner) *Query[T] {
	return q.OrderBy(database.Desc(q.t.qualified(colName(column, "created_at"))))
}

// Oldest orders by created_at (or the given column) ascending.
func (q *Query[T]) Oldest(column ...Columner) *Query[T] {
	return q.OrderBy(database.Asc(q.t.qualified(colName(column, "created_at"))))
}

func colName(c []Columner, def string) string {
	if len(c) > 0 {
		return c[0].Name()
	}
	return def
}

// Limit caps the number of rows.
func (q *Query[T]) Limit(n int) *Query[T] {
	q.b.Limit(n)
	return q
}

// Offset skips rows.
func (q *Query[T]) Offset(n int) *Query[T] {
	q.b.Offset(n)
	return q
}

// With eager loads relations: With(posts.Author, posts.Comments.With(comments.Author)).
func (q *Query[T]) With(rels ...Eager[T]) *Query[T] {
	q.eager = append(q.eager, rels...)
	return q
}

// WithTrashed includes soft-deleted rows.
func (q *Query[T]) WithTrashed() *Query[T] {
	q.trashed = 1
	return q
}

// OnlyTrashed returns only soft-deleted rows.
func (q *Query[T]) OnlyTrashed() *Query[T] {
	q.trashed = 2
	return q
}

// Scope applies reusable query functions:
//
//	func Published(q *orm.Query[Post]) { q.Where(Posts.Published.IsTrue()) }
//	models.Posts.Query().Scope(models.Published).Get(ctx)
func (q *Query[T]) Scope(scopes ...func(q *Query[T])) *Query[T] {
	for _, s := range scopes {
		s(q)
	}
	return q
}

// WithoutGlobalScopes skips the table's global scopes (not soft deletes; use
// WithTrashed for those).
func (q *Query[T]) WithoutGlobalScopes() *Query[T] {
	q.noScopes = true
	return q
}

// When applies fn only when cond is true.
func (q *Query[T]) When(cond bool, fn func(q *Query[T])) *Query[T] {
	if cond {
		fn(q)
	}
	return q
}

// LockForUpdate locks the selected rows until the transaction ends.
func (q *Query[T]) LockForUpdate() *Query[T] {
	q.b.LockForUpdate()
	return q
}

// Tap gives access to the underlying query builder for joins, grouping and
// anything else the typed API doesn't cover.
func (q *Query[T]) Tap(fn func(b *database.Builder)) *Query[T] {
	fn(q.b)
	return q
}

// build returns the builder with global scopes and the soft-delete filter.
func (q *Query[T]) build() (*database.Builder, error) {
	if q.err != nil {
		return nil, q.err
	}
	c := q
	if !q.noScopes && len(q.t.scopes) > 0 {
		c = q.Clone()
		c.noScopes = true
		for _, s := range q.t.scopes {
			s(c)
		}
	}
	b := c.b.Clone()
	if q.t.deleted >= 0 {
		col := q.t.qualified("deleted_at")
		switch q.trashed {
		case 0:
			b.Where(database.IsNull(col))
		case 2:
			b.Where(database.IsNotNull(col))
		}
	}
	return b, b.Err()
}

// ToSQL returns the SELECT statement the query would run.
func (q *Query[T]) ToSQL() (string, []any, error) {
	b, err := q.build()
	if err != nil {
		return "", nil, err
	}
	return b.ToSQL()
}

func (q *Query[T]) fetch(ctx context.Context, b *database.Builder) ([]*T, error) {
	rows, err := b.Rows(ctx)
	if err != nil {
		return nil, err
	}
	models, _, err := q.t.scan(rows)
	if err != nil {
		return nil, err
	}
	return models, q.load(ctx, models)
}

func (q *Query[T]) load(ctx context.Context, models []*T) error {
	if len(models) == 0 {
		return nil
	}
	for _, r := range q.eager {
		if err := r.eagerLoad(ctx, models); err != nil {
			return err
		}
	}
	return nil
}

// Get returns every matching model.
func (q *Query[T]) Get(ctx context.Context) ([]*T, error) {
	b, err := q.build()
	if err != nil {
		return nil, err
	}
	return q.fetch(ctx, b)
}

// First returns the first matching model, or ErrNotFound.
func (q *Query[T]) First(ctx context.Context) (*T, error) {
	b, err := q.build()
	if err != nil {
		return nil, err
	}
	models, err := q.fetch(ctx, b.Limit(1))
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, ErrNotFound
	}
	return models[0], nil
}

// Find returns the model with primary key id, or ErrNotFound.
func (q *Query[T]) Find(ctx context.Context, id any) (*T, error) {
	return q.Clone().Where(database.Eq(q.t.qualified(q.t.s.PrimaryKey), id)).First(ctx)
}

// FindMany returns the models with the given primary keys.
func (q *Query[T]) FindMany(ctx context.Context, ids ...any) ([]*T, error) {
	return q.Clone().WhereKey(ids...).Get(ctx)
}

// Count returns the number of matching models.
func (q *Query[T]) Count(ctx context.Context) (int64, error) {
	b, err := q.build()
	if err != nil {
		return 0, err
	}
	return b.Reorder().Count(ctx)
}

// Exists reports whether any model matches.
func (q *Query[T]) Exists(ctx context.Context) (bool, error) {
	b, err := q.build()
	if err != nil {
		return false, err
	}
	return b.Exists(ctx)
}

// Paginate returns one page of models with the total count. page is 1-based;
// perPage defaults to 15. The page marshals to {"data": [...], "meta": {...}}.
func (q *Query[T]) Paginate(ctx context.Context, page, perPage int) (*database.Page[*T], error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 15
	}
	b, err := q.build()
	if err != nil {
		return nil, err
	}
	total, err := b.Clone().Reorder().Limit(-1).Offset(0).Count(ctx)
	if err != nil {
		return nil, err
	}
	var items []*T
	if total > int64((page-1)*perPage) {
		if items, err = q.fetch(ctx, b.ForPage(page, perPage)); err != nil {
			return nil, err
		}
	}
	return database.NewPage(items, total, page, perPage), nil
}

// Chunk calls fn with batches of size models in primary key order, until the
// models run out or fn returns an error (database.ErrStop stops quietly). It
// stays correct when fn updates or deletes the models it gets.
func (q *Query[T]) Chunk(ctx context.Context, size int, fn func(models []*T) error) error {
	if size < 1 {
		return errors.New("orm: invalid chunk size")
	}
	pk := q.t.qualified(q.t.s.PrimaryKey)
	var last any
	for {
		b, err := q.build()
		if err != nil {
			return err
		}
		b.Reorder().OrderBy(pk).Limit(size)
		if last != nil {
			b.Where(pk, ">", last)
		}
		models, err := q.fetch(ctx, b)
		if err != nil {
			return err
		}
		if len(models) == 0 {
			return nil
		}
		last = q.t.Key(models[len(models)-1])
		if err := fn(models); err != nil {
			if errors.Is(err, database.ErrStop) {
				return nil
			}
			return err
		}
		if len(models) < size {
			return nil
		}
	}
}

// Each streams matching models one at a time (relations are not eager loaded):
//
//	for post, err := range models.Posts.Query().Each(ctx) { ... }
func (q *Query[T]) Each(ctx context.Context) iter.Seq2[*T, error] {
	return func(yield func(*T, error) bool) {
		b, err := q.build()
		if err != nil {
			yield(nil, err)
			return
		}
		rows, err := b.Rows(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			yield(nil, err)
			return
		}
		mapping := make([]int, len(cols))
		for i, c := range cols {
			mapping[i] = -1
			if j, ok := q.t.index[c]; ok {
				mapping[i] = j
			}
		}
		dest := make([]any, len(cols))
		discard := new(any)
		for rows.Next() {
			m := new(T)
			fields := q.t.s.Fields(m)
			for i, j := range mapping {
				if j >= 0 {
					dest[i] = fields[j]
				} else {
					dest[i] = discard
				}
			}
			if err := rows.Scan(dest...); err != nil {
				yield(nil, err)
				return
			}
			if !yield(m, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(nil, err)
		}
	}
}

// Update sets columns on every matching row (updated_at too) and returns how many
// changed. Hooks don't run for bulk updates.
//
//	models.Posts.Where(posts.UserID.Eq(id)).Update(ctx, posts.Published.Set(false))
func (q *Query[T]) Update(ctx context.Context, sets ...database.Assignment) (int64, error) {
	b, err := q.build()
	if err != nil {
		return 0, err
	}
	if q.t.updated >= 0 {
		has := false
		for _, s := range sets {
			if s.Column == "updated_at" {
				has = true
			}
		}
		if !has {
			sets = append(sets, database.Set("updated_at", now()))
		}
	}
	return b.UpdateSets(ctx, sets...)
}

// Delete deletes the matching rows (soft deletes when the model uses them) and
// returns how many. Hooks don't run for bulk deletes.
func (q *Query[T]) Delete(ctx context.Context) (int64, error) {
	if q.t.deleted >= 0 {
		b, err := q.build()
		if err != nil {
			return 0, err
		}
		return b.UpdateSets(ctx, database.Set("deleted_at", now()))
	}
	return q.ForceDelete(ctx)
}

// ForceDelete removes the matching rows even for soft-deleting models.
func (q *Query[T]) ForceDelete(ctx context.Context) (int64, error) {
	b, err := q.build()
	if err != nil {
		return 0, err
	}
	return b.Delete(ctx)
}

// Restore un-deletes the matching soft-deleted rows.
func (q *Query[T]) Restore(ctx context.Context) (int64, error) {
	if q.t.deleted < 0 {
		return 0, errors.New("orm: " + q.t.s.Table + " doesn't use soft deletes")
	}
	c := q.Clone()
	c.trashed = 2
	b, err := c.build()
	if err != nil {
		return 0, err
	}
	return b.UpdateSets(ctx, database.Set("deleted_at", nil))
}

// typed is a column whose Go type is V.
type typed[V any] interface {
	Qualified() string
	zero() V
}

// Pluck returns one column of every matching row, typed:
//
//	titles, err := orm.Pluck(ctx, models.Posts.Query(), models.Posts.Title)
func Pluck[T, V any](ctx context.Context, q *Query[T], col typed[V]) ([]V, error) {
	b, err := q.build()
	if err != nil {
		return nil, err
	}
	rows, err := b.Select(col.Qualified()).Rows(ctx)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []V{}
	for rows.Next() {
		var v V
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
