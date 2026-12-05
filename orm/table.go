package orm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/isurutmv/torque/database"
)

// Schema describes a model to the ORM. `torque generate` writes one per model;
// you can also write it by hand.
type Schema[T any] struct {
	// Table is the table name.
	Table string
	// Connection names the connection ("" for the default).
	Connection string
	// PrimaryKey is the key column (default "id").
	PrimaryKey string
	// AutoIncrement is true when the database generates integer keys.
	AutoIncrement bool
	// Columns lists the mapped columns.
	Columns []string
	// Fields returns pointers to the model's fields, in Columns order.
	Fields func(m *T) []any
	// Values returns the model's field values, in Columns order.
	Values func(m *T) []any
}

// Table runs queries and writes for one model type.
type Table[T any] struct {
	s       Schema[T]
	index   map[string]int
	pk      int
	created int
	updated int
	deleted int
	scopes  []func(*Query[T])
}

// NewTable creates a table from a schema. Generated code calls it.
func NewTable[T any](s Schema[T]) *Table[T] {
	if s.PrimaryKey == "" {
		s.PrimaryKey = "id"
	}
	t := &Table[T]{s: s, index: make(map[string]int, len(s.Columns)), pk: -1, created: -1, updated: -1, deleted: -1}
	for i, c := range s.Columns {
		t.index[c] = i
	}
	if i, ok := t.index[s.PrimaryKey]; ok {
		t.pk = i
	} else {
		panic(fmt.Sprintf("orm: table %s: primary key %q is not a column", s.Table, s.PrimaryKey))
	}
	for name, dst := range map[string]*int{"created_at": &t.created, "updated_at": &t.updated, "deleted_at": &t.deleted} {
		if i, ok := t.index[name]; ok {
			*dst = i
		}
	}
	return t
}

// TableName returns the table name.
func (t *Table[T]) TableName() string { return t.s.Table }

// Schema returns the table's schema.
func (t *Table[T]) Schema() Schema[T] { return t.s }

// SoftDeletes reports whether the model has a deleted_at column.
func (t *Table[T]) SoftDeletes() bool { return t.deleted >= 0 }

func (t *Table[T]) qualified(col string) string { return t.s.Table + "." + col }

// AddGlobalScope adds a condition to every query on the table (bypass it with
// WithoutGlobalScopes). Call it at startup.
func (t *Table[T]) AddGlobalScope(fn func(q *Query[T])) { t.scopes = append(t.scopes, fn) }

// Key returns a model's primary key value.
func (t *Table[T]) Key(m *T) any { return t.s.Values(m)[t.pk] }

// value returns one column's value.
func (t *Table[T]) value(m *T, col string) (any, error) {
	i, ok := t.index[col]
	if !ok {
		return nil, fmt.Errorf("orm: %s has no column %q", t.s.Table, col)
	}
	return t.s.Values(m)[i], nil
}

func (t *Table[T]) conn() (*database.DB, error) { return connection(t.s.Connection) }

// scan reads rows into models. extra names result columns that aren't model
// columns (such as pivot keys); their values are returned per row.
func (t *Table[T]) scan(rows *sql.Rows, extra ...string) ([]*T, [][]any, error) {
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	mapping := make([]int, len(cols))
	for i, c := range cols {
		mapping[i] = -1
		if j, ok := t.index[c]; ok {
			mapping[i] = j
		}
		for e, name := range extra {
			if c == name {
				mapping[i] = -2 - e
			}
		}
	}
	dest := make([]any, len(cols))
	discard := new(any)
	out := []*T{}
	var extras [][]any
	for rows.Next() {
		m := new(T)
		fields := t.s.Fields(m)
		var ex []any
		if len(extra) > 0 {
			ex = make([]any, len(extra))
		}
		for i, j := range mapping {
			switch {
			case j >= 0:
				dest[i] = fields[j]
			case j == -1:
				dest[i] = discard
			default:
				dest[i] = &ex[-2-j]
			}
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, nil, fmt.Errorf("orm: scan %s: %w", t.s.Table, err)
		}
		out = append(out, m)
		if ex != nil {
			extras = append(extras, ex)
		}
	}
	return out, extras, rows.Err()
}

// ---- shortcuts ----------------------------------------------------------------

// Query starts a query.
func (t *Table[T]) Query() *Query[T] {
	db, err := t.conn()
	return t.newQuery(db, err)
}

// On starts a query on a specific connection.
func (t *Table[T]) On(db *database.DB) *Query[T] { return t.newQuery(db, nil) }

// Where starts a query with conditions.
func (t *Table[T]) Where(conds ...database.Condition) *Query[T] { return t.Query().Where(conds...) }

// With starts a query that eager loads relations.
func (t *Table[T]) With(rels ...Eager[T]) *Query[T] { return t.Query().With(rels...) }

// Find returns the model with the primary key id, or ErrNotFound.
func (t *Table[T]) Find(ctx context.Context, id any) (*T, error) { return t.Query().Find(ctx, id) }

// All returns every model.
func (t *Table[T]) All(ctx context.Context) ([]*T, error) { return t.Query().Get(ctx) }

// Count returns the number of models.
func (t *Table[T]) Count(ctx context.Context) (int64, error) { return t.Query().Count(ctx) }

// Paginate returns one page of models; see Query.Paginate.
func (t *Table[T]) Paginate(ctx context.Context, page, perPage int) (*database.Page[*T], error) {
	return t.Query().Paginate(ctx, page, perPage)
}

// Load eager loads relations onto models you already have.
func (t *Table[T]) Load(ctx context.Context, models []*T, rels ...Eager[T]) error {
	if len(models) == 0 {
		return nil
	}
	for _, r := range rels {
		if err := r.eagerLoad(ctx, models); err != nil {
			return err
		}
	}
	return nil
}

// ---- writes -------------------------------------------------------------------

func hook[H any](ctx context.Context, m any, call func(H) error) error {
	if h, ok := m.(H); ok {
		return call(h)
	}
	return nil
}

func now() time.Time { return time.Now().UTC().Truncate(time.Second) }

// Create inserts a copy of m and returns it with its key and timestamps set:
//
//	post, err := models.Posts.Create(ctx, models.Post{Title: "Hello"})
func (t *Table[T]) Create(ctx context.Context, m T) (*T, error) {
	p := new(T)
	*p = m
	if err := t.insert(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

// Insert inserts models, setting their keys and timestamps.
func (t *Table[T]) Insert(ctx context.Context, models ...*T) error {
	for _, m := range models {
		if err := t.insert(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

func (t *Table[T]) insert(ctx context.Context, m *T) error {
	db, err := t.conn()
	if err != nil {
		return err
	}
	if err := hook(ctx, any(m), func(h BeforeSaveHook) error { return h.BeforeSave(ctx) }); err != nil {
		return err
	}
	if err := hook(ctx, any(m), func(h BeforeCreateHook) error { return h.BeforeCreate(ctx) }); err != nil {
		return err
	}
	fields := t.s.Fields(m)
	ts := now()
	if t.created >= 0 && timeIsZero(fields[t.created]) {
		setTime(fields[t.created], ts)
	}
	if t.updated >= 0 && timeIsZero(fields[t.updated]) {
		setTime(fields[t.updated], ts)
	}
	key := t.s.Values(m)[t.pk]
	if p, ok := fields[t.pk].(*string); ok && *p == "" && !t.s.AutoIncrement {
		*p = NewUUID()
	}
	values := t.s.Values(m)
	omitKey := t.s.AutoIncrement && isZero(key)
	row := make(database.Map, len(values))
	for i, c := range t.s.Columns {
		if i == t.pk && omitKey {
			continue
		}
		row[c] = values[i]
	}
	if omitKey {
		id, err := db.Table(t.s.Table).InsertGetID(ctx, row, t.s.PrimaryKey)
		if err != nil {
			return err
		}
		if !setInt(fields[t.pk], id) {
			return fmt.Errorf("orm: %s: can't store auto-increment id in %T", t.s.Table, fields[t.pk])
		}
	} else if err := db.Table(t.s.Table).Insert(ctx, row); err != nil {
		return err
	}
	if err := hook(ctx, any(m), func(h AfterCreateHook) error { return h.AfterCreate(ctx) }); err != nil {
		return err
	}
	return hook(ctx, any(m), func(h AfterSaveHook) error { return h.AfterSave(ctx) })
}

// Save writes a model: it inserts models whose auto-increment key is zero and
// updates the rest. With columns, only those columns (and updated_at) change:
//
//	models.Posts.Save(ctx, post, models.Posts.Title)
//
// Models with keys you generate yourself (UUIDs) must be inserted with Create.
func (t *Table[T]) Save(ctx context.Context, m *T, only ...Columner) error {
	key := t.Key(m)
	if t.s.AutoIncrement && isZero(key) {
		return t.insert(ctx, m)
	}
	db, err := t.conn()
	if err != nil {
		return err
	}
	if err := hook(ctx, any(m), func(h BeforeSaveHook) error { return h.BeforeSave(ctx) }); err != nil {
		return err
	}
	if err := hook(ctx, any(m), func(h BeforeUpdateHook) error { return h.BeforeUpdate(ctx) }); err != nil {
		return err
	}
	if t.updated >= 0 {
		setTime(t.s.Fields(m)[t.updated], now())
	}
	values := t.s.Values(m)
	var sets []database.Assignment
	if len(only) > 0 {
		seen := map[string]bool{}
		for _, c := range only {
			i, ok := t.index[c.Name()]
			if !ok {
				return fmt.Errorf("orm: %s has no column %q", t.s.Table, c.Name())
			}
			sets = append(sets, database.Set(c.Name(), values[i]))
			seen[c.Name()] = true
		}
		if t.updated >= 0 && !seen["updated_at"] {
			sets = append(sets, database.Set("updated_at", values[t.updated]))
		}
	} else {
		for i, c := range t.s.Columns {
			if i != t.pk {
				sets = append(sets, database.Set(c, values[i]))
			}
		}
	}
	if len(sets) == 0 {
		return nil
	}
	if _, err := db.Table(t.s.Table).Where(t.s.PrimaryKey, key).UpdateSets(ctx, sets...); err != nil {
		return err
	}
	if err := hook(ctx, any(m), func(h AfterUpdateHook) error { return h.AfterUpdate(ctx) }); err != nil {
		return err
	}
	return hook(ctx, any(m), func(h AfterSaveHook) error { return h.AfterSave(ctx) })
}

// Delete deletes a model. Models with soft deletes get deleted_at set instead.
func (t *Table[T]) Delete(ctx context.Context, m *T) error { return t.delete(ctx, m, false) }

// ForceDelete removes a model's row even when it uses soft deletes.
func (t *Table[T]) ForceDelete(ctx context.Context, m *T) error { return t.delete(ctx, m, true) }

func (t *Table[T]) delete(ctx context.Context, m *T, force bool) error {
	db, err := t.conn()
	if err != nil {
		return err
	}
	if err := hook(ctx, any(m), func(h BeforeDeleteHook) error { return h.BeforeDelete(ctx) }); err != nil {
		return err
	}
	q := db.Table(t.s.Table).Where(t.s.PrimaryKey, t.Key(m))
	if t.deleted >= 0 && !force {
		ts := now()
		if _, err := q.UpdateSets(ctx, database.Set("deleted_at", ts)); err != nil {
			return err
		}
		setTime(t.s.Fields(m)[t.deleted], ts)
	} else if _, err := q.Delete(ctx); err != nil {
		return err
	}
	return hook(ctx, any(m), func(h AfterDeleteHook) error { return h.AfterDelete(ctx) })
}

// Restore un-deletes a soft-deleted model.
func (t *Table[T]) Restore(ctx context.Context, m *T) error {
	if t.deleted < 0 {
		return fmt.Errorf("orm: %s doesn't use soft deletes", t.s.Table)
	}
	db, err := t.conn()
	if err != nil {
		return err
	}
	if _, err := db.Table(t.s.Table).Where(t.s.PrimaryKey, t.Key(m)).UpdateSets(ctx, database.Set("deleted_at", nil)); err != nil {
		return err
	}
	clearTime(t.s.Fields(m)[t.deleted])
	return nil
}

// Refresh reloads a model from the database.
func (t *Table[T]) Refresh(ctx context.Context, m *T) error {
	fresh, err := t.Query().WithTrashed().Find(ctx, t.Key(m))
	if err != nil {
		return err
	}
	*m = *fresh
	return nil
}

// FirstOrCreate returns the model matching m on the by columns, creating m when
// none exists:
//
//	tag, err := models.Tags.FirstOrCreate(ctx, models.Tag{Name: "go"}, models.Tags.Name)
func (t *Table[T]) FirstOrCreate(ctx context.Context, m T, by ...Columner) (*T, error) {
	found, err := t.matching(ctx, &m, by)
	if err == nil {
		return found, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	return t.Create(ctx, m)
}

// UpdateOrCreate updates the model matching m on the by columns with m's other
// values, or creates m when none exists.
func (t *Table[T]) UpdateOrCreate(ctx context.Context, m T, by ...Columner) (*T, error) {
	found, err := t.matching(ctx, &m, by)
	if errors.Is(err, ErrNotFound) {
		return t.Create(ctx, m)
	}
	if err != nil {
		return nil, err
	}
	// Keep the stored key and creation time; take everything else from m.
	src, dst := t.s.Fields(found), t.s.Fields(&m)
	copyField(dst[t.pk], src[t.pk])
	if t.created >= 0 {
		copyField(dst[t.created], src[t.created])
	}
	if t.deleted >= 0 {
		copyField(dst[t.deleted], src[t.deleted])
	}
	if err := t.Save(ctx, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func copyField(dst, src any) {
	reflect.ValueOf(dst).Elem().Set(reflect.ValueOf(src).Elem())
}

func (t *Table[T]) matching(ctx context.Context, m *T, by []Columner) (*T, error) {
	if len(by) == 0 {
		return nil, errors.New("orm: FirstOrCreate and UpdateOrCreate need at least one column to match on")
	}
	q := t.Query()
	values := t.s.Values(m)
	for _, c := range by {
		i, ok := t.index[c.Name()]
		if !ok {
			return nil, fmt.Errorf("orm: %s has no column %q", t.s.Table, c.Name())
		}
		q.Where(database.Eq(t.qualified(c.Name()), values[i]))
	}
	return q.First(ctx)
}
