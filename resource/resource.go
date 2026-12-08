// Package resource shapes models into JSON for APIs, as Laravel's API
// resources do: one place decides which fields a model shows, conditional
// fields and relations included, and responses get a consistent envelope.
//
//	type PostResource struct{}
//
//	func (PostResource) Transform(c *http.Context, p *models.Post) resource.Map {
//		return resource.Map{
//			"id":     p.ID,
//			"title":  p.Title,
//			"author": resource.WhenLoaded(c, p.Author, UserResource{}),
//			"draft":  resource.When(authz.Allows(c, "update", p), p.Draft),
//		}
//	}
//
//	return resource.One(c, post, resources.PostResource{}).Send(http.StatusCreated)
//	return resource.Paginated(c, page, resources.PostResource{}).Send()
package resource

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strconv"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/http"
)

// Transformer turns a value into its JSON form.
type Transformer[T any] interface {
	Transform(c *http.Context, v T) Map
}

// Func makes a function a Transformer.
type Func[T any] func(c *http.Context, v T) Map

// Transform implements Transformer.
func (f Func[T]) Transform(c *http.Context, v T) Map { return f(c, v) }

// ---- Map and conditional values ----------------------------------------------------

// Map is a JSON object. Values from When, WhenLoaded and the like that don't
// apply are left out of it.
type Map map[string]any

type missing struct{}

// Missing is a value left out of a Map; return it from your own helpers.
var Missing any = missing{}

func isMissing(v any) bool {
	_, ok := v.(missing)
	return ok
}

// MarshalJSON implements json.Marshaler, leaving out missing values.
func (m Map) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if !isMissing(v) {
			out[k] = v
		}
	}
	return json.Marshal(out)
}

// Merge adds other's keys.
func (m Map) Merge(other Map) Map {
	for k, v := range other {
		m[k] = v
	}
	return m
}

// MergeWhen adds other's keys when cond holds: fields only some users see.
func (m Map) MergeWhen(cond bool, other Map) Map {
	if cond {
		return m.Merge(other)
	}
	return m
}

// When is v when cond holds, and left out otherwise.
func When(cond bool, v any) any {
	if cond {
		return v
	}
	return Missing
}

// WhenFunc is fn's result when cond holds, without calling fn otherwise (for
// values that cost something to compute).
func WhenFunc(cond bool, fn func() any) any {
	if cond {
		return fn()
	}
	return Missing
}

// WhenNotNil is v unless it is nil (a nil pointer, slice or map included).
func WhenNotNil(v any) any {
	if isNil(v) {
		return Missing
	}
	return v
}

func isNil(v any) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface, reflect.Func, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

// WhenLoaded transforms a belongs-to or has-one relation when it was loaded
// (With), and leaves it out when it is nil.
func WhenLoaded[T any](c *http.Context, v *T, t Transformer[*T]) any {
	if v == nil {
		return Missing
	}
	return t.Transform(c, v)
}

// WhenLoadedMany transforms a has-many or many-to-many relation when it was
// loaded (loaded relations are never nil, even when empty), and leaves it out
// otherwise.
func WhenLoadedMany[T any](c *http.Context, vs []T, t Transformer[T]) any {
	if vs == nil {
		return Missing
	}
	return transformAll(c, vs, t)
}

// Nested transforms a related value that is always there.
func Nested[T any](c *http.Context, v T, t Transformer[T]) Map { return t.Transform(c, v) }

func transformAll[T any](c *http.Context, vs []T, t Transformer[T]) []Map {
	out := make([]Map, len(vs))
	for i, v := range vs {
		out[i] = t.Transform(c, v)
	}
	return out
}

// ---- documents --------------------------------------------------------------------------

// Document is a JSON response body: {"data": ...} plus any extra top-level keys
// (links and meta for pages, your own with With).
type Document struct {
	c      *http.Context
	data   any
	extra  Map
	noWrap bool
}

// One is the document for a single value: {"data": {...}}.
func One[T any](c *http.Context, v T, t Transformer[T]) *Document {
	return &Document{c: c, data: t.Transform(c, v)}
}

// Many is the document for a list: {"data": [...]}.
func Many[T any](c *http.Context, vs []T, t Transformer[T]) *Document {
	return &Document{c: c, data: transformAll(c, vs, t)}
}

// Paginated is the document for a page of results, with links to the first,
// last, previous and next pages (keeping the request's other query
// parameters) and the page's numbers in meta.
func Paginated[T any](c *http.Context, p *database.Page[T], t Transformer[T]) *Document {
	link := func(page int) any {
		if page < 1 || page > p.LastPage {
			return nil
		}
		return pageURL(c, "page", strconv.Itoa(page))
	}
	return &Document{c: c, data: transformAll(c, p.Items, t), extra: Map{
		"links": Map{"first": link(1), "last": link(p.LastPage), "prev": link(p.CurrentPage - 1), "next": link(p.CurrentPage + 1)},
		"meta": Map{"current_page": p.CurrentPage, "per_page": p.PerPage, "total": p.Total, "last_page": p.LastPage,
			"from": p.From(), "to": p.To(), "path": c.Request().URL.Path},
	}}
}

// CursorPaginated is the document for a page of cursor pagination, with links
// to the neighboring pages (the cursor in ?cursor=).
func CursorPaginated[T any](c *http.Context, p *database.CursorPage[T], t Transformer[T]) *Document {
	link := func(cursor string) any {
		if cursor == "" {
			return nil
		}
		return pageURL(c, "cursor", cursor)
	}
	return &Document{c: c, data: transformAll(c, p.Items, t), extra: Map{
		"links": Map{"prev": link(p.PrevCursor), "next": link(p.NextCursor)},
		"meta": Map{"per_page": p.PerPage, "next_cursor": p.NextCursor, "prev_cursor": p.PrevCursor,
			"path": c.Request().URL.Path},
	}}
}

func pageURL(c *http.Context, key, value string) string {
	u := *c.Request().URL
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return (&url.URL{Path: u.Path, RawQuery: u.RawQuery}).String()
}

// With adds a top-level key, such as "meta".
func (d *Document) With(key string, v any) *Document {
	if d.extra == nil {
		d.extra = Map{}
	}
	if old, ok := d.extra[key].(Map); ok {
		if m, ok := v.(Map); ok {
			old.Merge(m)
			return d
		}
	}
	d.extra[key] = v
	return d
}

// Unwrapped renders a single value's document without the "data" key. Extra
// keys are merged into the object.
func (d *Document) Unwrapped() *Document {
	d.noWrap = true
	return d
}

// MarshalJSON implements json.Marshaler.
func (d *Document) MarshalJSON() ([]byte, error) {
	if d.noWrap {
		if m, ok := d.data.(Map); ok {
			out := Map{}
			out.Merge(d.extra).Merge(m)
			return json.Marshal(out)
		}
	}
	out := Map{"data": d.data}
	out.Merge(d.extra)
	out["data"] = d.data
	return json.Marshal(out)
}

// Send writes the document as JSON with status (200 by default).
func (d *Document) Send(status ...int) error {
	code := http.StatusOK
	if len(status) > 0 {
		code = status[0]
	}
	return d.c.JSON(code, d)
}

// ---- shapes, for API documentation ------------------------------------------------------

// ShapeKind is the kind of document a Shape describes.
type ShapeKind int

// Document kinds.
const (
	KindOne ShapeKind = iota
	KindMany
	KindPaginated
	KindCursorPaginated
	KindNested
)

// Shape describes the document a route returns, for API documentation:
//
//	r.Get("/posts", ctl.Index).Returns(200, resource.PageOf(resources.PostResource{}))
//
// The openapi package learns the resource's fields by transforming an empty
// model, so fields that depend on the request or on loaded relations may not
// all appear.
type Shape struct {
	Transformer any // a Transformer[T] for some T
	Kind        ShapeKind
}

// OneOf is the shape of One's documents.
func OneOf(t any) Shape { return Shape{Transformer: t, Kind: KindOne} }

// ManyOf is the shape of Many's documents.
func ManyOf(t any) Shape { return Shape{Transformer: t, Kind: KindMany} }

// PageOf is the shape of Paginated's documents.
func PageOf(t any) Shape { return Shape{Transformer: t, Kind: KindPaginated} }

// NestedOf is the shape of a resource inside other JSON, without the data
// wrapper (resource.Nested), for Returns bodies given as maps:
//
//	Returns(201, map[string]any{"token": "", "user": resource.NestedOf(UserResource{})})
func NestedOf(t any) Shape { return Shape{Transformer: t, Kind: KindNested} }

// CursorPageOf is the shape of CursorPaginated's documents.
func CursorPageOf(t any) Shape { return Shape{Transformer: t, Kind: KindCursorPaginated} }
