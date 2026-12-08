# API resources

A resource decides how a model looks in your API: which fields it shows, which
only some users see, and which relations it includes when they were loaded.
Controllers then return resources instead of models, so a new column never
leaks into responses by accident and every endpoint shares one envelope.

```bash
cogwheel make:resource PostResource   # app/http/resources/post_resource.go
```

The generator lists the model's columns (leaving out fields tagged `json:"-"`,
such as password hashes) and its relations as comments. Edit it freely:

```go
type PostResource struct{}

func (PostResource) Transform(c *http.Context, p *models.Post) resource.Map {
	return resource.Map{
		"id":         p.ID,
		"title":      p.Title,
		"published":  p.PublishedAt != nil,
		"author":     resource.WhenLoaded(c, p.Author, UserResource{}),
		"comments":   resource.WhenLoadedMany(c, p.Comments, CommentResource{}),
		"created_at": p.CreatedAt,
	}.MergeWhen(authz.Allows(c, "update", p), resource.Map{
		"draft_notes": p.DraftNotes,
		"views":       p.Views,
	})
}
```

## Responses

```go
return resource.One(c, post, resources.PostResource{}).Send()                     // {"data": {...}}
return resource.One(c, post, resources.PostResource{}).Send(http.StatusCreated)
return resource.Many(c, posts, resources.PostResource{}).Send()                   // {"data": [...]}
return resource.Paginated(c, page, resources.PostResource{}).Send()               // with links and meta
return resource.CursorPaginated(c, cursorPage, resources.PostResource{}).Send()
```

`Paginated` takes the page `Paginate` returns and adds links that keep the
request's other query parameters:

```json
{
  "data": [{"id": 4, "title": "..."}],
  "links": {"first": "/api/posts?page=1&sort=new", "last": "/api/posts?page=3&sort=new",
            "prev": "/api/posts?page=1&sort=new", "next": "/api/posts?page=3&sort=new"},
  "meta": {"current_page": 2, "from": 4, "to": 6, "last_page": 3, "per_page": 3, "total": 9, "path": "/api/posts"}
}
```

Add top-level keys with `With("meta", resource.Map{...})` (maps merge), drop
the `data` wrapper of a single object with `Unwrapped()`, and embed a resource
in your own JSON with `resource.Nested(c, user, UserResource{})`. A document is
also an ordinary value for `c.JSON(code, doc)`.

## Conditional values

| Helper | Shows |
|---|---|
| `resource.When(cond, v)` | `v` when `cond` holds |
| `resource.WhenFunc(cond, fn)` | `fn()` when `cond` holds, without calling it otherwise |
| `resource.WhenNotNil(v)` | `v` unless it's nil |
| `resource.WhenLoaded(c, rel, R{})` | a belongs-to or has-one relation, when it was loaded with `With` |
| `resource.WhenLoadedMany(c, rels, R{})` | a has-many or many-to-many relation, when loaded (an empty list when loaded with none) |
| `m.MergeWhen(cond, resource.Map{...})` | several fields at once |

Values that don't apply are left out of the JSON entirely, not sent as `null`.
For a one-off shape, `resource.Func[*models.Post](func(c *http.Context, p *models.Post) resource.Map {...})`
is a resource without a type.

## Versioning

Version an API by URL with `Version`, which prefixes the routes and their names:

```go
func API(r *http.Router) {
	r.Version("v1", func(r *http.Router) {
		r.Get("/posts", v1.PostController{}.Index).Name("posts.index") // GET /api/v1/posts, "v1.posts.index"
	})
	r.Version("v2", func(r *http.Router) {
		r.Get("/posts", v2.PostController{}.Index).Name("posts.index") // GET /api/v2/posts, "v2.posts.index"
	})
}
```

Or by header, with one set of URLs:

```go
r.Use(middleware.APIVersion(middleware.VersionConfig{Default: "1", Supported: []string{"1", "2"}}))
```

Clients ask with `X-API-Version: 2`, `Accept: application/json; version=2` or
`Accept: application/vnd.acme.v2+json`; others get the default, and unknown
versions a 400. Either way, `http.APIVersion(c)` tells handlers (and resources)
which version they are answering, so a resource can add or rename fields:

```go
"name": resource.When(http.APIVersion(c) == "1", u.Name),
"full_name": resource.When(http.APIVersion(c) != "1", u.Name),
```

Mark an old version deprecated, with the standard `Deprecation`, `Sunset` and
`Link` headers that clients and gateways understand:

```go
r.Middleware(middleware.Deprecated(middleware.DeprecationConfig{
	Since:  time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
	Sunset: time.Date(2027, 6, 30, 0, 0, 0, 0, time.UTC),
	Link:   "https://example.com/docs/api/v2",
})).Version("v1", routes.V1)
```
