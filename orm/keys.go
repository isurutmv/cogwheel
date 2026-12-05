package orm

import (
	"database/sql/driver"
	"math"
	"reflect"
	"time"
)

// normKey makes key values comparable across Go types, so an int64 primary key
// matches an int foreign key and a *int64 matches an int64.
func normKey(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case int64, string, bool, float64, time.Time:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case int16:
		return int64(x)
	case int8:
		return int64(x)
	case uint8:
		return int64(x)
	case uint16:
		return int64(x)
	case uint32:
		return int64(x)
	case uint:
		if uint64(x) <= math.MaxInt64 {
			return int64(x)
		}
		return uint64(x)
	case uint64:
		if x <= math.MaxInt64 {
			return int64(x)
		}
		return x
	case []byte:
		return string(x)
	case driver.Valuer:
		val, err := x.Value()
		if err != nil {
			return nil
		}
		return normKey(val)
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		return normKey(rv.Elem().Interface())
	}
	return v
}

// isZero reports whether a key value is unset.
func isZero(v any) bool {
	k := normKey(v)
	switch x := k.(type) {
	case nil:
		return true
	case int64:
		return x == 0
	case uint64:
		return x == 0
	case string:
		return x == ""
	}
	return reflect.ValueOf(k).IsZero()
}

// setTime stores t in a time field reached through its pointer.
func setTime(p any, t time.Time) {
	switch f := p.(type) {
	case *time.Time:
		*f = t
	case **time.Time:
		v := t
		*f = &v
	default:
		if s, ok := p.(interface{ Scan(any) error }); ok {
			_ = s.Scan(t)
		}
	}
}

// clearTime sets a nullable time field to nil.
func clearTime(p any) {
	switch f := p.(type) {
	case **time.Time:
		*f = nil
	case *time.Time:
		*f = time.Time{}
	default:
		if s, ok := p.(interface{ Scan(any) error }); ok {
			_ = s.Scan(nil)
		}
	}
}

// timeIsZero reports whether a time field is unset.
func timeIsZero(p any) bool {
	switch f := p.(type) {
	case *time.Time:
		return f.IsZero()
	case **time.Time:
		return *f == nil || (*f).IsZero()
	}
	return isZero(reflect.ValueOf(p).Elem().Interface())
}

// setInt stores an auto-increment id in an integer key field.
func setInt(p any, id int64) bool {
	switch f := p.(type) {
	case *int64:
		*f = id
	case *int:
		*f = int(id)
	case *int32:
		if id < math.MinInt32 || id > math.MaxInt32 {
			return false
		}
		*f = int32(id)
	case *uint64:
		if id < 0 {
			return false
		}
		*f = uint64(id)
	case *uint:
		if id < 0 {
			return false
		}
		*f = uint(id)
	case *uint32:
		if id < 0 || id > math.MaxUint32 {
			return false
		}
		*f = uint32(id)
	default:
		rv := reflect.ValueOf(p)
		if rv.Kind() != reflect.Pointer || !rv.Elem().CanInt() {
			return false
		}
		rv.Elem().SetInt(id)
	}
	return true
}
