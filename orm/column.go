package orm

import (
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/database"
)

// Columner is anything that names a column; typed columns implement it.
type Columner interface {
	Name() string
}

// Column is a typed column. V is the column's Go value type, so comparisons only
// accept values of that type.
type Column[V any] struct {
	table string
	name  string
}

// NewColumn creates a typed column. Generated code calls it.
func NewColumn[V any](table, name string) Column[V] { return Column[V]{table: table, name: name} }

// Name returns the column name.
func (c Column[V]) Name() string { return c.name }

// Qualified returns "table.column".
func (c Column[V]) Qualified() string { return c.table + "." + c.name }

func (c Column[V]) zero() (v V) { return v }

// Eq matches column = v.
func (c Column[V]) Eq(v V) database.Condition { return database.Cmp(c.Qualified(), "=", v) }

// Neq matches column <> v.
func (c Column[V]) Neq(v V) database.Condition { return database.Cmp(c.Qualified(), "<>", v) }

// Gt matches column > v.
func (c Column[V]) Gt(v V) database.Condition { return database.Cmp(c.Qualified(), ">", v) }

// Gte matches column >= v.
func (c Column[V]) Gte(v V) database.Condition { return database.Cmp(c.Qualified(), ">=", v) }

// Lt matches column < v.
func (c Column[V]) Lt(v V) database.Condition { return database.Cmp(c.Qualified(), "<", v) }

// Lte matches column <= v.
func (c Column[V]) Lte(v V) database.Condition { return database.Cmp(c.Qualified(), "<=", v) }

// Between matches lo <= column <= hi.
func (c Column[V]) Between(lo, hi V) database.Condition {
	return database.Between(c.Qualified(), lo, hi)
}

// In matches any of vs (nothing when vs is empty).
func (c Column[V]) In(vs ...V) database.Condition {
	args := make([]any, len(vs))
	for i, v := range vs {
		args[i] = v
	}
	return database.In(c.Qualified(), args...)
}

// NotIn matches none of vs.
func (c Column[V]) NotIn(vs ...V) database.Condition {
	args := make([]any, len(vs))
	for i, v := range vs {
		args[i] = v
	}
	return database.NotIn(c.Qualified(), args...)
}

// IsNull matches NULL.
func (c Column[V]) IsNull() database.Condition { return database.IsNull(c.Qualified()) }

// IsNotNull matches non-NULL values.
func (c Column[V]) IsNotNull() database.Condition { return database.IsNotNull(c.Qualified()) }

// EqColumn compares with another column of the same type.
func (c Column[V]) EqColumn(other Column[V]) database.Condition {
	return database.ColumnCmp(c.Qualified(), "=", other.Qualified())
}

// Asc orders by the column ascending.
func (c Column[V]) Asc() database.Order { return database.Asc(c.Qualified()) }

// Desc orders by the column descending.
func (c Column[V]) Desc() database.Order { return database.Desc(c.Qualified()) }

// Set assigns v in an Update.
func (c Column[V]) Set(v V) database.Assignment { return database.Set(c.name, v) }

// SetNull assigns NULL in an Update.
func (c Column[V]) SetNull() database.Assignment { return database.Set(c.name, nil) }

// SetRaw assigns a raw expression in an Update: posts.Views.SetRaw("views + ?", 1).
func (c Column[V]) SetRaw(sql string, args ...any) database.Assignment {
	return database.Set(c.name, database.Raw(sql, args...))
}

// StringColumn is a text column with pattern matching.
type StringColumn struct{ Column[string] }

// NewStringColumn creates a StringColumn. Generated code calls it.
func NewStringColumn(table, name string) StringColumn {
	return StringColumn{NewColumn[string](table, name)}
}

// Like matches a LIKE pattern (% and _ are wildcards).
func (c StringColumn) Like(pattern string) database.Condition {
	return database.Cmp(c.Qualified(), "like", pattern)
}

// NotLike matches values not matching a LIKE pattern.
func (c StringColumn) NotLike(pattern string) database.Condition {
	return database.Cmp(c.Qualified(), "not like", pattern)
}

// ILike matches a pattern case-insensitively (ILIKE on PostgreSQL).
func (c StringColumn) ILike(pattern string) database.Condition {
	return database.Cmp(c.Qualified(), "ilike", pattern)
}

// Contains matches values containing s, case-insensitively. % and _ in s match
// literally.
func (c StringColumn) Contains(s string) database.Condition {
	return c.ILike("%" + escapeLike(s) + "%").Escape('!')
}

// StartsWith matches values starting with s, case-insensitively.
func (c StringColumn) StartsWith(s string) database.Condition {
	return c.ILike(escapeLike(s) + "%").Escape('!')
}

// EndsWith matches values ending with s, case-insensitively.
func (c StringColumn) EndsWith(s string) database.Condition {
	return c.ILike("%" + escapeLike(s)).Escape('!')
}

func escapeLike(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

// BoolColumn is a boolean column.
type BoolColumn struct{ Column[bool] }

// NewBoolColumn creates a BoolColumn. Generated code calls it.
func NewBoolColumn(table, name string) BoolColumn { return BoolColumn{NewColumn[bool](table, name)} }

// IsTrue matches true.
func (c BoolColumn) IsTrue() database.Condition { return c.Eq(true) }

// IsFalse matches false.
func (c BoolColumn) IsFalse() database.Condition { return c.Eq(false) }

// TimeColumn is a date or time column.
type TimeColumn struct{ Column[time.Time] }

// NewTimeColumn creates a TimeColumn. Generated code calls it.
func NewTimeColumn(table, name string) TimeColumn {
	return TimeColumn{NewColumn[time.Time](table, name)}
}

// Before matches values earlier than t.
func (c TimeColumn) Before(t time.Time) database.Condition { return c.Lt(t.UTC()) }

// After matches values later than t.
func (c TimeColumn) After(t time.Time) database.Condition { return c.Gt(t.UTC()) }
