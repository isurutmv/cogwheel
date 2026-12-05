package database

import "encoding/json"

// Page is one page of results with the total count, as returned by Paginate.
// It marshals to JSON as {"data": [...], "meta": {...}}.
type Page[T any] struct {
	Items       []T
	Total       int64
	PerPage     int
	CurrentPage int
	LastPage    int
}

// NewPage builds a Page from items and the total row count.
func NewPage[T any](items []T, total int64, page, perPage int) *Page[T] {
	if items == nil {
		items = []T{}
	}
	last := int((total + int64(perPage) - 1) / int64(perPage))
	if last < 1 {
		last = 1
	}
	return &Page[T]{Items: items, Total: total, PerPage: perPage, CurrentPage: page, LastPage: last}
}

// HasMore reports whether there are pages after this one.
func (p *Page[T]) HasMore() bool { return p.CurrentPage < p.LastPage }

// From is the 1-based position of the first item on the page (0 when empty).
func (p *Page[T]) From() int {
	if len(p.Items) == 0 {
		return 0
	}
	return (p.CurrentPage-1)*p.PerPage + 1
}

// To is the position of the last item on the page (0 when empty).
func (p *Page[T]) To() int {
	if len(p.Items) == 0 {
		return 0
	}
	return p.From() + len(p.Items) - 1
}

// MarshalJSON renders {"data": [...], "meta": {...}}.
func (p *Page[T]) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Data []T `json:"data"`
		Meta any `json:"meta"`
	}{p.Items, struct {
		CurrentPage int   `json:"current_page"`
		PerPage     int   `json:"per_page"`
		Total       int64 `json:"total"`
		LastPage    int   `json:"last_page"`
		From        int   `json:"from"`
		To          int   `json:"to"`
	}{p.CurrentPage, p.PerPage, p.Total, p.LastPage, p.From(), p.To()}})
}

// CursorPage is one page of results from cursor pagination. Pass NextCursor or
// PrevCursor back to get the neighboring page. It marshals to JSON as
// {"data": [...], "meta": {"per_page", "next_cursor", "prev_cursor"}}.
type CursorPage[T any] struct {
	Items      []T
	PerPage    int
	NextCursor string
	PrevCursor string
}

// MarshalJSON renders {"data": [...], "meta": {...}}.
func (p *CursorPage[T]) MarshalJSON() ([]byte, error) {
	items := p.Items
	if items == nil {
		items = []T{}
	}
	return json.Marshal(struct {
		Data []T `json:"data"`
		Meta any `json:"meta"`
	}{items, struct {
		PerPage    int    `json:"per_page"`
		NextCursor string `json:"next_cursor"`
		PrevCursor string `json:"prev_cursor"`
	}{p.PerPage, p.NextCursor, p.PrevCursor}})
}
