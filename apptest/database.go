package apptest

import (
	"fmt"
	"sort"
	"strings"
)

// Row is a set of column values to look for in a table. A nil value matches
// NULL.
type Row map[string]any

func (a *App) countRows(table string, row Row) int64 {
	a.T.Helper()
	q := a.DB().Table(table)
	keys := make([]string, 0, len(row))
	for k := range row {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if row[k] == nil {
			q = q.WhereNull(k)
		} else {
			q = q.Where(k, row[k])
		}
	}
	n, err := q.Count(a)
	if err != nil {
		a.T.Fatalf("apptest: counting %s: %v", table, err)
	}
	return n
}

func describe(row Row) string {
	keys := make([]string, 0, len(row))
	for k := range row {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%v", k, row[k])
	}
	return strings.Join(parts, ", ")
}

// AssertDatabaseHas checks that a table has a row with these values.
func (a *App) AssertDatabaseHas(table string, row Row) *App {
	a.T.Helper()
	if a.countRows(table, row) == 0 {
		a.T.Fatalf("%s has no row with %s", table, describe(row))
	}
	return a
}

// AssertDatabaseMissing checks that a table has no row with these values.
func (a *App) AssertDatabaseMissing(table string, row Row) *App {
	a.T.Helper()
	if n := a.countRows(table, row); n > 0 {
		a.T.Fatalf("%s has %d rows with %s, want none", table, n, describe(row))
	}
	return a
}

// AssertDatabaseCount checks how many rows a table has.
func (a *App) AssertDatabaseCount(table string, n int) *App {
	a.T.Helper()
	if got := a.countRows(table, nil); got != int64(n) {
		a.T.Fatalf("%s has %d rows, want %d", table, got, n)
	}
	return a
}

// AssertDatabaseEmpty checks that a table has no rows.
func (a *App) AssertDatabaseEmpty(table string) *App {
	a.T.Helper()
	return a.AssertDatabaseCount(table, 0)
}
