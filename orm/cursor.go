package orm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/database"
)

type cursorError struct{}

func (cursorError) Error() string   { return errBadCursor.Error() }
func (cursorError) StatusCode() int { return 400 }
func (cursorError) Unwrap() error   { return errBadCursor }

type cursorValue struct {
	I *string  `json:"i,omitempty"`
	S *string  `json:"s,omitempty"`
	F *float64 `json:"f,omitempty"`
	B *bool    `json:"b,omitempty"`
	T *string  `json:"t,omitempty"`
	N bool     `json:"n,omitempty"`
}

type cursorData struct {
	Prev bool          `json:"p,omitempty"`
	Vals []cursorValue `json:"v"`
}

func encodeCursor(prev bool, vals []any) string {
	d := cursorData{Prev: prev}
	for _, v := range vals {
		var cv cursorValue
		switch x := normKey(v).(type) {
		case nil:
			cv.N = true
		case int64:
			s := strconv.FormatInt(x, 10)
			cv.I = &s
		case uint64:
			s := strconv.FormatUint(x, 10)
			cv.I = &s
		case string:
			cv.S = &x
		case float64:
			cv.F = &x
		case bool:
			cv.B = &x
		case time.Time:
			s := x.UTC().Format(time.RFC3339Nano)
			cv.T = &s
		default:
			s := fmt.Sprint(x)
			cv.S = &s
		}
		d.Vals = append(d.Vals, cv)
	}
	b, _ := json.Marshal(d)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string, want int) (cursorData, []any, error) {
	var d cursorData
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(b, &d) != nil || len(d.Vals) != want {
		return d, nil, cursorError{}
	}
	vals := make([]any, len(d.Vals))
	for i, cv := range d.Vals {
		switch {
		case cv.N:
			vals[i] = nil
		case cv.I != nil:
			n, err := strconv.ParseInt(*cv.I, 10, 64)
			if err != nil {
				return d, nil, cursorError{}
			}
			vals[i] = n
		case cv.S != nil:
			vals[i] = *cv.S
		case cv.F != nil:
			vals[i] = *cv.F
		case cv.B != nil:
			vals[i] = *cv.B
		case cv.T != nil:
			t, err := time.Parse(time.RFC3339Nano, *cv.T)
			if err != nil {
				return d, nil, cursorError{}
			}
			vals[i] = t
		default:
			return d, nil, cursorError{}
		}
	}
	return d, vals, nil
}

// CursorPaginate returns perPage models after (or before) cursor, ordered by the
// query's OrderBy columns plus the primary key. Unlike Paginate it doesn't count
// rows and stays fast and stable on large, changing tables. Pass the page's
// NextCursor or PrevCursor back to move; an empty cursor starts at the beginning.
// Order columns must be model columns that are never NULL.
func (q *Query[T]) CursorPaginate(ctx context.Context, perPage int, cursor string) (*database.CursorPage[*T], error) {
	if perPage < 1 {
		perPage = 15
	}
	pk := q.t.s.PrimaryKey
	type orderCol struct {
		name  string // bare column name
		idx   int
		desc  bool
		qname string
	}
	var cols []orderCol
	for _, o := range q.orders {
		name := o.Column
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i+1:]
		}
		idx, ok := q.t.index[name]
		if !ok || name == "" {
			return nil, fmt.Errorf("orm: CursorPaginate can only order by %s columns, got %q", q.t.s.Table, o.Column)
		}
		cols = append(cols, orderCol{name, idx, o.Desc, q.t.qualified(name)})
	}
	if !slices.ContainsFunc(cols, func(c orderCol) bool { return c.name == pk }) {
		desc := len(cols) > 0 && cols[len(cols)-1].desc
		cols = append(cols, orderCol{pk, q.t.pk, desc, q.t.qualified(pk)})
	}

	b, err := q.build()
	if err != nil {
		return nil, err
	}
	b.Reorder()
	prev := false
	if cursor != "" {
		d, vals, err := decodeCursor(cursor, len(cols))
		if err != nil {
			return nil, err
		}
		prev = d.Prev
		var or []database.Condition
		for i, c := range cols {
			var and []database.Condition
			for j := 0; j < i; j++ {
				and = append(and, database.Eq(cols[j].qname, vals[j]))
			}
			op := ">"
			if c.desc != prev {
				op = "<"
			}
			and = append(and, database.Cmp(c.qname, op, vals[i]))
			or = append(or, database.And(and...))
		}
		b.Where(database.Or(or...))
	}
	for _, c := range cols {
		if c.desc != prev {
			b.OrderByDesc(c.qname)
		} else {
			b.OrderBy(c.qname)
		}
	}
	models, err := q.fetch(ctx, b.Limit(perPage+1))
	if err != nil {
		return nil, err
	}
	more := len(models) > perPage
	if more {
		models = models[:perPage]
	}
	if prev {
		slices.Reverse(models)
	}
	page := &database.CursorPage[*T]{Items: models, PerPage: perPage}
	if len(models) == 0 {
		return page, nil
	}
	valuesOf := func(m *T) []any {
		all := q.t.s.Values(m)
		out := make([]any, len(cols))
		for i, c := range cols {
			out[i] = all[c.idx]
		}
		return out
	}
	if (!prev && more) || prev {
		page.NextCursor = encodeCursor(false, valuesOf(models[len(models)-1]))
	}
	if (!prev && cursor != "") || (prev && more) {
		page.PrevCursor = encodeCursor(true, valuesOf(models[0]))
	}
	return page, nil
}
