// Package schema creates and changes tables with Laravel-style blueprints:
//
//	s.Create("posts", func(t *schema.Blueprint) {
//		t.ID()
//		t.ForeignID("user_id").Constrained().CascadeOnDelete()
//		t.String("title")
//		t.Text("body")
//		t.Boolean("published").Default(false)
//		t.Timestamps()
//		t.SoftDeletes()
//	})
//
// Blueprints compile to the right DDL for PostgreSQL, MySQL and SQLite.
package schema

import (
	"strings"

	"github.com/isurutmv/cogwheel/internal/naming"
)

// Blueprint describes the columns and indexes of a table being created or changed.
type Blueprint struct {
	table    string
	create   bool
	columns  []*Column
	commands []*command

	// MySQL table options for Create. Defaults: InnoDB, utf8mb4, utf8mb4_unicode_ci.
	Engine    string
	Charset   string
	Collation string
}

// Column is a column definition. Its methods set modifiers and return the column.
type Column struct {
	bp         *Blueprint
	name       string
	kind       string
	length     int
	precision  int
	scale      int
	allowed    []string
	nullable   bool
	def        any
	hasDefault bool
	unsigned   bool
	primary    bool
	comment    string
	after      string
	first      bool
	change     bool
	useCurrent bool
	onUpdate   bool
}

type command struct {
	kind    string // index, unique, primary, foreign, dropColumn, renameColumn, dropIndex, dropPrimary, dropForeign
	name    string
	columns []string
	to      string
	fk      *ForeignKey
}

// Index is an index being created. Name overrides the conventional name.
type Index struct{ cmd *command }

// Name sets the index name.
func (i *Index) Name(name string) *Index {
	i.cmd.name = name
	return i
}

// ForeignKey is a foreign key constraint.
type ForeignKey struct {
	cmd        *command
	references []string
	on         string
	onDelete   string
	onUpdate   string
}

// References sets the referenced columns (default "id").
func (f *ForeignKey) References(columns ...string) *ForeignKey {
	f.references = columns
	return f
}

// On sets the referenced table.
func (f *ForeignKey) On(table string) *ForeignKey {
	f.on = table
	return f
}

// Name overrides the constraint name.
func (f *ForeignKey) Name(name string) *ForeignKey {
	f.cmd.name = name
	return f
}

// OnDelete sets the ON DELETE action: "cascade", "set null", "restrict" or "no action".
func (f *ForeignKey) OnDelete(action string) *ForeignKey {
	f.onDelete = action
	return f
}

// OnUpdate sets the ON UPDATE action.
func (f *ForeignKey) OnUpdate(action string) *ForeignKey {
	f.onUpdate = action
	return f
}

// CascadeOnDelete deletes child rows with their parent.
func (f *ForeignKey) CascadeOnDelete() *ForeignKey { return f.OnDelete("cascade") }

// RestrictOnDelete prevents deleting a parent that has children.
func (f *ForeignKey) RestrictOnDelete() *ForeignKey { return f.OnDelete("restrict") }

// NullOnDelete sets the column to NULL when the parent is deleted.
func (f *ForeignKey) NullOnDelete() *ForeignKey { return f.OnDelete("set null") }

// NoActionOnDelete leaves the decision to the database's default.
func (f *ForeignKey) NoActionOnDelete() *ForeignKey { return f.OnDelete("no action") }

// CascadeOnUpdate updates child rows when the parent key changes.
func (f *ForeignKey) CascadeOnUpdate() *ForeignKey { return f.OnUpdate("cascade") }

// RestrictOnUpdate prevents changing a referenced parent key.
func (f *ForeignKey) RestrictOnUpdate() *ForeignKey { return f.OnUpdate("restrict") }

func (t *Blueprint) add(kind, name string) *Column {
	c := &Column{bp: t, name: name, kind: kind}
	t.columns = append(t.columns, c)
	return c
}

func (t *Blueprint) addCommand(c *command) *command {
	t.commands = append(t.commands, c)
	return c
}

// ---- column types -------------------------------------------------------------

// ID adds an auto-incrementing big integer primary key named "id" (or name).
func (t *Blueprint) ID(name ...string) *Column { return t.BigIncrements(first(name, "id")) }

// Increments adds an auto-incrementing integer primary key.
func (t *Blueprint) Increments(name string) *Column { return t.add("increments", name) }

// BigIncrements adds an auto-incrementing big integer primary key.
func (t *Blueprint) BigIncrements(name string) *Column { return t.add("bigIncrements", name) }

// SmallIncrements adds an auto-incrementing small integer primary key.
func (t *Blueprint) SmallIncrements(name string) *Column { return t.add("smallIncrements", name) }

// String adds a VARCHAR column (length 255 by default).
func (t *Blueprint) String(name string, length ...int) *Column {
	c := t.add("string", name)
	c.length = firstInt(length, 255)
	return c
}

// Char adds a fixed-length CHAR column (length 255 by default).
func (t *Blueprint) Char(name string, length ...int) *Column {
	c := t.add("char", name)
	c.length = firstInt(length, 255)
	return c
}

// Text adds a TEXT column.
func (t *Blueprint) Text(name string) *Column { return t.add("text", name) }

// MediumText adds a MEDIUMTEXT column (TEXT outside MySQL).
func (t *Blueprint) MediumText(name string) *Column { return t.add("mediumText", name) }

// LongText adds a LONGTEXT column (TEXT outside MySQL).
func (t *Blueprint) LongText(name string) *Column { return t.add("longText", name) }

// Integer adds an INTEGER column.
func (t *Blueprint) Integer(name string) *Column { return t.add("integer", name) }

// TinyInteger adds a TINYINT column (SMALLINT on PostgreSQL).
func (t *Blueprint) TinyInteger(name string) *Column { return t.add("tinyInteger", name) }

// SmallInteger adds a SMALLINT column.
func (t *Blueprint) SmallInteger(name string) *Column { return t.add("smallInteger", name) }

// BigInteger adds a BIGINT column.
func (t *Blueprint) BigInteger(name string) *Column { return t.add("bigInteger", name) }

// UnsignedInteger adds an unsigned INTEGER column (signed outside MySQL).
func (t *Blueprint) UnsignedInteger(name string) *Column { return t.Integer(name).Unsigned() }

// UnsignedBigInteger adds an unsigned BIGINT column (signed outside MySQL).
func (t *Blueprint) UnsignedBigInteger(name string) *Column { return t.BigInteger(name).Unsigned() }

// Float adds a single-precision floating point column.
func (t *Blueprint) Float(name string) *Column { return t.add("float", name) }

// Double adds a double-precision floating point column.
func (t *Blueprint) Double(name string) *Column { return t.add("double", name) }

// Decimal adds a fixed-point DECIMAL(precision, scale) column (default 8, 2).
func (t *Blueprint) Decimal(name string, precisionScale ...int) *Column {
	c := t.add("decimal", name)
	c.precision, c.scale = 8, 2
	if len(precisionScale) > 0 {
		c.precision = precisionScale[0]
	}
	if len(precisionScale) > 1 {
		c.scale = precisionScale[1]
	}
	return c
}

// Boolean adds a boolean column (TINYINT(1) on MySQL and SQLite).
func (t *Blueprint) Boolean(name string) *Column { return t.add("boolean", name) }

// Date adds a DATE column.
func (t *Blueprint) Date(name string) *Column { return t.add("date", name) }

// DateTime adds a date and time column.
func (t *Blueprint) DateTime(name string) *Column { return t.add("dateTime", name) }

// Timestamp adds a timestamp column (second precision, stored as UTC).
func (t *Blueprint) Timestamp(name string) *Column { return t.add("timestamp", name) }

// Time adds a TIME column.
func (t *Blueprint) Time(name string) *Column { return t.add("time", name) }

// Timestamps adds created_at and updated_at. They are NOT NULL and default to the
// current time, so rows inserted outside the ORM are valid too.
func (t *Blueprint) Timestamps() {
	t.Timestamp("created_at").UseCurrent()
	t.Timestamp("updated_at").UseCurrent()
}

// NullableTimestamps adds nullable created_at and updated_at columns.
func (t *Blueprint) NullableTimestamps() {
	t.Timestamp("created_at").Nullable()
	t.Timestamp("updated_at").Nullable()
}

// SoftDeletes adds a nullable deleted_at timestamp (or name) for soft deletes.
func (t *Blueprint) SoftDeletes(name ...string) *Column {
	return t.Timestamp(first(name, "deleted_at")).Nullable()
}

// JSON adds a JSON column (TEXT on SQLite).
func (t *Blueprint) JSON(name string) *Column { return t.add("json", name) }

// JSONB adds a JSONB column on PostgreSQL (JSON on MySQL, TEXT on SQLite).
func (t *Blueprint) JSONB(name string) *Column { return t.add("jsonb", name) }

// Binary adds a binary column (BYTEA, BLOB).
func (t *Blueprint) Binary(name string) *Column { return t.add("binary", name) }

// UUID adds a UUID column (CHAR(36) on MySQL).
func (t *Blueprint) UUID(name string) *Column { return t.add("uuid", name) }

// ULID adds a CHAR(26) column for ULIDs.
func (t *Blueprint) ULID(name string) *Column { return t.add("ulid", name) }

// Enum adds a column restricted to the given values (an ENUM on MySQL, a CHECK
// constraint elsewhere).
func (t *Blueprint) Enum(name string, values ...string) *Column {
	c := t.add("enum", name)
	c.allowed = values
	return c
}

// ForeignID adds an unsigned BIGINT column for a foreign key. Chain Constrained
// to add the constraint: t.ForeignID("user_id").Constrained().
func (t *Blueprint) ForeignID(name string) *Column { return t.UnsignedBigInteger(name) }

// ForeignUUID adds a UUID column for a foreign key.
func (t *Blueprint) ForeignUUID(name string) *Column { return t.UUID(name) }

// Morphs adds {name}_id and {name}_type columns and an index, for polymorphic
// relations.
func (t *Blueprint) Morphs(name string) {
	t.String(name + "_type")
	t.UnsignedBigInteger(name + "_id")
	t.Index(name+"_type", name+"_id")
}

// NullableMorphs is Morphs with nullable columns.
func (t *Blueprint) NullableMorphs(name string) {
	t.String(name + "_type").Nullable()
	t.UnsignedBigInteger(name + "_id").Nullable()
	t.Index(name+"_type", name+"_id")
}

// RememberToken adds a nullable remember_token VARCHAR(100) column.
func (t *Blueprint) RememberToken() *Column { return t.String("remember_token", 100).Nullable() }

// ---- column modifiers -----------------------------------------------------------

// Nullable allows NULL (pass false to require a value again).
func (c *Column) Nullable(on ...bool) *Column {
	c.nullable = len(on) == 0 || on[0]
	return c
}

// Default sets a default value: a string, number, bool or database.Raw expression.
func (c *Column) Default(v any) *Column {
	c.def, c.hasDefault = v, true
	return c
}

// UseCurrent defaults a timestamp column to CURRENT_TIMESTAMP.
func (c *Column) UseCurrent() *Column {
	c.useCurrent = true
	return c
}

// UseCurrentOnUpdate sets the column to CURRENT_TIMESTAMP on every update (MySQL only).
func (c *Column) UseCurrentOnUpdate() *Column {
	c.onUpdate = true
	return c
}

// Unsigned makes an integer column unsigned (MySQL only).
func (c *Column) Unsigned() *Column {
	c.unsigned = true
	return c
}

// Primary makes the column the primary key.
func (c *Column) Primary() *Column {
	c.primary = true
	return c
}

// Unique adds a unique index on the column.
func (c *Column) Unique() *Column {
	c.bp.Unique(c.name)
	return c
}

// Index adds an index on the column.
func (c *Column) Index() *Column {
	c.bp.Index(c.name)
	return c
}

// Comment sets a column comment (MySQL and PostgreSQL).
func (c *Column) Comment(s string) *Column {
	c.comment = s
	return c
}

// After places a new column after another one (MySQL only).
func (c *Column) After(column string) *Column {
	c.after = column
	return c
}

// First places a new column first (MySQL only).
func (c *Column) First() *Column {
	c.first = true
	return c
}

// Change modifies an existing column instead of adding one (not supported on SQLite).
func (c *Column) Change() *Column {
	c.change = true
	return c
}

// Constrained adds a foreign key to table (default: the plural of the column name
// without "_id", so "user_id" references "users") on column "id".
func (c *Column) Constrained(table ...string) *ForeignKey {
	t := first(table, "")
	if t == "" {
		t = naming.Plural(strings.TrimSuffix(c.name, "_id"))
	}
	return c.bp.Foreign(c.name).References("id").On(t)
}

// References adds a foreign key referencing column; chain On to name the table.
func (c *Column) References(column string) *ForeignKey {
	return c.bp.Foreign(c.name).References(column)
}

// ---- indexes and commands -------------------------------------------------------

// Primary sets a (composite) primary key.
func (t *Blueprint) Primary(columns ...string) *Index {
	return &Index{t.addCommand(&command{kind: "primary", columns: columns})}
}

// Unique adds a unique index.
func (t *Blueprint) Unique(columns ...string) *Index {
	return &Index{t.addCommand(&command{kind: "unique", columns: columns})}
}

// Index adds an index.
func (t *Blueprint) Index(columns ...string) *Index {
	return &Index{t.addCommand(&command{kind: "index", columns: columns})}
}

// Foreign adds a foreign key on columns; chain References and On.
func (t *Blueprint) Foreign(columns ...string) *ForeignKey {
	fk := &ForeignKey{references: []string{"id"}}
	fk.cmd = t.addCommand(&command{kind: "foreign", columns: columns, fk: fk})
	return fk
}

// DropColumn drops columns.
func (t *Blueprint) DropColumn(columns ...string) {
	t.addCommand(&command{kind: "dropColumn", columns: columns})
}

// RenameColumn renames a column.
func (t *Blueprint) RenameColumn(from, to string) {
	t.addCommand(&command{kind: "renameColumn", columns: []string{from}, to: to})
}

// DropTimestamps drops created_at and updated_at.
func (t *Blueprint) DropTimestamps() { t.DropColumn("created_at", "updated_at") }

// DropSoftDeletes drops deleted_at (or name).
func (t *Blueprint) DropSoftDeletes(name ...string) { t.DropColumn(first(name, "deleted_at")) }

// DropIndex drops an index, given its name ("posts_title_index") or the indexed
// columns ("title").
func (t *Blueprint) DropIndex(nameOrColumns ...string) {
	t.addCommand(&command{kind: "dropIndex", name: t.resolveName("index", nameOrColumns)})
}

// DropUnique drops a unique index, by name or columns.
func (t *Blueprint) DropUnique(nameOrColumns ...string) {
	t.addCommand(&command{kind: "dropIndex", name: t.resolveName("unique", nameOrColumns)})
}

// DropPrimary drops the primary key.
func (t *Blueprint) DropPrimary() { t.addCommand(&command{kind: "dropPrimary"}) }

// DropForeign drops a foreign key, by name ("posts_user_id_foreign") or columns
// ("user_id").
func (t *Blueprint) DropForeign(nameOrColumns ...string) {
	t.addCommand(&command{kind: "dropForeign", name: t.resolveName("foreign", nameOrColumns)})
}

// DropConstrainedForeignID drops a foreign key and its column.
func (t *Blueprint) DropConstrainedForeignID(column string) {
	t.DropForeign(column)
	t.DropColumn(column)
}

func (t *Blueprint) resolveName(kind string, nameOrColumns []string) string {
	if len(nameOrColumns) == 1 {
		n := nameOrColumns[0]
		for _, suffix := range []string{"_index", "_unique", "_foreign", "_primary", "_pkey"} {
			if strings.HasSuffix(n, suffix) {
				return n
			}
		}
	}
	return indexName(t.table, kind, nameOrColumns)
}

// indexName builds the conventional name: {table}_{columns}_{kind}.
func indexName(table, kind string, columns []string) string {
	name := table + "_" + strings.Join(columns, "_") + "_" + kind
	return strings.ToLower(strings.NewReplacer("-", "_", ".", "_").Replace(name))
}

func first(s []string, def string) string {
	if len(s) > 0 && s[0] != "" {
		return s[0]
	}
	return def
}

func firstInt(n []int, def int) int {
	if len(n) > 0 && n[0] > 0 {
		return n[0]
	}
	return def
}
