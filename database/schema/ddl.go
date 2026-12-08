package schema

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/database"
)

// ddl compiles a blueprint into statements for one driver.
type ddl struct {
	g      *database.Grammar
	driver string
	bp     *Blueprint
}

func (d *ddl) q(name string) string { return d.g.Quote(name) }

func (d *ddl) columnList(cols []string) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = d.q(c)
	}
	return strings.Join(out, ", ")
}

func isIncrement(c *Column) bool {
	return c.kind == "increments" || c.kind == "bigIncrements" || c.kind == "smallIncrements"
}

func (d *ddl) columnType(c *Column) (string, error) {
	pg, my := d.driver == database.Postgres, d.driver == database.MySQL
	pick := func(postgres, mysql, sqlite string) string {
		switch {
		case pg:
			return postgres
		case my:
			return mysql
		}
		return sqlite
	}
	switch c.kind {
	case "increments":
		return pick("serial", "int unsigned", "integer"), nil
	case "bigIncrements":
		return pick("bigserial", "bigint unsigned", "integer"), nil
	case "smallIncrements":
		return pick("smallserial", "smallint unsigned", "integer"), nil
	case "string":
		n := strconv.Itoa(c.length)
		return pick("varchar("+n+")", "varchar("+n+")", "varchar"), nil
	case "char":
		n := strconv.Itoa(c.length)
		return pick("char("+n+")", "char("+n+")", "varchar"), nil
	case "text":
		return "text", nil
	case "mediumText":
		return pick("text", "mediumtext", "text"), nil
	case "longText":
		return pick("text", "longtext", "text"), nil
	case "integer":
		return d.unsigned(c, pick("integer", "int", "integer")), nil
	case "tinyInteger":
		return d.unsigned(c, pick("smallint", "tinyint", "integer")), nil
	case "smallInteger":
		return d.unsigned(c, pick("smallint", "smallint", "integer")), nil
	case "bigInteger":
		return d.unsigned(c, pick("bigint", "bigint", "integer")), nil
	case "float":
		return pick("real", "float", "float"), nil
	case "double":
		return pick("double precision", "double", "double"), nil
	case "decimal":
		ps := fmt.Sprintf("(%d, %d)", c.precision, c.scale)
		return d.unsigned(c, pick("decimal"+ps, "decimal"+ps, "numeric")), nil
	case "boolean":
		return pick("boolean", "tinyint(1)", "tinyint(1)"), nil
	case "date":
		return "date", nil
	case "dateTime":
		return pick("timestamp(0) without time zone", "datetime", "datetime"), nil
	case "timestamp":
		return pick("timestamp(0) without time zone", "timestamp", "datetime"), nil
	case "time":
		return pick("time(0) without time zone", "time", "time"), nil
	case "json":
		return pick("json", "json", "text"), nil
	case "jsonb":
		return pick("jsonb", "json", "text"), nil
	case "binary":
		return pick("bytea", "blob", "blob"), nil
	case "uuid":
		return pick("uuid", "char(36)", "varchar"), nil
	case "ulid":
		return pick("char(26)", "char(26)", "varchar"), nil
	case "enum":
		if len(c.allowed) == 0 {
			return "", fmt.Errorf("schema: enum column %q has no values", c.name)
		}
		vals := make([]string, len(c.allowed))
		for i, v := range c.allowed {
			vals[i] = d.g.QuoteString(v)
		}
		list := strings.Join(vals, ", ")
		if my {
			return "enum(" + list + ")", nil
		}
		return pick("varchar(255)", "", "varchar") + " check (" + d.q(c.name) + " in (" + list + "))", nil
	}
	return "", fmt.Errorf("schema: unknown column type %q", c.kind)
}

func (d *ddl) unsigned(c *Column, typ string) string {
	if c.unsigned && d.driver == database.MySQL {
		return typ + " unsigned"
	}
	return typ
}

func (d *ddl) defaultSQL(v any) string {
	switch x := v.(type) {
	case database.Expression:
		return x.SQL
	case bool:
		if d.driver == database.Postgres {
			return strconv.FormatBool(x)
		}
		if x {
			return "1"
		}
		return "0"
	case string:
		return d.g.QuoteString(x)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprint(x)
	case time.Time:
		return d.g.QuoteString(x.UTC().Format("2006-01-02 15:04:05"))
	case nil:
		return "null"
	}
	return d.g.QuoteString(fmt.Sprint(v))
}

// columnDef renders "name type modifiers". inline primary keys are handled by
// the caller for non-increment columns.
func (d *ddl) columnDef(c *Column) (string, error) {
	typ, err := d.columnType(c)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(d.q(c.name) + " " + typ)
	if isIncrement(c) {
		switch d.driver {
		case database.Postgres:
			b.WriteString(" primary key")
		case database.MySQL:
			b.WriteString(" not null auto_increment primary key")
		default:
			b.WriteString(" primary key autoincrement not null")
		}
		return b.String(), nil
	}
	if c.nullable {
		b.WriteString(" null")
	} else {
		b.WriteString(" not null")
	}
	switch {
	case c.hasDefault:
		b.WriteString(" default " + d.defaultSQL(c.def))
	case c.useCurrent:
		b.WriteString(" default CURRENT_TIMESTAMP")
	}
	if d.driver == database.MySQL {
		if c.onUpdate {
			b.WriteString(" on update CURRENT_TIMESTAMP")
		}
		if c.comment != "" {
			b.WriteString(" comment " + d.g.QuoteString(c.comment))
		}
		if c.after != "" && !d.bp.create {
			b.WriteString(" after " + d.q(c.after))
		}
		if c.first && !d.bp.create {
			b.WriteString(" first")
		}
	}
	return b.String(), nil
}

func (d *ddl) fkClause(fk *ForeignKey, name string) string {
	s := "constraint " + d.q(name) + " foreign key (" + d.columnList(fk.cmd.columns) + ") references " +
		d.q(fk.on) + " (" + d.columnList(fk.references) + ")"
	if fk.onDelete != "" {
		s += " on delete " + fk.onDelete
	}
	if fk.onUpdate != "" {
		s += " on update " + fk.onUpdate
	}
	return s
}

func (d *ddl) name(cmd *command) string {
	if cmd.name != "" {
		return cmd.name
	}
	return indexName(d.bp.table, cmd.kind, cmd.columns)
}

func validAction(a string) bool {
	switch strings.ToLower(a) {
	case "", "cascade", "set null", "restrict", "no action", "set default":
		return true
	}
	return false
}

func (d *ddl) checkFK(fk *ForeignKey) error {
	if fk.on == "" {
		return fmt.Errorf("schema: foreign key on %s(%s) needs a table (call On or Constrained)", d.bp.table, strings.Join(fk.cmd.columns, ", "))
	}
	if !validAction(fk.onDelete) || !validAction(fk.onUpdate) {
		return fmt.Errorf("schema: invalid foreign key action %q / %q", fk.onDelete, fk.onUpdate)
	}
	return nil
}

func (d *ddl) indexStmt(cmd *command) string {
	kw := "create index "
	if cmd.kind == "unique" {
		kw = "create unique index "
	}
	return kw + d.q(d.name(cmd)) + " on " + d.q(d.bp.table) + " (" + d.columnList(cmd.columns) + ")"
}

func (d *ddl) comments(cols []*Column) []string {
	if d.driver != database.Postgres {
		return nil
	}
	var out []string
	for _, c := range cols {
		if c.comment != "" {
			out = append(out, "comment on column "+d.q(d.bp.table+"."+c.name)+" is "+d.g.QuoteString(c.comment))
		}
	}
	return out
}

// createStatements compiles a Create blueprint.
func (d *ddl) createStatements() ([]string, error) {
	t := d.bp
	if len(t.columns) == 0 {
		return nil, fmt.Errorf("schema: table %q has no columns", t.table)
	}
	var defs, primary []string
	for _, c := range t.columns {
		if c.change {
			return nil, fmt.Errorf("schema: Change() is only valid in Table(), not Create()")
		}
		def, err := d.columnDef(c)
		if err != nil {
			return nil, err
		}
		defs = append(defs, def)
		if c.primary && !isIncrement(c) {
			primary = append(primary, c.name)
		}
	}
	var after []string
	for _, cmd := range t.commands {
		switch cmd.kind {
		case "primary":
			primary = append(primary, cmd.columns...)
		case "foreign":
			if err := d.checkFK(cmd.fk); err != nil {
				return nil, err
			}
			defs = append(defs, d.fkClause(cmd.fk, d.name(cmd)))
		case "index", "unique":
			after = append(after, d.indexStmt(cmd))
		default:
			return nil, fmt.Errorf("schema: %s is not valid when creating a table", cmd.kind)
		}
	}
	if len(primary) > 0 {
		defs = append(defs, "primary key ("+d.columnList(primary)+")")
	}
	stmt := "create table " + d.q(t.table) + " (" + strings.Join(defs, ", ") + ")"
	if d.driver == database.MySQL {
		stmt += " engine = " + or(t.Engine, "InnoDB") +
			" default character set " + or(t.Charset, "utf8mb4") +
			" collate " + or(t.Collation, "utf8mb4_unicode_ci")
	}
	out := append([]string{stmt}, after...)
	return append(out, d.comments(t.columns)...), nil
}

// alterStatements compiles a Table blueprint.
func (d *ddl) alterStatements() ([]string, error) {
	t := d.bp
	table := d.q(t.table)
	var out []string
	inlineFK := map[*command]bool{}

	for _, c := range t.columns {
		if c.change {
			stmts, err := d.changeColumn(c)
			if err != nil {
				return nil, err
			}
			out = append(out, stmts...)
			continue
		}
		def, err := d.columnDef(c)
		if err != nil {
			return nil, err
		}
		if d.driver == database.SQLite {
			// SQLite can't add constraints later, but accepts REFERENCES on new columns.
			for _, cmd := range t.commands {
				if cmd.kind == "foreign" && len(cmd.columns) == 1 && cmd.columns[0] == c.name {
					if err := d.checkFK(cmd.fk); err != nil {
						return nil, err
					}
					def += " references " + d.q(cmd.fk.on) + " (" + d.columnList(cmd.fk.references) + ")"
					if cmd.fk.onDelete != "" {
						def += " on delete " + cmd.fk.onDelete
					}
					if cmd.fk.onUpdate != "" {
						def += " on update " + cmd.fk.onUpdate
					}
					inlineFK[cmd] = true
				}
			}
			if c.primary {
				return nil, fmt.Errorf("schema: SQLite can't add a primary key column to an existing table")
			}
		}
		if d.driver == database.MySQL {
			out = append(out, "alter table "+table+" add "+def)
		} else {
			out = append(out, "alter table "+table+" add column "+def)
		}
		if c.primary && !isIncrement(c) {
			out = append(out, "alter table "+table+" add primary key ("+d.q(c.name)+")")
		}
	}

	for _, cmd := range t.commands {
		switch cmd.kind {
		case "index", "unique":
			out = append(out, d.indexStmt(cmd))
		case "primary":
			if d.driver == database.SQLite {
				return nil, fmt.Errorf("schema: SQLite can't add a primary key to an existing table")
			}
			out = append(out, "alter table "+table+" add primary key ("+d.columnList(cmd.columns)+")")
		case "foreign":
			if inlineFK[cmd] {
				continue
			}
			if d.driver == database.SQLite {
				return nil, fmt.Errorf("schema: SQLite can't add a foreign key to an existing column; add it when creating the table")
			}
			if err := d.checkFK(cmd.fk); err != nil {
				return nil, err
			}
			out = append(out, "alter table "+table+" add "+d.fkClause(cmd.fk, d.name(cmd)))
		case "renameColumn":
			out = append(out, "alter table "+table+" rename column "+d.q(cmd.columns[0])+" to "+d.q(cmd.to))
		case "dropColumn":
			if d.driver == database.SQLite {
				for _, c := range cmd.columns {
					out = append(out, "alter table "+table+" drop column "+d.q(c))
				}
				continue
			}
			parts := make([]string, len(cmd.columns))
			for i, c := range cmd.columns {
				parts[i] = "drop column " + d.q(c)
			}
			out = append(out, "alter table "+table+" "+strings.Join(parts, ", "))
		case "dropIndex":
			if d.driver == database.MySQL {
				out = append(out, "alter table "+table+" drop index "+d.q(cmd.name))
			} else {
				out = append(out, "drop index "+d.q(cmd.name))
			}
		case "dropPrimary":
			switch d.driver {
			case database.Postgres:
				out = append(out, "alter table "+table+" drop constraint "+d.q(t.table+"_pkey"))
			case database.MySQL:
				out = append(out, "alter table "+table+" drop primary key")
			default:
				return nil, fmt.Errorf("schema: SQLite can't drop a primary key")
			}
		case "dropForeign":
			switch d.driver {
			case database.Postgres:
				out = append(out, "alter table "+table+" drop constraint "+d.q(cmd.name))
			case database.MySQL:
				out = append(out, "alter table "+table+" drop foreign key "+d.q(cmd.name))
			default:
				return nil, fmt.Errorf("schema: SQLite can't drop a foreign key; recreate the table instead")
			}
		}
	}
	return append(out, d.comments(t.columns)...), nil
}

func (d *ddl) changeColumn(c *Column) ([]string, error) {
	table := d.q(d.bp.table)
	switch d.driver {
	case database.MySQL:
		def, err := d.columnDef(c)
		if err != nil {
			return nil, err
		}
		return []string{"alter table " + table + " modify " + def}, nil
	case database.Postgres:
		typ, err := d.columnType(c)
		if err != nil {
			return nil, err
		}
		col := d.q(c.name)
		parts := []string{"alter column " + col + " type " + typ + " using " + col + "::" + typ}
		if c.nullable {
			parts = append(parts, "alter column "+col+" drop not null")
		} else {
			parts = append(parts, "alter column "+col+" set not null")
		}
		switch {
		case c.hasDefault:
			parts = append(parts, "alter column "+col+" set default "+d.defaultSQL(c.def))
		case c.useCurrent:
			parts = append(parts, "alter column "+col+" set default CURRENT_TIMESTAMP")
		default:
			parts = append(parts, "alter column "+col+" drop default")
		}
		return []string{"alter table " + table + " " + strings.Join(parts, ", ")}, nil
	}
	return nil, fmt.Errorf("schema: SQLite can't change column %q; create a new table and copy the data", c.name)
}

func or(s, def string) string {
	if s != "" {
		return s
	}
	return def
}
