package ormgen

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/isurutmv/cogwheel/internal/naming"
)

// Result lists what Generate did.
type Result struct {
	Models    []string
	Written   []string // files created or changed
	Removed   []string // stale generated files deleted
	Unchanged int
}

// Generate writes a <model>_gen.go file for each model in dir.
func Generate(dir string) (*Result, error) {
	pkg, models, err := parsePackage(dir)
	if err != nil {
		return nil, err
	}
	files, err := render(pkg, models)
	if err != nil {
		return nil, err
	}
	res := &Result{}
	for _, m := range models {
		res.Models = append(res.Models, m.Name)
	}
	keep := map[string]bool{}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		keep[name] = true
		path := filepath.Join(dir, name)
		old, _ := os.ReadFile(path)
		if bytes.Equal(old, files[name]) {
			res.Unchanged++
			continue
		}
		if err := os.WriteFile(path, files[name], 0o644); err != nil {
			return nil, err
		}
		res.Written = append(res.Written, path)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), "_gen.go") || keep[e.Name()] {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if b, err := os.ReadFile(path); err == nil && bytes.HasPrefix(b, []byte(header)) {
			if err := os.Remove(path); err == nil {
				res.Removed = append(res.Removed, path)
			}
		}
	}
	return res, nil
}

// Render returns the generated files for dir without writing them.
func Render(dir string) (map[string][]byte, error) {
	pkg, models, err := parsePackage(dir)
	if err != nil {
		return nil, err
	}
	return render(pkg, models)
}

var reserved = map[string]bool{
	"Table": true, "Query": true, "On": true, "Where": true, "With": true, "Find": true, "All": true,
	"Count": true, "Paginate": true, "Load": true, "Create": true, "Insert": true, "Save": true,
	"Delete": true, "ForceDelete": true, "Restore": true, "Refresh": true, "FirstOrCreate": true,
	"UpdateOrCreate": true, "Key": true, "TableName": true, "Schema": true, "SoftDeletes": true,
	"AddGlobalScope": true,
}

func tableVar(m *model) string { return "cogwheel" + m.Name + "Table" }

func publicVar(m *model) string {
	p := naming.Plural(m.Name)
	if p == m.Name {
		p += "Records"
	}
	return p
}

func memberName(name, suffix string) string {
	if reserved[name] {
		return name + suffix
	}
	return name
}

func render(pkg string, models []*model) (map[string][]byte, error) {
	byName := map[string]*model{}
	for _, m := range models {
		byName[m.Name] = m
	}
	var errs errorList
	out := map[string][]byte{}
	for _, m := range models {
		src, err := renderModel(pkg, m, byName)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		formatted, ferr := format.Source(src)
		if ferr != nil {
			return nil, fmt.Errorf("ormgen: format %s: %w\n%s", m.Name, ferr, src)
		}
		out[naming.Snake(m.Name)+"_gen.go"] = formatted
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return out, nil
}

func (m *model) col(name string) *column {
	for _, c := range m.Columns {
		if c.Column == name {
			return c
		}
	}
	return nil
}

// columnType returns the typed column declaration and constructor.
func columnType(c *column) (decl, ctor string) {
	base := strings.TrimPrefix(c.Type, "*")
	switch base {
	case "sql.NullString", "sql.Null[string]":
		base = "string"
	case "sql.NullBool", "sql.Null[bool]":
		base = "bool"
	case "sql.NullTime", "sql.Null[time.Time]":
		base = "time.Time"
	case "sql.NullInt64":
		base = "int64"
	case "sql.NullInt32":
		base = "int32"
	case "sql.NullInt16":
		base = "int16"
	case "sql.NullByte":
		base = "byte"
	case "sql.NullFloat64":
		base = "float64"
	}
	if strings.HasPrefix(base, "sql.Null[") {
		base = strings.TrimSuffix(strings.TrimPrefix(base, "sql.Null["), "]")
	}
	switch base {
	case "string":
		return "orm.StringColumn", "orm.NewStringColumn"
	case "bool":
		return "orm.BoolColumn", "orm.NewBoolColumn"
	case "time.Time":
		return "orm.TimeColumn", "orm.NewTimeColumn"
	}
	return "orm.Column[" + base + "]", "orm.NewColumn[" + base + "]"
}

// assign renders code storing src (of type srcType) into dst (of type dstType),
// or "" when the types can't be converted simply.
func assign(dst, dstType, src, srcType string) string {
	switch {
	case dstType == srcType:
		return dst + " = " + src
	case dstType == "*"+srcType:
		return "v := " + src + "; " + dst + " = &v"
	case isIntType(dstType) && isIntType(srcType):
		return dst + " = " + dstType + "(" + src + ")"
	case strings.HasPrefix(dstType, "*") && isIntType(dstType[1:]) && isIntType(srcType):
		return "v := " + dstType[1:] + "(" + src + "); " + dst + " = &v"
	}
	return ""
}

func renderModel(pkg string, m *model, models map[string]*model) ([]byte, error) {
	var b strings.Builder
	imports := map[string]string{"orm": ormPath}
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	pos := func(r *relation) string { return r.pos.String() }

	var body strings.Builder
	bw := func(format string, args ...any) { fmt.Fprintf(&body, format, args...) }

	// Typed table struct.
	bw("// %sTable is the typed table for %s. Its fields are %s's columns and\n// relations; use the %s variable.\n", m.Name, m.Name, m.Name, publicVar(m))
	bw("type %sTable struct {\n\t*orm.Table[%s]\n\n", m.Name, m.Name)
	for _, c := range m.Columns {
		decl, _ := columnType(c)
		collectImports(c.expr, decl, m.imports, imports)
		bw("\t%s %s\n", memberName(c.Name, "Column"), decl)
	}
	if len(m.Relations) > 0 {
		bw("\n")
	}
	var inits []string
	for _, r := range m.Relations {
		code, err := relationCode(m, r, models)
		if err != nil {
			return nil, fmt.Errorf("%s: %s.%s: %w", pos(r), m.Name, r.Field, err)
		}
		inits = append(inits, code.init)
		bw("\t%s %s\n", memberName(r.Field, "Relation"), code.decl)
	}
	bw("}\n\n")

	// Schema.
	tv := tableVar(m)
	bw("var %s = orm.NewTable(orm.Schema[%s]{\n", tv, m.Name)
	bw("\tTable: %q,\n", m.Table)
	if m.Connection != "" {
		bw("\tConnection: %q,\n", m.Connection)
	}
	bw("\tPrimaryKey: %q,\n", m.PK)
	bw("\tAutoIncrement: %v,\n", m.AutoInc)
	cols := make([]string, len(m.Columns))
	ptrs := make([]string, len(m.Columns))
	vals := make([]string, len(m.Columns))
	for i, c := range m.Columns {
		cols[i] = fmt.Sprintf("%q", c.Column)
		ptrs[i] = "&m." + c.Field
		vals[i] = "m." + c.Field
	}
	bw("\tColumns: []string{%s},\n", strings.Join(cols, ", "))
	bw("\tFields: func(m *%s) []any {\n\t\treturn []any{%s}\n\t},\n", m.Name, strings.Join(ptrs, ", "))
	bw("\tValues: func(m *%s) []any {\n\t\treturn []any{%s}\n\t},\n", m.Name, strings.Join(vals, ", "))
	bw("})\n\n")

	// Public variable.
	bw("// %s queries and saves %s models.\n", publicVar(m), m.Name)
	bw("var %s = %sTable{\n\tTable: %s,\n", publicVar(m), m.Name, tv)
	for _, c := range m.Columns {
		_, ctor := columnType(c)
		bw("\t%s: %s(%q, %q),\n", memberName(c.Name, "Column"), ctor, m.Table, c.Column)
	}
	for i, r := range m.Relations {
		bw("\t%s: %s,\n", memberName(r.Field, "Relation"), inits[i])
	}
	bw("}\n")

	w("%s\n\npackage %s\n\n", header, pkg)
	paths := make([]string, 0, len(imports))
	for alias, path := range imports {
		line := fmt.Sprintf("%q", path)
		if alias != path[strings.LastIndex(path, "/")+1:] {
			line = alias + " " + line
		}
		paths = append(paths, line)
	}
	slices.Sort(paths)
	w("import (\n\t%s\n)\n\n", strings.Join(paths, "\n\t"))
	b.WriteString(body.String())
	return []byte(b.String()), nil
}

// collectImports adds the packages a field type refers to, when the generated
// declaration decl mentions them.
func collectImports(e ast.Expr, decl string, from, into map[string]string) {
	if e == nil {
		return
	}
	ast.Inspect(e, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && strings.Contains(decl, id.Name+".") {
				if p, ok := from[id.Name]; ok {
					into[id.Name] = p
				}
			}
		}
		return true
	})
}

func relationCode(m *model, r *relation, models map[string]*model) (struct{ decl, init string }, error) {
	var out struct{ decl, init string }
	target := models[r.Target]
	setSingle := fmt.Sprintf("func(m *%s, r *%s) { m.%s = r }", m.Name, r.Target, r.Field)
	setMany := fmt.Sprintf("func(m *%s, rs []*%s) { m.%s = rs }", m.Name, r.Target, r.Field)
	if r.Slice && !r.PtrElem {
		setMany = fmt.Sprintf("func(m *%s, rs []*%s) { m.%s = orm.Deref(rs) }", m.Name, r.Target, r.Field)
	}
	tv, rtv := tableVar(m), ""
	if target != nil {
		rtv = tableVar(target)
	}
	parentKey := m.PK
	if v := r.Opts["localKey"]; v != "" {
		parentKey = v
	}

	switch r.Kind {
	case "belongsTo":
		fk := r.Opts["foreignKey"]
		if fk == "" {
			for _, cand := range []string{naming.Snake(r.Field) + "_id", naming.Snake(r.Target) + "_id"} {
				if m.col(cand) != nil {
					fk = cand
					break
				}
			}
		}
		fkCol := m.col(fk)
		if fkCol == nil {
			return out, fmt.Errorf("belongsTo: no foreign key column (tried %s_id and %s_id); set foreignKey:column", naming.Snake(r.Field), naming.Snake(r.Target))
		}
		owner := r.Opts["ownerKey"]
		if owner == "" {
			owner = target.PK
		}
		ownerCol := target.col(owner)
		if ownerCol == nil {
			return out, fmt.Errorf("belongsTo: %s has no column %q", r.Target, owner)
		}
		out.decl = fmt.Sprintf("*orm.BelongsTo[%s, %s]", m.Name, r.Target)
		assoc := ""
		if a := assign("m."+fkCol.Field, fkCol.Type, "r."+ownerCol.Field, ownerCol.Type); a != "" {
			assoc = fmt.Sprintf("\n\t\tAssociate: func(m *%s, r *%s) { %s },", m.Name, r.Target, a)
		}
		out.init = fmt.Sprintf("orm.NewBelongsTo(%s, %s, orm.BelongsToDef[%s, %s]{\n\t\tName: %q,\n\t\tForeignKey: %q,\n\t\tOwnerKey: %q,\n\t\tSet: %s,%s\n\t})",
			tv, rtv, m.Name, r.Target, r.Field, fk, owner, setSingle, assoc)

	case "hasOne", "hasMany":
		fk := r.Opts["foreignKey"]
		if fk == "" {
			fk = naming.Snake(m.Name) + "_id"
		}
		fkCol := target.col(fk)
		if fkCol == nil {
			return out, fmt.Errorf("%s: %s has no column %q; set foreignKey:column", r.Kind, r.Target, fk)
		}
		localCol := m.col(parentKey)
		if localCol == nil {
			return out, fmt.Errorf("%s: %s has no column %q", r.Kind, m.Name, parentKey)
		}
		link := ""
		if a := assign("c."+fkCol.Field, fkCol.Type, "m."+localCol.Field, localCol.Type); a != "" {
			link = fmt.Sprintf("\n\t\tLink: func(c *%s, m *%s) { %s },", r.Target, m.Name, a)
		}
		if r.Kind == "hasOne" {
			out.decl = fmt.Sprintf("*orm.HasOne[%s, %s]", m.Name, r.Target)
			out.init = fmt.Sprintf("orm.NewHasOne(%s, %s, orm.HasOneDef[%s, %s]{\n\t\tName: %q,\n\t\tForeignKey: %q,\n\t\tLocalKey: %q,\n\t\tSet: %s,%s\n\t})",
				tv, rtv, m.Name, r.Target, r.Field, fk, parentKey, setSingle, link)
		} else {
			out.decl = fmt.Sprintf("*orm.HasMany[%s, %s]", m.Name, r.Target)
			out.init = fmt.Sprintf("orm.NewHasMany(%s, %s, orm.HasManyDef[%s, %s]{\n\t\tName: %q,\n\t\tForeignKey: %q,\n\t\tLocalKey: %q,\n\t\tSet: %s,%s\n\t})",
				tv, rtv, m.Name, r.Target, r.Field, fk, parentKey, setMany, link)
		}

	case "manyToMany":
		a, b := naming.Snake(m.Name), naming.Snake(r.Target)
		pivot := r.Opts["pivot"]
		if pivot == "" {
			pair := []string{a, b}
			sort.Strings(pair)
			pivot = pair[0] + "_" + pair[1]
		}
		fpk, rpk := r.Opts["pivotForeignKey"], r.Opts["pivotRelatedKey"]
		if fpk == "" {
			fpk = a + "_id"
		}
		if rpk == "" {
			rpk = b + "_id"
		}
		relatedKey := r.Opts["relatedKey"]
		if relatedKey == "" {
			relatedKey = target.PK
		}
		out.decl = fmt.Sprintf("*orm.ManyToMany[%s, %s]", m.Name, r.Target)
		out.init = fmt.Sprintf("orm.NewManyToMany(%s, %s, orm.ManyToManyDef[%s, %s]{\n\t\tName: %q,\n\t\tPivot: %q,\n\t\tForeignPivotKey: %q,\n\t\tRelatedPivotKey: %q,\n\t\tParentKey: %q,\n\t\tRelatedKey: %q,\n\t\tSet: %s,\n\t})",
			tv, rtv, m.Name, r.Target, r.Field, pivot, fpk, rpk, parentKey, relatedKey, setMany)

	case "morphMany", "morphOne":
		morph := r.Opts["morph"]
		idCol, typeCol := target.col(morph+"_id"), target.col(morph+"_type")
		if idCol == nil || typeCol == nil {
			return out, fmt.Errorf("%s: %s needs %s_id and %s_type columns", r.Kind, r.Target, morph, morph)
		}
		typ := r.Opts["type"]
		if typ == "" {
			typ = m.Table
		}
		localCol := m.col(parentKey)
		if localCol == nil {
			return out, fmt.Errorf("%s: %s has no column %q", r.Kind, m.Name, parentKey)
		}
		link := ""
		if a := assign("c."+idCol.Field, idCol.Type, "m."+localCol.Field, localCol.Type); a != "" {
			if t := assign("c."+typeCol.Field, typeCol.Type, fmt.Sprintf("%q", typ), "string"); t != "" {
				link = fmt.Sprintf("\n\t\tLink: func(c *%s, m *%s) { %s; %s },", r.Target, m.Name, a, t)
			}
		}
		def := fmt.Sprintf("orm.MorphDef[%s, %s]{\n\t\tName: %q,\n\t\tMorph: %q,\n\t\tType: %q,\n\t\tLocalKey: %q,%s\n\t}", m.Name, r.Target, r.Field, morph, typ, parentKey, link)
		if r.Kind == "morphMany" {
			out.decl = fmt.Sprintf("*orm.HasMany[%s, %s]", m.Name, r.Target)
			out.init = fmt.Sprintf("orm.NewMorphMany(%s, %s, %s, %s)", tv, rtv, def, setMany)
		} else {
			out.decl = fmt.Sprintf("*orm.HasOne[%s, %s]", m.Name, r.Target)
			out.init = fmt.Sprintf("orm.NewMorphOne(%s, %s, %s, %s)", tv, rtv, def, setSingle)
		}

	case "morphTo":
		morph := r.Opts["morph"]
		if morph == "" {
			morph = naming.Snake(r.Field)
		}
		if m.col(morph+"_id") == nil || m.col(morph+"_type") == nil {
			return out, fmt.Errorf("morphTo: %s needs %s_id and %s_type columns", m.Name, morph, morph)
		}
		// Targets: every model with a morphMany/morphOne naming this morph and this model.
		var targets []string
		names := make([]string, 0, len(models))
		for n := range models {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			other := models[n]
			for _, or := range other.Relations {
				if (or.Kind == "morphMany" || or.Kind == "morphOne") && or.Opts["morph"] == morph && or.Target == m.Name {
					typ := or.Opts["type"]
					if typ == "" {
						typ = other.Table
					}
					targets = append(targets, fmt.Sprintf("\t\t\torm.Target(%s, func(m *%s, r *%s) { m.%s = r }, %q),",
						tableVar(other), m.Name, other.Name, r.Field, typ))
					break
				}
			}
		}
		if len(targets) == 0 {
			return out, fmt.Errorf("morphTo: no model declares `orm:\"morphMany:%s\"` (or morphOne) for %s", morph, m.Name)
		}
		out.decl = fmt.Sprintf("*orm.MorphTo[%s]", m.Name)
		out.init = fmt.Sprintf("orm.NewMorphTo(%s, orm.MorphToDef[%s]{\n\t\tName: %q,\n\t\tMorph: %q,\n\t\tTargets: []orm.MorphTarget[%s]{\n%s\n\t\t},\n\t})",
			tv, m.Name, r.Field, morph, m.Name, strings.Join(targets, "\n"))
	}
	return out, nil
}

// Field is a column or relation of a model, as Describe reports it.
type Field struct {
	Go     string // Go field path from the model, e.g. "ID" or "Title"
	Column string // the column, or the relation's kind (belongsTo, hasMany...)
	Target string // a relation's model
	Many   bool   // a relation to many models
	Hidden bool   // tagged json:"-"
}

// Describe returns the columns and relations of the model named name in dir.
func Describe(dir, name string) (columns, relations []Field, err error) {
	_, models, err := parsePackage(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, m := range models {
		if m.Name != name {
			continue
		}
		for _, c := range m.Columns {
			columns = append(columns, Field{Go: c.Name, Column: c.Column, Hidden: c.Hidden})
		}
		for _, r := range m.Relations {
			relations = append(relations, Field{Go: r.Field, Column: r.Kind, Target: r.Target, Many: r.Slice})
		}
		return columns, relations, nil
	}
	return nil, nil, fmt.Errorf("no model %s in %s", name, dir)
}
