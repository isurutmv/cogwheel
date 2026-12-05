package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"sort"
)

func (b *Builder) conn() (*DB, error) {
	if b.err != nil {
		return nil, b.err
	}
	if b.db == nil {
		return nil, errors.New("database: builder has no connection (create it with db.Table)")
	}
	return b.db, nil
}

// Rows runs the SELECT and returns the raw rows; the caller must close them.
func (b *Builder) Rows(ctx context.Context) (*sql.Rows, error) {
	db, err := b.conn()
	if err != nil {
		return nil, err
	}
	query, args, err := b.ToSQL()
	if err != nil {
		return nil, err
	}
	return db.query(ctx, b.writer, query, args)
}

// Get runs the query and returns all rows as maps.
func (b *Builder) Get(ctx context.Context) ([]Map, error) {
	rows, err := b.Rows(ctx)
	if err != nil {
		return nil, err
	}
	return scanMaps(rows)
}

// Scan runs the query and scans the result into dest; see DB.Scan.
func (b *Builder) Scan(ctx context.Context, dest any) error {
	rows, err := b.Rows(ctx)
	if err != nil {
		return err
	}
	return scanInto(rows, dest)
}

// First returns the first row, or ErrNotFound.
func (b *Builder) First(ctx context.Context) (Map, error) {
	rows, err := b.Clone().Limit(1).Get(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return rows[0], nil
}

// Find returns the row whose "id" (or the given column) equals id, or ErrNotFound.
func (b *Builder) Find(ctx context.Context, id any, column ...string) (Map, error) {
	return b.Clone().Where(firstOr(column, "id"), id).First(ctx)
}

// Value returns one column of the first row, or ErrNotFound.
func (b *Builder) Value(ctx context.Context, column string) (any, error) {
	row, err := b.Clone().Select(column).First(ctx)
	if err != nil {
		return nil, err
	}
	for _, v := range row {
		return v, nil
	}
	return nil, ErrNotFound
}

// Pluck returns one column from every row.
func (b *Builder) Pluck(ctx context.Context, column string) ([]any, error) {
	rows, err := b.Clone().Select(column).Get(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(rows))
	for i, r := range rows {
		for _, v := range r {
			out[i] = v
		}
	}
	return out, nil
}

// Exists reports whether the query matches any row.
func (b *Builder) Exists(ctx context.Context) (bool, error) {
	db, err := b.conn()
	if err != nil {
		return false, err
	}
	query, args, err := b.compileExists()
	if err != nil {
		return false, err
	}
	var ok bool
	err = db.queryRow(ctx, b.writer, query, args).Scan(&ok)
	return ok, err
}

// DoesntExist reports whether the query matches no rows.
func (b *Builder) DoesntExist(ctx context.Context) (bool, error) {
	ok, err := b.Exists(ctx)
	return !ok, err
}

func (b *Builder) aggregate(ctx context.Context, fn, column string, dest any) error {
	db, err := b.conn()
	if err != nil {
		return err
	}
	query, args, err := b.compileAggregate(fn, column)
	if err != nil {
		return err
	}
	return db.queryRow(ctx, b.writer, query, args).Scan(dest)
}

// Count returns the number of matching rows (or non-null values of column).
func (b *Builder) Count(ctx context.Context, column ...string) (int64, error) {
	var n int64
	err := b.aggregate(ctx, "COUNT", firstOr(column, "*"), &n)
	return n, err
}

// Sum returns the sum of column (0 when no rows match).
func (b *Builder) Sum(ctx context.Context, column string) (float64, error) {
	var v sql.NullFloat64
	err := b.aggregate(ctx, "SUM", column, &v)
	return v.Float64, err
}

// Avg returns the average of column (0 when no rows match).
func (b *Builder) Avg(ctx context.Context, column string) (float64, error) {
	var v sql.NullFloat64
	err := b.aggregate(ctx, "AVG", column, &v)
	return v.Float64, err
}

// Min returns the smallest value of column (nil when no rows match).
func (b *Builder) Min(ctx context.Context, column string) (any, error) {
	var v any
	err := b.aggregate(ctx, "MIN", column, &v)
	return normalize(v, nil), err
}

// Max returns the largest value of column (nil when no rows match).
func (b *Builder) Max(ctx context.Context, column string) (any, error) {
	var v any
	err := b.aggregate(ctx, "MAX", column, &v)
	return normalize(v, nil), err
}

// Paginate returns one page of rows and the total count. page is 1-based;
// perPage defaults to 15.
func (b *Builder) Paginate(ctx context.Context, page, perPage int) (*Page[Map], error) {
	page, perPage = normalizePage(page, perPage)
	counter := b.Clone()
	counter.orders, counter.limit, counter.offset = nil, -1, -1
	total, err := counter.Count(ctx)
	if err != nil {
		return nil, err
	}
	items := []Map{}
	if total > int64((page-1)*perPage) {
		if items, err = b.Clone().ForPage(page, perPage).Get(ctx); err != nil {
			return nil, err
		}
	}
	return NewPage(items, total, page, perPage), nil
}

func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 15
	}
	return page, perPage
}

// Chunk calls fn with pages of size rows until the rows run out or fn returns an
// error (return ErrStop to stop early without one). The query must have an
// ORDER BY so pages are stable. Prefer ChunkByID when fn modifies the rows.
func (b *Builder) Chunk(ctx context.Context, size int, fn func(rows []Map) error) error {
	if len(b.orders) == 0 {
		return errors.New("database: Chunk needs an ORDER BY clause (or use ChunkByID)")
	}
	if size < 1 {
		return fmt.Errorf("database: invalid chunk size %d", size)
	}
	for page := 1; ; page++ {
		rows, err := b.Clone().ForPage(page, size).Get(ctx)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		if err := fn(rows); err != nil {
			if errors.Is(err, ErrStop) {
				return nil
			}
			return err
		}
		if len(rows) < size {
			return nil
		}
	}
}

// ChunkByID pages through rows by an increasing column (usually the primary
// key), which stays correct even when fn updates or deletes the rows it gets.
func (b *Builder) ChunkByID(ctx context.Context, size int, column string, fn func(rows []Map) error) error {
	if size < 1 {
		return fmt.Errorf("database: invalid chunk size %d", size)
	}
	key := column
	if i := lastDot(key); i >= 0 {
		key = key[i+1:]
	}
	var last any
	for {
		q := b.Clone().Reorder().OrderBy(column).Limit(size)
		if last != nil {
			q.Where(column, ">", last)
		}
		rows, err := q.Get(ctx)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		last = rows[len(rows)-1][key]
		if last == nil {
			return fmt.Errorf("database: ChunkByID: column %q missing from results", key)
		}
		if err := fn(rows); err != nil {
			if errors.Is(err, ErrStop) {
				return nil
			}
			return err
		}
		if len(rows) < size {
			return nil
		}
	}
}

func lastDot(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '.' {
			return i
		}
	}
	return -1
}

// Cursor streams rows one at a time without loading them all into memory:
//
//	for row, err := range db.Table("events").OrderBy("id").Cursor(ctx) {
//		if err != nil { return err }
//		...
//	}
//
// The connection stays busy until the loop ends.
func (b *Builder) Cursor(ctx context.Context) iter.Seq2[Map, error] {
	return func(yield func(Map, error) bool) {
		rows, err := b.Rows(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			yield(nil, err)
			return
		}
		types, _ := rows.ColumnTypes()
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		for rows.Next() {
			if err := rows.Scan(ptrs...); err != nil {
				yield(nil, err)
				return
			}
			m := make(Map, len(cols))
			for i, c := range cols {
				var ct *sql.ColumnType
				if i < len(types) {
					ct = types[i]
				}
				m[c] = normalize(vals[i], ct)
			}
			if !yield(m, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(nil, err)
		}
	}
}

// ---- writes -----------------------------------------------------------------

// rowsToColumns turns maps into a sorted column list and value rows. Every row
// must have the same keys.
func rowsToColumns(rows []Map) ([]string, [][]any, error) {
	if len(rows) == 0 {
		return nil, nil, errors.New("database: insert with no rows")
	}
	cols := make([]string, 0, len(rows[0]))
	for k := range rows[0] {
		cols = append(cols, k)
	}
	sort.Strings(cols)
	values := make([][]any, len(rows))
	for r, row := range rows {
		if len(row) != len(cols) {
			return nil, nil, fmt.Errorf("database: insert row %d has different columns than row 0", r)
		}
		vals := make([]any, len(cols))
		for i, c := range cols {
			v, ok := row[c]
			if !ok {
				return nil, nil, fmt.Errorf("database: insert row %d is missing column %q", r, c)
			}
			vals[i] = v
		}
		values[r] = vals
	}
	return cols, values, nil
}

func (b *Builder) run(ctx context.Context, query string, args []any, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	db, err := b.conn()
	if err != nil {
		return 0, err
	}
	res, err := db.exec(ctx, query, args)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Insert inserts one or more rows. All rows must have the same columns.
func (b *Builder) Insert(ctx context.Context, rows ...Map) error {
	cols, values, err := rowsToColumns(rows)
	if err != nil {
		return err
	}
	query, args, err := b.compileInsert(cols, values, insertPlain, nil, nil, "")
	_, err = b.run(ctx, query, args, err)
	return err
}

// InsertGetID inserts a row and returns its auto-increment id. idColumn defaults
// to "id" (PostgreSQL needs it for RETURNING).
func (b *Builder) InsertGetID(ctx context.Context, row Map, idColumn ...string) (int64, error) {
	db, err := b.conn()
	if err != nil {
		return 0, err
	}
	var cols []string
	var values [][]any
	if len(row) > 0 {
		if cols, values, err = rowsToColumns([]Map{row}); err != nil {
			return 0, err
		}
	}
	if db.g.driver == Postgres {
		query, args, err := b.compileInsert(cols, values, insertPlain, nil, nil, firstOr(idColumn, "id"))
		if err != nil {
			return 0, err
		}
		if rec := pretending(ctx); rec != nil {
			rec(query, args)
			return 0, nil
		}
		var id int64
		err = db.queryRow(ctx, true, query, args).Scan(&id)
		return id, err
	}
	query, args, err := b.compileInsert(cols, values, insertPlain, nil, nil, "")
	if err != nil {
		return 0, err
	}
	res, err := db.exec(ctx, query, args)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// InsertOrIgnore inserts rows, skipping rows that violate a unique constraint,
// and returns the number inserted.
func (b *Builder) InsertOrIgnore(ctx context.Context, rows ...Map) (int64, error) {
	cols, values, err := rowsToColumns(rows)
	if err != nil {
		return 0, err
	}
	query, args, err := b.compileInsert(cols, values, insertIgnore, nil, nil, "")
	return b.run(ctx, query, args, err)
}

// Upsert inserts rows, updating the update columns of rows that conflict on
// uniqueBy (which needs a unique index; MySQL uses the table's unique keys).
// With no update columns, every inserted column except uniqueBy is updated.
// The returned count is driver-specific.
func (b *Builder) Upsert(ctx context.Context, rows []Map, uniqueBy []string, update ...string) (int64, error) {
	cols, values, err := rowsToColumns(rows)
	if err != nil {
		return 0, err
	}
	if len(uniqueBy) == 0 {
		return 0, errors.New("database: Upsert needs uniqueBy columns")
	}
	if len(update) == 0 {
		for _, c := range cols {
			if !contains(uniqueBy, c) {
				update = append(update, c)
			}
		}
	}
	mode := insertUpsert
	if len(update) == 0 {
		mode = insertIgnore
	}
	query, args, err := b.compileInsert(cols, values, mode, uniqueBy, update, "")
	return b.run(ctx, query, args, err)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Update sets columns on the matching rows and returns how many changed.
// Values may be Expressions: database.Map{"views": database.Raw("views + 1")}.
func (b *Builder) Update(ctx context.Context, values Map) (int64, error) {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sets := make([]Assignment, len(keys))
	for i, k := range keys {
		sets[i] = Set(k, values[k])
	}
	return b.UpdateSets(ctx, sets...)
}

// UpdateSets is Update with ordered assignments (used by the ORM's typed columns).
func (b *Builder) UpdateSets(ctx context.Context, sets ...Assignment) (int64, error) {
	query, args, err := b.compileUpdate(sets)
	return b.run(ctx, query, args, err)
}

// Increment adds amount to column on the matching rows.
func (b *Builder) Increment(ctx context.Context, column string, amount any) (int64, error) {
	return b.UpdateSets(ctx, Set(column, Raw(b.grammar().Quote(column)+" + ?", amount)))
}

// Decrement subtracts amount from column on the matching rows.
func (b *Builder) Decrement(ctx context.Context, column string, amount any) (int64, error) {
	return b.UpdateSets(ctx, Set(column, Raw(b.grammar().Quote(column)+" - ?", amount)))
}

// Delete deletes the matching rows and returns how many were deleted. Without
// conditions it deletes every row.
func (b *Builder) Delete(ctx context.Context) (int64, error) {
	query, args, err := b.compileDelete()
	return b.run(ctx, query, args, err)
}

// Truncate removes every row and resets auto-increment counters.
func (b *Builder) Truncate(ctx context.Context) error {
	db, err := b.conn()
	if err != nil {
		return err
	}
	g := db.g
	switch g.driver {
	case Postgres:
		_, err = db.exec(ctx, "TRUNCATE TABLE "+g.Quote(b.table)+" RESTART IDENTITY CASCADE", nil)
	case MySQL:
		_, err = db.exec(ctx, "TRUNCATE TABLE "+g.Quote(b.table), nil)
	default:
		if _, err = db.exec(ctx, "DELETE FROM "+g.Quote(b.table), nil); err == nil {
			// sqlite_sequence only exists once a table uses AUTOINCREMENT.
			_, _ = db.exec(ctx, "DELETE FROM sqlite_sequence WHERE name = ?", []any{b.table})
		}
	}
	return err
}
