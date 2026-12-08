# Routing

Routes map a method and path pattern to a handler. Handlers receive a `*http.Context`
and return an `error`.

```go
r.Get("/", home)
r.Post("/posts", posts.Store)
r.Put("/posts/{post}", posts.Update)
r.Patch("/posts/{post}", posts.Update)
r.Delete("/posts/{post}", posts.Destroy)
r.Options("/anything", h)
r.Match([]string{"GET", "POST"}, "/search", search)
r.Any("/webhook", webhook)              // GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS
r.Handle("PURGE", "/cache/{key}", purge) // custom methods
```

`Get` routes also answer `HEAD`.

## Parameters

A parameter is a whole path segment in braces. A catch-all, `{name...}`, matches the
rest of the path (including slashes) and must come last.

```go
r.Get("/users/{id}", func(c *http.Context) error {
	id := c.Param("id")         // string
	n, err := c.ParamInt("id")  // int; a non-numeric value returns a 404 error
	...
})

r.Get("/files/{path...}", func(c *http.Context) error {
	return c.String(200, c.Param("path")) // "a/b/c.txt" for /files/a/b/c.txt
})
```

Matching priority is **static, then parameter, then catch-all**, with backtracking, so
these routes coexist:

```go
r.Get("/users/new", users.Create)  // /users/new
r.Get("/users/{id}", users.Show)   // /users/42
r.Get("/users/{id}/edit", users.Edit)
```

Two routes with the same shape but different parameter names (`/users/{id}` and
`/users/{user}`) conflict, and registering the second panics at startup.

## Groups

Groups add a path prefix, a name prefix or middleware. They can be nested.

```go
r.Group("/admin", func(r *http.Router) {
	r.Get("/stats", admin.Stats) // /admin/stats
})

r.Middleware(auth).Name("admin.").Group("/admin", func(r *http.Router) {
	r.Use(audit)                         // only for this group
	r.Get("/users", admin.Users).Name("users") // named "admin.users"
})

api := r.Prefix("/api/v1").Middleware(rateLimit)
api.Get("/me", me)
```

`Use` on the root router registers **global** middleware, which also runs for 404, 405
and automatic `OPTIONS` responses. Middleware order: global, then each group from the
outside in, then route middleware. Calling `Use` before or after registering routes
gives the same result.

Route-specific middleware:

```go
r.Get("/reports", reports.Index).Middleware(cacheFor(time.Minute))
```

API versions are groups too: `r.Version("v1", fn)` prefixes the routes with
`/v1` and their names with `v1.`, and handlers read the version with
`http.APIVersion(c)`. See [API resources](api-resources.md#versioning), which
also covers header-based versions and deprecation headers.

## Named routes and URLs

```go
r.Get("/posts/{post}/comments/{comment}", comments.Show).Name("posts.comments.show")

url, err := r.URL("posts.comments.show", post.ID, comment.ID) // "/posts/7/comments/3"
return c.RedirectRoute("posts.comments.show", post.ID, comment.ID)
```

Parameters are positional, in pattern order, and are URL-escaped. Values may be
strings, integers, `fmt.Stringer`s or types implementing `http.RouteKeyer`.

## Resource controllers

`Resource` registers the conventional CRUD routes for every action the controller
implements:

| Method | Path | Action | Name |
|---|---|---|---|
| GET | /photos | Index | photos.index |
| GET | /photos/create | Create | photos.create |
| POST | /photos | Store | photos.store |
| GET | /photos/{photo} | Show | photos.show |
| GET | /photos/{photo}/edit | Edit | photos.edit |
| PUT, PATCH | /photos/{photo} | Update | photos.update |
| DELETE | /photos/{photo} | Destroy | photos.destroy |

```go
type PhotoController struct{ store *PhotoStore }

func (pc *PhotoController) Index(c *http.Context) error { ... }
func (pc *PhotoController) Show(c *http.Context) error  { id := c.Param("photo"); ... }

r.Resource("photos", &PhotoController{store: store})
r.APIResource("categories", &CategoryController{})        // no Create/Edit form routes
r.Resource("people", ctrl, http.ResourceParam("person"))  // custom parameter name
```

`http.Only` and `http.Except` pick actions, so some can get other middleware:

```go
r.Resource("posts", posts, http.Only("index", "show"))
r.Middleware(auth.Authenticate()).Resource("posts", posts, http.Except("index", "show"))
```

## Trailing slashes, OPTIONS and 405

- If `/users` is registered and `/users/` is requested (or the reverse), the router
  redirects: 301 for GET/HEAD, 308 otherwise. Disable with `r.SetRedirectTrailingSlash(false)`.
- A path that exists for other methods returns **405** with an `Allow` header.
- `OPTIONS` requests to such paths get **204** with `Allow`, unless you register your
  own `OPTIONS` route. Disable with `r.SetHandleOptions(false)`.

Custom fallbacks:

```go
r.SetNotFound(func(c *http.Context) error { return c.HTML(404, notFoundPage) })
r.SetMethodNotAllowed(func(c *http.Context) error { return http.ErrMethodNotAllowed })
```

## Static files and standard handlers

New projects serve `public/` with `foundation.Routing{Public: ...}`: a file is
served when no route matches the request, without running the web middleware,
and asset URLs with a `?v=` version (from the view package's `asset` helper) are
cached for a year. To serve a directory under a route explicitly:

```go
r.Static("/assets", "public/assets")   // directory listings disabled
r.StaticFS("/build", embeddedFS)        // any fs.FS, e.g. embed.FS
r.Mount("/debug/pprof", pprofHandler)   // any http.Handler, all methods, prefix stripped
r.Get("/legacy", http.WrapHandlerFunc(oldHandler))
```

## Pre-routing middleware

`Pre` middleware runs before the route is matched, so it can change the method or path:

```go
r.Pre(methodOverride) // e.g. honor a _method form field
```

## Listing routes

```go
for _, rt := range r.Routes() {
	fmt.Println(rt.Methods, rt.Pattern, rt.Name)
}
```

## Lifecycle

Routes are compiled (middleware chains composed) on the first request, or when
`r.Build()` is called. The application calls `Build` during boot. Registering routes or
middleware afterwards panics, so mistakes surface at startup.
