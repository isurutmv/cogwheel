# OpenAPI

Cogwheel describes your API as an [OpenAPI 3.1](https://spec.openapis.org/oas/v3.1.0)
document, built from your routes, so clients, code generators and API tools
always see the API you actually serve.

In development, new projects serve:

- `/_cogwheel/docs`: a browsable reference ([Scalar](https://github.com/scalar/scalar), loaded from a CDN when the page opens)
- `/_cogwheel/openapi.json`: the document

and `openapi:export` writes it, for CI or publishing:

```bash
cogwheel openapi:export --output=openapi.json
```

## What it knows by itself

Every route under `/api` is described with its method, path and path
parameters, a summary made from its name (`posts.index` is "List posts",
`posts.store` "Create a post"), an operation ID (the route name) and a tag
(the first path segment after `/api` and the version).

## Documenting routes

Add what the routes can't tell by themselves:

```go
r.Post("/posts", ctl.Store).Name("posts.store").
	Summary("Publish a post").
	Describe("Drafts are kept until `published_at`.").   // Markdown
	Accepts(requests.StorePostRequest{}).
	Returns(201, resource.OneOf(resources.PostResource{})).
	Returns(409, nil, "A post with this slug exists.")

r.Get("/posts", ctl.Index).Accepts(requests.ListPostsRequest{}).
	Returns(200, resource.PageOf(resources.PostResource{}))

users := r.Middleware(auth.Authenticate("api")).Secured() // needs a token
users.Tags("account").Get("/user", account.Show)
r.Get("/internal/stats", stats).Undocumented()
```

| Method | |
|---|---|
| `Summary(s)`, `Describe(markdown)` | text |
| `Tags(names...)` | groups (on a route or a group) |
| `Accepts(T{})` | the input |
| `Returns(status, body, description)` | a response; `body` is a struct value, a resource shape, an example map, or `nil` |
| `Secured()` | needs `Authorization: Bearer` (on a route or a group) |
| `Deprecated()` | marked deprecated |
| `Undocumented()` | left out (on a route or a group) |

## Inputs

`Accepts` takes the struct the handler validates. Its tags say where each field
comes from and its validation rules become constraints:

```go
type StorePostRequest struct {
	Title  string   `json:"title" validate:"required|max:120"`   // required, maxLength 120
	Email  string   `json:"email" validate:"required|email"`     // format: email
	Status string   `json:"status" validate:"in:draft,published"` // enum
	Tags   []string `json:"tags" validate:"max:5" each:"max:20"` // maxItems 5, items maxLength 20
	Rating *int     `json:"rating" validate:"nullable|between:1,5"`
	Search string   `query:"q"`                                    // a query parameter
}
```

Body fields (`json` or `form` tags) form the request body; `query` and
`header` tags become parameters. For GET and DELETE, every field is a query
parameter. `confirmed` adds the `_confirmation` field, and a request with
files is sent as `multipart/form-data`. Routes with an input also document the
422 validation error response, and secured routes the 401.

## Responses

`Returns` describes the body with:

- a struct value: its JSON fields and types (`Returns(200, Health{})`)
- a resource shape: `resource.OneOf(R{})`, `ManyOf`, `PageOf`, `CursorPageOf`, the documents of
  [API resources](api-resources.md), with their `data`, `links` and `meta`
- an example map, whose values may be shapes:
  `Returns(201, map[string]any{"token": "", "user": resource.NestedOf(resources.UserResource{})})`

A resource's fields are learned by transforming an empty model, so fields
behind `When` or `WhenLoaded` that don't apply to an empty model are left out.

## Configuration

New projects set the title and server in `apiDocs` in
`app/providers/infrastructure_service_provider.go`. To describe other routes or
publish the reference outside development, call the package yourself:

```go
openapi.Routes(r, openapi.UIConfig{
	Config: openapi.Config{
		Title:   "Shop API",
		Version: "2.1.0",
		Servers: []string{"https://api.shop.test"},
		Include: func(rt http.RouteInfo) bool { return strings.HasPrefix(rt.Pattern, "/api/v2/") },
	},
	Prefix: "/docs",                    // /docs/docs and /docs/openapi.json
	Script: "/assets/scalar.js",        // serve the viewer yourself instead of from the CDN
})
doc := openapi.Generate(r, cfg)         // the document as a value
```
