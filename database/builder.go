package database

import (
	"fmt"
	"slices"
	"sort"
)

// Builder builds and runs one SQL query. Get one from DB.Table. Methods return
// the builder so calls chain; it is not safe for concurrent use. Use Clone to
// branch a query.
type Builder struct {
	db       *DB
	table    string
	columns  []any
	distinct bool
	joins    []*JoinClause
	wheres   []Condition
	groups   []any
	havings  []Condition
	orders   []Order
	limit    int
	offset   int
	lock     string
	writer   bool
	err      error
}

// From starts a builder that isn't bound to a connection, for use as a subquery:
//
//	db.Table("users").WhereIn("id", database.From("posts").Select("user_id"))
func From(table string) *Builder {
	return &Builder{table: table, limit: -1, offset: -1}
}

// Table starts a query on a table. The name may have an alias: "users as u".
func (db *DB) Table(table string) *Builder {
	b := From(table)
	b.db = db
	return b
}

// Clone returns an independent copy of the builder.
func (b *Builder) Clone() *Builder {
	c := *b
	c.columns = slices.Clone(b.columns)
	c.joins = slices.Clone(b.joins)
	c.wheres = slices.Clone(b.wheres)
	c.groups = slices.Clone(b.groups)
	c.havings = slices.Clone(b.havings)
	c.orders = slices.Clone(b.orders)
	return &c
}

// TableName returns the table the builder queries.
func (b *Builder) TableName() string { return b.table }

// DB returns the connection the builder runs on (nil for From builders).
func (b *Builder) DB() *DB { return b.db }

// Err returns the first error recorded while building (for example an invalid
// operator). Running the query also returns it.
func (b *Builder) Err() error { return b.err }

func (b *Builder) fail(format string, args ...any) *Builder {
	if b.err == nil {
		b.err = fmt.Errorf("database: "+format, args...)
	}
	return b
}

// ---- select -----------------------------------------------------------------

// Select sets the columns to select. Arguments are column names ("name",
// "users.email as contact") or Expressions. The default is *.
func (b *Builder) Select(columns ...any) *Builder {
	b.columns = append(b.columns[:0], columns...)
	return b
}

// AddSelect adds columns to the select list.
func (b *Builder) AddSelect(columns ...any) *Builder {
	b.columns = append(b.columns, columns...)
	return b
}

// SelectRaw adds a raw expression to the select list.
func (b *Builder) SelectRaw(sql string, args ...any) *Builder {
	return b.AddSelect(Raw(sql, args...))
}

// Distinct makes the query return distinct rows.
func (b *Builder) Distinct() *Builder {
	b.distinct = true
	return b
}

// ---- joins ------------------------------------------------------------------

// JoinClause is a JOIN with its ON conditions.
type JoinClause struct {
	kind  string
	table string
	conds []Condition
}

// On adds an ON condition comparing two columns.
func (j *JoinClause) On(first, op, second string) *JoinClause {
	j.conds = append(j.conds, ColumnCmp(first, op, second))
	return j
}

// OrOn adds an ON condition joined with OR.
func (j *JoinClause) OrOn(first, op, second string) *JoinClause {
	c := ColumnCmp(first, op, second)
	c.or = true
	j.conds = append(j.conds, c)
	return j
}

// Where adds an ON condition comparing a column with a value.
func (j *JoinClause) Where(column, op string, value any) *JoinClause {
	j.conds = append(j.conds, Cmp(column, op, value))
	return j
}

// OrWhere adds a value condition joined with OR.
func (j *JoinClause) OrWhere(column, op string, value any) *JoinClause {
	c := Cmp(column, op, value)
	c.or = true
	j.conds = append(j.conds, c)
	return j
}

func (b *Builder) addJoin(kind, table, first, op, second string) *Builder {
	j := &JoinClause{kind: kind, table: table}
	if first != "" {
		j.On(first, op, second)
	}
	b.joins = append(b.joins, j)
	return b
}

// Join adds an INNER JOIN: Join("posts", "posts.user_id", "=", "users.id").
func (b *Builder) Join(table, first, op, second string) *Builder {
	return b.addJoin("INNER", table, first, op, second)
}

// LeftJoin adds a LEFT JOIN.
func (b *Builder) LeftJoin(table, first, op, second string) *Builder {
	return b.addJoin("LEFT", table, first, op, second)
}

// RightJoin adds a RIGHT JOIN.
func (b *Builder) RightJoin(table, first, op, second string) *Builder {
	return b.addJoin("RIGHT", table, first, op, second)
}

// CrossJoin adds a CROSS JOIN.
func (b *Builder) CrossJoin(table string) *Builder {
	return b.addJoin("CROSS", table, "", "", "")
}

// JoinOn adds an INNER JOIN whose conditions are built by fn.
func (b *Builder) JoinOn(table string, fn func(j *JoinClause)) *Builder {
	j := &JoinClause{kind: "INNER", table: table}
	fn(j)
	b.joins = append(b.joins, j)
	return b
}

// LeftJoinOn adds a LEFT JOIN whose conditions are built by fn.
func (b *Builder) LeftJoinOn(table string, fn func(j *JoinClause)) *Builder {
	j := &JoinClause{kind: "LEFT", table: table}
	fn(j)
	b.joins = append(b.joins, j)
	return b
}

// ---- where ------------------------------------------------------------------

// Where adds conditions joined with AND. It accepts:
//
//	Where("votes", 100)                 // votes = 100
//	Where("votes", ">=", 100)           // any operator: =, <>, like, ilike, ...
//	Where("deleted_at", nil)            // deleted_at IS NULL
//	Where(database.Map{"a": 1, "b": 2}) // a = 1 AND b = 2
//	Where(func(q *database.Builder) {   // a parenthesized group
//		q.Where("a", 1).OrWhere("b", 2)
//	})
//	Where(cond1, cond2)                 // Conditions, e.g. from typed ORM columns
//
// The column may be an Expression: Where(database.Raw("lower(email)"), email).
func (b *Builder) Where(args ...any) *Builder { return b.addWhere(&b.wheres, false, args) }

// OrWhere is Where joined with OR.
func (b *Builder) OrWhere(args ...any) *Builder { return b.addWhere(&b.wheres, true, args) }

// WhereNot adds a negated group: WhereNot("status", "banned").
func (b *Builder) WhereNot(args ...any) *Builder {
	var group []Condition
	b.addWhere(&group, false, args)
	if len(group) > 0 {
		b.wheres = append(b.wheres, Not(And(group...)))
	}
	return b
}

func (b *Builder) addWhere(list *[]Condition, or bool, args []any) *Builder {
	if len(args) == 0 {
		return b
	}
	if _, ok := args[0].(Condition); ok {
		for _, a := range args {
			c, ok := a.(Condition)
			if !ok {
				return b.fail("Where: mixing Conditions with %T", a)
			}
			c.or = or
			*list = append(*list, c)
			or = false
		}
		return b
	}
	var c Condition
	switch len(args) {
	case 1:
		switch v := args[0].(type) {
		case []Condition:
			if len(v) == 0 {
				return b
			}
			c = And(v...)
		case func(*Builder):
			nested := From(b.table)
			v(nested)
			if nested.err != nil {
				return b.fail("%v", nested.err)
			}
			if len(nested.wheres) == 0 {
				return b
			}
			c = Condition{kind: condGroup, group: nested.wheres}
		case Map:
			if len(v) == 0 {
				return b
			}
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			group := make([]Condition, len(keys))
			for i, k := range keys {
				group[i] = Eq(k, v[k])
			}
			c = And(group...)
		case Expression:
			c = RawCondition(v.SQL, v.Args...)
		default:
			return b.fail("Where(%#v) needs a value", args[0])
		}
	case 2:
		c = Cmp("", "=", args[1])
		if !setColumn(&c, args[0]) {
			return b.fail("Where: column must be a string or Expression, got %T", args[0])
		}
	case 3:
		op, ok := args[1].(string)
		if !ok {
			return b.fail("Where: operator must be a string, got %T", args[1])
		}
		c = Cmp("", op, args[2])
		if !setColumn(&c, args[0]) {
			return b.fail("Where: column must be a string or Expression, got %T", args[0])
		}
	default:
		return b.fail("Where: too many arguments (%d)", len(args))
	}
	c.or = or
	*list = append(*list, c)
	return b
}

func setColumn(c *Condition, col any) bool {
	switch v := col.(type) {
	case string:
		c.column = v
	case Expression:
		c.colExpr = &v
	default:
		return false
	}
	return true
}

func (b *Builder) push(c Condition, or bool) *Builder {
	c.or = or
	b.wheres = append(b.wheres, c)
	return b
}

// WhereIn adds column IN (values). values may be a slice of any type or a
// *Builder subquery. An empty slice matches nothing.
func (b *Builder) WhereIn(column string, values any) *Builder {
	return b.push(In(column, values), false)
}

// OrWhereIn is WhereIn joined with OR.
func (b *Builder) OrWhereIn(column string, values any) *Builder {
	return b.push(In(column, values), true)
}

// WhereNotIn adds column NOT IN (values).
func (b *Builder) WhereNotIn(column string, values any) *Builder {
	return b.push(NotIn(column, values), false)
}

// OrWhereNotIn is WhereNotIn joined with OR.
func (b *Builder) OrWhereNotIn(column string, values any) *Builder {
	return b.push(NotIn(column, values), true)
}

// WhereNull adds column IS NULL.
func (b *Builder) WhereNull(column string) *Builder { return b.push(IsNull(column), false) }

// OrWhereNull is WhereNull joined with OR.
func (b *Builder) OrWhereNull(column string) *Builder { return b.push(IsNull(column), true) }

// WhereNotNull adds column IS NOT NULL.
func (b *Builder) WhereNotNull(column string) *Builder { return b.push(IsNotNull(column), false) }

// OrWhereNotNull is WhereNotNull joined with OR.
func (b *Builder) OrWhereNotNull(column string) *Builder { return b.push(IsNotNull(column), true) }

// WhereBetween adds lo <= column <= hi.
func (b *Builder) WhereBetween(column string, lo, hi any) *Builder {
	return b.push(Between(column, lo, hi), false)
}

// WhereNotBetween adds column NOT BETWEEN lo AND hi.
func (b *Builder) WhereNotBetween(column string, lo, hi any) *Builder {
	return b.push(NotBetween(column, lo, hi), false)
}

// WhereColumn compares two columns.
func (b *Builder) WhereColumn(first, op, second string) *Builder {
	return b.push(ColumnCmp(first, op, second), false)
}

// OrWhereColumn is WhereColumn joined with OR.
func (b *Builder) OrWhereColumn(first, op, second string) *Builder {
	return b.push(ColumnCmp(first, op, second), true)
}

// WhereRaw adds a raw predicate with `?` bindings.
func (b *Builder) WhereRaw(sql string, args ...any) *Builder {
	return b.push(RawCondition(sql, args...), false)
}

// OrWhereRaw is WhereRaw joined with OR.
func (b *Builder) OrWhereRaw(sql string, args ...any) *Builder {
	return b.push(RawCondition(sql, args...), true)
}

// WhereExists adds EXISTS (subquery). Build the subquery with From:
//
//	WhereExists(database.From("orders").WhereColumn("orders.user_id", "=", "users.id"))
func (b *Builder) WhereExists(sub *Builder) *Builder { return b.push(Exists(sub), false) }

// WhereNotExists adds NOT EXISTS (subquery).
func (b *Builder) WhereNotExists(sub *Builder) *Builder { return b.push(NotExists(sub), false) }

// When applies fn only when cond is true, which keeps optional filters in one chain:
//
//	q.When(search != "", func(q *database.Builder) { q.Where("title", "like", "%"+search+"%") })
func (b *Builder) When(cond bool, fn func(b *Builder)) *Builder {
	if cond {
		fn(b)
	}
	return b
}

// ---- grouping ---------------------------------------------------------------

// GroupBy adds GROUP BY columns.
func (b *Builder) GroupBy(columns ...string) *Builder {
	for _, c := range columns {
		b.groups = append(b.groups, c)
	}
	return b
}

// GroupByRaw adds a raw GROUP BY expression.
func (b *Builder) GroupByRaw(sql string, args ...any) *Builder {
	b.groups = append(b.groups, Raw(sql, args...))
	return b
}

// Having adds HAVING conditions; it accepts the same arguments as Where.
func (b *Builder) Having(args ...any) *Builder { return b.addWhere(&b.havings, false, args) }

// OrHaving is Having joined with OR.
func (b *Builder) OrHaving(args ...any) *Builder { return b.addWhere(&b.havings, true, args) }

// HavingRaw adds a raw HAVING predicate.
func (b *Builder) HavingRaw(sql string, args ...any) *Builder {
	b.havings = append(b.havings, RawCondition(sql, args...))
	return b
}

// ---- ordering and limits ----------------------------------------------------

// OrderBy adds an ORDER BY column; direction is "asc" (default) or "desc".
func (b *Builder) OrderBy(column string, direction ...string) *Builder {
	desc := false
	if len(direction) > 0 {
		switch d := direction[0]; d {
		case "asc", "ASC", "":
		case "desc", "DESC":
			desc = true
		default:
			return b.fail("OrderBy: direction must be asc or desc, got %q", d)
		}
	}
	b.orders = append(b.orders, Order{Column: column, Desc: desc})
	return b
}

// OrderByDesc adds a descending ORDER BY column.
func (b *Builder) OrderByDesc(column string) *Builder {
	b.orders = append(b.orders, Desc(column))
	return b
}

// OrderByRaw adds a raw ORDER BY expression.
func (b *Builder) OrderByRaw(sql string, args ...any) *Builder {
	b.orders = append(b.orders, OrderRaw(sql, args...))
	return b
}

// Order adds Order terms (from database.Asc/Desc or typed ORM columns).
func (b *Builder) Order(orders ...Order) *Builder {
	b.orders = append(b.orders, orders...)
	return b
}

// Latest orders by column descending (default "created_at").
func (b *Builder) Latest(column ...string) *Builder {
	return b.OrderByDesc(firstOr(column, "created_at"))
}

// Oldest orders by column ascending (default "created_at").
func (b *Builder) Oldest(column ...string) *Builder {
	return b.OrderBy(firstOr(column, "created_at"))
}

// InRandomOrder orders rows randomly.
func (b *Builder) InRandomOrder() *Builder {
	b.orders = append(b.orders, Order{expr: &Expression{SQL: "\x00random"}})
	return b
}

// Reorder removes all ORDER BY terms.
func (b *Builder) Reorder() *Builder {
	b.orders = b.orders[:0]
	return b
}

// Orders returns the current ORDER BY terms.
func (b *Builder) Orders() []Order { return slices.Clone(b.orders) }

// Limit sets the maximum number of rows (negative removes the limit).
func (b *Builder) Limit(n int) *Builder {
	b.limit = n
	return b
}

// Offset skips n rows.
func (b *Builder) Offset(n int) *Builder {
	b.offset = n
	return b
}

// ForPage sets limit and offset for a 1-based page number.
func (b *Builder) ForPage(page, perPage int) *Builder {
	if page < 1 {
		page = 1
	}
	return b.Offset((page - 1) * perPage).Limit(perPage)
}

// LockForUpdate adds FOR UPDATE (ignored on SQLite). Use it inside a transaction.
func (b *Builder) LockForUpdate() *Builder {
	b.lock = "update"
	b.writer = true
	return b
}

// SkipLocked makes a FOR UPDATE skip rows other transactions have locked
// instead of waiting for them (FOR UPDATE SKIP LOCKED; PostgreSQL, MySQL 8 and
// MariaDB 10.6+). Queue workers use it to take different jobs.
func (b *Builder) SkipLocked() *Builder {
	b.LockForUpdate()
	b.lock = "update-skip"
	return b
}

// SharedLock adds FOR SHARE / LOCK IN SHARE MODE (ignored on SQLite).
func (b *Builder) SharedLock() *Builder {
	b.lock = "share"
	b.writer = true
	return b
}

// UseWriter sends a read query to the primary instead of a read replica.
func (b *Builder) UseWriter() *Builder {
	b.writer = true
	return b
}

func firstOr(s []string, def string) string {
	if len(s) > 0 && s[0] != "" {
		return s[0]
	}
	return def
}
