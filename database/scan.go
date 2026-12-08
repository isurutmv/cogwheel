package database

import (
	"database/sql"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/internal/naming"
)

// scanMaps reads every row into a Map and closes rows. Driver byte slices are
// converted to strings or numbers based on the column type, so results look the
// same on every driver.
func scanMaps(rows *sql.Rows) ([]Map, error) {
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	types, _ := rows.ColumnTypes()
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	out := []Map{}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(Map, len(cols))
		for i, c := range cols {
			var ct *sql.ColumnType
			if i < len(types) {
				ct = types[i]
			}
			m[c] = normalize(vals[i], ct)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// normalize converts []byte values from text protocols into Go values.
func normalize(v any, ct *sql.ColumnType) any {
	b, ok := v.([]byte)
	if !ok {
		return v
	}
	typ := ""
	if ct != nil {
		typ = strings.ToUpper(ct.DatabaseTypeName())
	}
	switch {
	case strings.Contains(typ, "BLOB"), strings.Contains(typ, "BINARY"), typ == "BYTEA", typ == "BIT":
		return b
	case strings.Contains(typ, "INT") && !strings.Contains(typ, "INTERVAL") && !strings.Contains(typ, "POINT"):
		if n, err := strconv.ParseInt(string(b), 10, 64); err == nil {
			return n
		}
		if n, err := strconv.ParseUint(string(b), 10, 64); err == nil {
			return n
		}
	case typ == "FLOAT", typ == "DOUBLE", typ == "REAL", typ == "FLOAT4", typ == "FLOAT8":
		if f, err := strconv.ParseFloat(string(b), 64); err == nil {
			return f
		}
	}
	return string(b)
}

var errNilDest = errors.New("database: Scan destination must be a non-nil pointer")

var (
	scannerType = reflect.TypeFor[sql.Scanner]()
	timeType    = reflect.TypeFor[time.Time]()
)

// scanInto scans rows into dest (see DB.Scan) and closes rows.
func scanInto(rows *sql.Rows, dest any) error {
	defer rows.Close()
	rv := reflect.ValueOf(dest)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errNilDest
	}
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	target := rv.Elem()
	switch {
	case target.Kind() == reflect.Slice && target.Type().Elem().Kind() != reflect.Uint8:
		elemType := target.Type().Elem()
		isPtr := elemType.Kind() == reflect.Pointer
		base := elemType
		if isPtr {
			base = elemType.Elem()
		}
		slice := reflect.MakeSlice(target.Type(), 0, 8)
		for rows.Next() {
			item := reflect.New(base)
			if err := scanValue(rows, cols, item); err != nil {
				return err
			}
			if isPtr {
				slice = reflect.Append(slice, item)
			} else {
				slice = reflect.Append(slice, item.Elem())
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		target.Set(slice)
		return nil
	default:
		if !rows.Next() {
			if err := rows.Err(); err != nil {
				return err
			}
			return ErrNotFound
		}
		if err := scanValue(rows, cols, rv); err != nil {
			return err
		}
		return rows.Err()
	}
}

// scanValue scans the current row into ptr (a pointer to a struct or scalar).
func scanValue(rows *sql.Rows, cols []string, ptr reflect.Value) error {
	t := ptr.Elem().Type()
	if !isStructTarget(t) {
		dest := make([]any, len(cols))
		dest[0] = ptr.Interface()
		for i := 1; i < len(cols); i++ {
			dest[i] = new(any)
		}
		return rows.Scan(dest...)
	}
	fields := structFields(t)
	elem := ptr.Elem()
	dest := make([]any, len(cols))
	for i, c := range cols {
		if idx, ok := fields[strings.ToLower(c)]; ok {
			dest[i] = elem.FieldByIndex(idx).Addr().Interface()
		} else {
			dest[i] = new(any)
		}
	}
	return rows.Scan(dest...)
}

func isStructTarget(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t != timeType && !reflect.PointerTo(t).Implements(scannerType)
}

var fieldCache sync.Map // reflect.Type -> map[string][]int

// structFields maps lower-cased column names to struct field indexes. Fields use
// their `db` tag, or their snake_case name; `db:"-"` skips a field. Embedded
// structs are flattened.
func structFields(t reflect.Type) map[string][]int {
	if m, ok := fieldCache.Load(t); ok {
		return m.(map[string][]int)
	}
	m := map[string][]int{}
	var walk func(t reflect.Type, prefix []int)
	walk = func(t reflect.Type, prefix []int) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("db")
			if tag == "-" {
				continue
			}
			idx := append(append([]int(nil), prefix...), i)
			if f.Anonymous && tag == "" {
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					continue // embedded pointers would need allocation
				}
				if isStructTarget(ft) {
					walk(ft, idx)
					continue
				}
			}
			if !f.IsExported() {
				continue
			}
			name := strings.Split(tag, ",")[0]
			if name == "" {
				name = naming.Snake(f.Name)
			}
			if _, dup := m[strings.ToLower(name)]; !dup {
				m[strings.ToLower(name)] = idx
			}
		}
	}
	walk(t, nil)
	fieldCache.Store(t, m)
	return m
}
