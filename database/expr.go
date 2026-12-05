package database

// Map is a row or a set of column values. It is the same type as http.Map.
type Map = map[string]any

// Expression is raw SQL with optional `?` bindings. Use it anywhere a column or
// value is accepted when the builder can't express what you need:
//
//	db.Table("users").Select("name", database.Raw("count(*) as posts")).GroupBy("name")
//	db.Table("posts").Where("id", 1).Update(ctx, database.Map{"views": database.Raw("views + 1")})
//
// Never build the SQL from user input; pass input as bindings.
type Expression struct {
	SQL  string
	Args []any
}

// Raw creates an Expression.
func Raw(sql string, args ...any) Expression { return Expression{SQL: sql, Args: args} }

type condKind uint8

const (
	condBasic condKind = iota
	condIn
	condNull
	condBetween
	condColumn
	condRaw
	condGroup
	condExists
)

// Condition is one predicate of a WHERE or HAVING clause. Build them with the
// functions below, or with the ORM's typed columns (models.Posts.Title.Eq("Hi")),
// and pass them to Where:
//
//	db.Table("posts").Where(database.Or(database.Eq("status", "draft"), database.IsNull("published_at")))
type Condition struct {
	kind    condKind
	or      bool
	not     bool
	column  string
	colExpr *Expression
	op      string
	value   any
	values  []any
	group   []Condition
	sub     *Builder
	sql     string
	args    []any
	escape  byte
}

// Cmp compares a column with a value: Cmp("votes", ">", 100). A nil value with
// "=" or "!=" becomes IS NULL / IS NOT NULL. The value may be an Expression or a
// *Builder (a subquery).
func Cmp(column, op string, value any) Condition {
	return Condition{kind: condBasic, column: column, op: op, value: value}
}

// Eq is Cmp(column, "=", value).
func Eq(column string, value any) Condition { return Cmp(column, "=", value) }

// In matches a column against values. Slices are flattened, so In("id", ids)
// works with any slice type. A single *Builder argument becomes a subquery.
// An empty list matches nothing.
func In(column string, values ...any) Condition {
	return Condition{kind: condIn, column: column, values: values}
}

// NotIn is the negation of In. An empty list matches everything.
func NotIn(column string, values ...any) Condition {
	return Condition{kind: condIn, column: column, values: values, not: true}
}

// IsNull matches rows where column is NULL.
func IsNull(column string) Condition { return Condition{kind: condNull, column: column} }

// IsNotNull matches rows where column is not NULL.
func IsNotNull(column string) Condition {
	return Condition{kind: condNull, column: column, not: true}
}

// Between matches lo <= column <= hi.
func Between(column string, lo, hi any) Condition {
	return Condition{kind: condBetween, column: column, values: []any{lo, hi}}
}

// NotBetween is the negation of Between.
func NotBetween(column string, lo, hi any) Condition {
	return Condition{kind: condBetween, column: column, values: []any{lo, hi}, not: true}
}

// ColumnCmp compares two columns: ColumnCmp("updated_at", ">", "created_at").
func ColumnCmp(first, op, second string) Condition {
	return Condition{kind: condColumn, column: first, op: op, value: second}
}

// RawCondition is a raw SQL predicate with `?` bindings. It is wrapped in
// parentheses so it combines safely with other conditions.
func RawCondition(sql string, args ...any) Condition {
	return Condition{kind: condRaw, sql: sql, args: args}
}

// Exists matches when the subquery returns at least one row.
func Exists(sub *Builder) Condition { return Condition{kind: condExists, sub: sub} }

// NotExists matches when the subquery returns no rows.
func NotExists(sub *Builder) Condition { return Condition{kind: condExists, sub: sub, not: true} }

// And groups conditions with AND, in parentheses.
func And(conds ...Condition) Condition {
	return Condition{kind: condGroup, group: conds}
}

// Or groups conditions with OR, in parentheses: Or(a, b, c) is (a OR b OR c).
func Or(conds ...Condition) Condition {
	group := make([]Condition, len(conds))
	for i, c := range conds {
		c.or = i > 0
		group[i] = c
	}
	return Condition{kind: condGroup, group: group}
}

// Escape adds an ESCAPE clause to a LIKE condition, so ch marks literal % and _
// in the pattern: Cmp("name", "like", "50!%%").Escape('!') matches "50%...".
func (c Condition) Escape(ch byte) Condition {
	c.escape = ch
	return c
}

// Not negates a condition.
func Not(c Condition) Condition {
	c.not = !c.not
	return c
}

// Order is one ORDER BY term. The ORM's typed columns create them with
// Asc() and Desc().
type Order struct {
	Column string
	Desc   bool
	expr   *Expression
}

// Asc orders by column ascending.
func Asc(column string) Order { return Order{Column: column} }

// Desc orders by column descending.
func Desc(column string) Order { return Order{Column: column, Desc: true} }

// OrderRaw orders by a raw expression.
func OrderRaw(sql string, args ...any) Order {
	return Order{expr: &Expression{SQL: sql, Args: args}}
}

// Assignment sets a column in an UPDATE. The value may be an Expression.
type Assignment struct {
	Column string
	Value  any
}

// Set creates an Assignment.
func Set(column string, value any) Assignment { return Assignment{Column: column, Value: value} }
