package database

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

type compiler struct {
	g    *Grammar
	sb   strings.Builder
	args []any
	err  error
}

func (c *compiler) w(s string)        { c.sb.WriteString(s) }
func (c *compiler) ident(name string) { c.g.writeQuoted(&c.sb, name) }

func (c *compiler) fail(format string, args ...any) {
	if c.err == nil {
		c.err = fmt.Errorf("database: "+format, args...)
	}
}

// finish rebinds placeholders for the driver.
func (c *compiler) finish() (string, []any, error) {
	if c.err != nil {
		return "", nil, c.err
	}
	return c.g.Rebind(c.sb.String()), c.args, nil
}

// value writes a placeholder, an Expression or a subquery.
func (c *compiler) value(v any) {
	switch x := v.(type) {
	case Expression:
		c.w(x.SQL)
		c.args = append(c.args, x.Args...)
	case *Expression:
		c.w(x.SQL)
		c.args = append(c.args, x.Args...)
	case *Builder:
		c.w("(")
		c.selectStmt(x)
		c.w(")")
	default:
		c.w("?")
		c.args = append(c.args, v)
	}
}

func (c *compiler) column(v any) {
	switch x := v.(type) {
	case string:
		c.ident(x)
	case Expression:
		c.w(x.SQL)
		c.args = append(c.args, x.Args...)
	default:
		c.fail("unsupported column type %T", v)
	}
}

func (c *compiler) selectStmt(b *Builder) {
	if b.err != nil {
		c.fail("%v", b.err)
		return
	}
	c.w("SELECT ")
	if b.distinct {
		c.w("DISTINCT ")
	}
	if len(b.columns) == 0 {
		c.w("*")
	}
	for i, col := range b.columns {
		if i > 0 {
			c.w(", ")
		}
		c.column(col)
	}
	c.from(b)
	c.joins(b)
	c.where(b.wheres)
	if len(b.groups) > 0 {
		c.w(" GROUP BY ")
		for i, g := range b.groups {
			if i > 0 {
				c.w(", ")
			}
			c.column(g)
		}
	}
	if len(b.havings) > 0 {
		c.w(" HAVING ")
		c.conds(b.havings)
	}
	c.orderBy(b.orders)
	c.limitOffset(b.limit, b.offset)
	switch {
	case b.lock == "update" && c.g.driver != SQLite:
		c.w(" FOR UPDATE")
	case b.lock == "update-skip" && c.g.driver != SQLite:
		c.w(" FOR UPDATE SKIP LOCKED")
	case b.lock == "share" && c.g.driver == MySQL:
		c.w(" LOCK IN SHARE MODE")
	case b.lock == "share" && c.g.driver == Postgres:
		c.w(" FOR SHARE")
	}
}

func (c *compiler) from(b *Builder) {
	if b.table == "" {
		c.fail("query has no table")
		return
	}
	c.w(" FROM ")
	c.ident(b.table)
}

func (c *compiler) joins(b *Builder) {
	for _, j := range b.joins {
		c.w(" " + j.kind + " JOIN ")
		c.ident(j.table)
		if len(j.conds) > 0 {
			c.w(" ON ")
			c.conds(j.conds)
		}
	}
}

func (c *compiler) where(conds []Condition) {
	if len(conds) > 0 {
		c.w(" WHERE ")
		c.conds(conds)
	}
}

func (c *compiler) orderBy(orders []Order) {
	if len(orders) == 0 {
		return
	}
	c.w(" ORDER BY ")
	for i, o := range orders {
		if i > 0 {
			c.w(", ")
		}
		switch {
		case o.expr != nil && o.expr.SQL == "\x00random":
			c.w(c.g.random())
		case o.expr != nil:
			c.value(*o.expr)
		default:
			c.ident(o.Column)
			if o.Desc {
				c.w(" DESC")
			} else {
				c.w(" ASC")
			}
		}
	}
}

func (c *compiler) limitOffset(limit, offset int) {
	if limit >= 0 {
		c.w(" LIMIT " + strconv.Itoa(limit))
	} else if offset > 0 {
		switch c.g.driver {
		case MySQL:
			c.w(" LIMIT 18446744073709551615")
		case SQLite:
			c.w(" LIMIT -1")
		}
	}
	if offset > 0 {
		c.w(" OFFSET " + strconv.Itoa(offset))
	}
}

func (c *compiler) conds(list []Condition) {
	for i, cond := range list {
		if i > 0 {
			if cond.or {
				c.w(" OR ")
			} else {
				c.w(" AND ")
			}
		}
		c.cond(cond)
	}
}

func (c *compiler) condColumn(x Condition) {
	if x.colExpr != nil {
		c.value(*x.colExpr)
		return
	}
	if x.column == "" {
		c.fail("condition has no column")
		return
	}
	c.ident(x.column)
}

func (c *compiler) cond(x Condition) {
	switch x.kind {
	case condBasic:
		op, ok := c.g.operator(x.op)
		if !ok {
			c.fail("invalid operator %q", x.op)
			return
		}
		if x.not {
			c.w("NOT ")
		}
		if x.value == nil {
			switch op {
			case "=", "IS":
				c.condColumn(x)
				c.w(" IS NULL")
				return
			case "!=", "<>", "IS NOT":
				c.condColumn(x)
				c.w(" IS NOT NULL")
				return
			}
		}
		if isSlice(x.value) {
			c.cond(Condition{kind: condIn, column: x.column, colExpr: x.colExpr, values: []any{x.value},
				not: x.not != (op == "!=" || op == "<>")})
			return
		}
		c.condColumn(x)
		c.w(" " + op + " ")
		c.value(x.value)
		if x.escape != 0 && x.escape != '\'' && x.escape != '\\' {
			c.w(" ESCAPE '" + string(x.escape) + "'")
		}
	case condIn:
		if len(x.values) == 1 {
			if sub, ok := x.values[0].(*Builder); ok {
				c.condColumn(x)
				if x.not {
					c.w(" NOT IN (")
				} else {
					c.w(" IN (")
				}
				c.selectStmt(sub)
				c.w(")")
				return
			}
		}
		values := flatten(x.values)
		if len(values) == 0 {
			if x.not {
				c.w("1 = 1")
			} else {
				c.w("0 = 1")
			}
			return
		}
		c.condColumn(x)
		if x.not {
			c.w(" NOT IN (")
		} else {
			c.w(" IN (")
		}
		for i, v := range values {
			if i > 0 {
				c.w(", ")
			}
			c.value(v)
		}
		c.w(")")
	case condNull:
		c.condColumn(x)
		if x.not {
			c.w(" IS NOT NULL")
		} else {
			c.w(" IS NULL")
		}
	case condBetween:
		c.condColumn(x)
		if x.not {
			c.w(" NOT")
		}
		c.w(" BETWEEN ")
		c.value(x.values[0])
		c.w(" AND ")
		c.value(x.values[1])
	case condColumn:
		op, ok := c.g.operator(x.op)
		if !ok {
			c.fail("invalid operator %q", x.op)
			return
		}
		if x.not {
			c.w("NOT ")
		}
		c.ident(x.column)
		c.w(" " + op + " ")
		c.ident(x.value.(string))
	case condRaw:
		if x.not {
			c.w("NOT ")
		}
		c.w("(" + x.sql + ")")
		c.args = append(c.args, x.args...)
	case condGroup:
		if len(x.group) == 0 {
			if x.not {
				c.w("0 = 1")
			} else {
				c.w("1 = 1")
			}
			return
		}
		if x.not {
			c.w("NOT ")
		}
		c.w("(")
		c.conds(x.group)
		c.w(")")
	case condExists:
		if x.not {
			c.w("NOT ")
		}
		c.w("EXISTS (")
		c.selectStmt(x.sub)
		c.w(")")
	}
}

// isSlice reports whether v is a slice or array other than []byte.
func isSlice(v any) bool {
	if v == nil {
		return false
	}
	switch v.(type) {
	case []byte, string:
		return false
	}
	k := reflect.TypeOf(v).Kind()
	return k == reflect.Slice || k == reflect.Array
}

// flatten expands slice arguments: (1, []int{2, 3}) -> (1, 2, 3).
func flatten(values []any) []any {
	needs := false
	for _, v := range values {
		if isSlice(v) {
			needs = true
			break
		}
	}
	if !needs {
		return values
	}
	out := make([]any, 0, len(values))
	for _, v := range values {
		if !isSlice(v) {
			out = append(out, v)
			continue
		}
		rv := reflect.ValueOf(v)
		for i := 0; i < rv.Len(); i++ {
			out = append(out, rv.Index(i).Interface())
		}
	}
	return out
}

// ---- statements ---------------------------------------------------------------

func (b *Builder) grammar() *Grammar {
	if b.db != nil {
		return b.db.g
	}
	return sqliteGrammar
}

// ToSQL compiles the SELECT statement without running it.
func (b *Builder) ToSQL() (string, []any, error) {
	c := &compiler{g: b.grammar()}
	c.selectStmt(b)
	return c.finish()
}

func (b *Builder) compileAggregate(fn, column string) (string, []any, error) {
	c := &compiler{g: b.grammar()}
	wrap := len(b.groups) > 0 || b.limit >= 0 || b.offset > 0 || (b.distinct && column == "*")
	if wrap {
		inner := b.Clone()
		inner.orders = nil
		c.w("SELECT " + fn + "(")
		if column == "*" {
			c.w("*")
		} else {
			c.ident(column)
		}
		c.w(") AS aggregate FROM (")
		c.selectStmt(inner)
		c.w(") AS cogwheel_aggregate")
		return c.finish()
	}
	c.w("SELECT " + fn + "(")
	switch {
	case column == "*":
		c.w("*")
	case b.distinct:
		c.w("DISTINCT ")
		c.ident(column)
	default:
		c.ident(column)
	}
	c.w(") AS aggregate")
	c.from(b)
	c.joins(b)
	c.where(b.wheres)
	return c.finish()
}

func (b *Builder) compileExists() (string, []any, error) {
	c := &compiler{g: b.grammar()}
	c.w("SELECT EXISTS(")
	inner := b.Clone()
	inner.orders = nil
	c.selectStmt(inner)
	c.w(") AS ")
	c.ident("exists")
	return c.finish()
}

// insertMode selects INSERT variants.
type insertMode int

const (
	insertPlain insertMode = iota
	insertIgnore
	insertUpsert
)

func (b *Builder) compileInsert(columns []string, rows [][]any, mode insertMode, uniqueBy, update []string, returning string) (string, []any, error) {
	c := &compiler{g: b.grammar()}
	if b.err != nil {
		return "", nil, b.err
	}
	switch {
	case mode == insertIgnore && c.g.driver == MySQL:
		c.w("INSERT IGNORE INTO ")
	case mode == insertIgnore && c.g.driver == SQLite:
		c.w("INSERT OR IGNORE INTO ")
	default:
		c.w("INSERT INTO ")
	}
	c.ident(b.table)
	if len(columns) == 0 {
		if c.g.driver == MySQL {
			c.w(" () VALUES ()")
		} else {
			c.w(" DEFAULT VALUES")
		}
	} else {
		c.w(" (")
		for i, col := range columns {
			if i > 0 {
				c.w(", ")
			}
			c.ident(col)
		}
		c.w(") VALUES ")
		for r, row := range rows {
			if r > 0 {
				c.w(", ")
			}
			c.w("(")
			for i, v := range row {
				if i > 0 {
					c.w(", ")
				}
				c.value(v)
			}
			c.w(")")
		}
	}
	switch {
	case mode == insertIgnore && c.g.driver == Postgres:
		c.w(" ON CONFLICT DO NOTHING")
	case mode == insertUpsert && c.g.driver == MySQL:
		c.w(" ON DUPLICATE KEY UPDATE ")
		for i, col := range update {
			if i > 0 {
				c.w(", ")
			}
			c.ident(col)
			c.w(" = VALUES(")
			c.ident(col)
			c.w(")")
		}
	case mode == insertUpsert:
		c.w(" ON CONFLICT (")
		for i, col := range uniqueBy {
			if i > 0 {
				c.w(", ")
			}
			c.ident(col)
		}
		c.w(") DO UPDATE SET ")
		for i, col := range update {
			if i > 0 {
				c.w(", ")
			}
			c.ident(col)
			c.w(" = ")
			c.ident("excluded." + col)
		}
	}
	if returning != "" {
		c.w(" RETURNING ")
		c.ident(returning)
	}
	return c.finish()
}

func (b *Builder) checkMutation(verb string) error {
	if b.err != nil {
		return b.err
	}
	if len(b.joins) > 0 {
		return fmt.Errorf("database: %s with joins is not supported; filter with WhereIn and a subquery", verb)
	}
	if b.offset > 0 || ((b.limit >= 0 || len(b.orders) > 0) && b.grammar().driver != MySQL) {
		return fmt.Errorf("database: %s with limit, offset or order by is only supported on MySQL; filter by primary key instead", verb)
	}
	return nil
}

func (b *Builder) compileUpdate(sets []Assignment) (string, []any, error) {
	if err := b.checkMutation("update"); err != nil {
		return "", nil, err
	}
	if len(sets) == 0 {
		return "", nil, fmt.Errorf("database: update with no columns")
	}
	c := &compiler{g: b.grammar()}
	c.w("UPDATE ")
	c.ident(b.table)
	c.w(" SET ")
	for i, s := range sets {
		if i > 0 {
			c.w(", ")
		}
		c.ident(s.Column)
		c.w(" = ")
		c.value(s.Value)
	}
	c.where(b.wheres)
	if c.g.driver == MySQL {
		c.orderBy(b.orders)
		if b.limit >= 0 {
			c.w(" LIMIT " + strconv.Itoa(b.limit))
		}
	}
	return c.finish()
}

func (b *Builder) compileDelete() (string, []any, error) {
	if err := b.checkMutation("delete"); err != nil {
		return "", nil, err
	}
	c := &compiler{g: b.grammar()}
	c.w("DELETE FROM ")
	c.ident(b.table)
	c.where(b.wheres)
	if c.g.driver == MySQL {
		c.orderBy(b.orders)
		if b.limit >= 0 {
			c.w(" LIMIT " + strconv.Itoa(b.limit))
		}
	}
	return c.finish()
}
