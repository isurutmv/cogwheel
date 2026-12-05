# Requests and responses

Every handler receives a `*http.Context`. It wraps the request and response and
implements `context.Context`, so you can pass it directly to database calls:

```go
func (pc *PostController) Show(c *http.Context) error {
	post, err := pc.posts.Find(c, c.Param("post")) // c is a context.Context
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, post)
}
```

> Contexts are pooled. Don't keep `c` after the handler returns. For background work,
> copy what you need and use `context.WithoutCancel(c.Request().Context())`.

## Reading input

| Method | Returns |
|---|---|
| `c.Param("id")`, `c.ParamInt("id")` | route parameters |
| `c.Query("q")`, `c.QueryDefault("sort", "new")`, `c.QueryInt("page", 1)`, `c.QueryBool("draft", false)` | query string |
| `c.Form("title")`, `c.FormFile("avatar")` | form fields and uploads |
| `c.Header("X-Token")`, `c.Cookie("session")` | headers and cookies |
| `c.Method()`, `c.Path()`, `c.Host()`, `c.Scheme()`, `c.IP()` | request info |
| `c.IsJSON()`, `c.WantsJSON()` | content negotiation |
| `c.Request()` | the underlying `*http.Request` |

### Client IP and proxies

`c.IP()` and `c.Scheme()` ignore `X-Forwarded-*` headers unless the router trusts
proxies (`ServerConfig.TrustProxy` or `r.SetTrustProxy(true)`). With trust enabled,
`IP()` uses the right-most `X-Forwarded-For` entry, which is the address your proxy saw
and cannot be spoofed by the client.

## Binding

`c.Bind(&v)` fills a struct from the request using field tags:

```go
type UpdatePost struct {
	ID     int                   `param:"post"`               // route parameter
	Title  string                `json:"title" form:"title"`   // JSON or form body
	Tags   []string              `json:"tags" form:"tags"`
	Draft  bool                  `query:"draft"`              // query string
	Agent  string                `header:"User-Agent"`        // request header
	Cover  *multipart.FileHeader `form:"cover"`               // file upload
}

var in UpdatePost
if err := c.Bind(&in); err != nil {
	return err // 400, 413 or 415 with a clear message
}
```

- The body is decoded by `Content-Type`: JSON (`application/json`, `*+json`),
  `application/x-www-form-urlencoded` or `multipart/form-data`. Other types return 415.
- Sources are applied in this order: body, query, headers, route parameters. Later
  sources win, so a client can never override the route's `{post}` through the body.
- Supported field types: strings, booleans (`1/true/on/yes`), integers, floats,
  `time.Duration`, anything implementing `encoding.TextUnmarshaler` (such as `time.Time`),
  pointers and slices of these, and `*multipart.FileHeader` / `[]*multipart.FileHeader`.
- Empty form values leave non-string fields at their zero value.
- Struct metadata is cached per type, so reflection cost is paid once.

`c.BindJSON(&v)` decodes the body as JSON regardless of `Content-Type`;
`c.BindQuery(&v)` reads only `query` tags.

Validation rules arrive in Phase 4.

## Request-scoped values

```go
c.Set("user", user)
if u, ok := c.Get("user"); ok { ... }
```

Values are cleared between requests.

## Responses

```go
return c.JSON(http.StatusOK, http.Map{"data": posts})
return c.String(http.StatusOK, "pong")
return c.HTML(http.StatusOK, "<h1>Hi</h1>")              // you escape the content
return c.Blob(http.StatusOK, "text/csv", csvBytes)
return c.Stream(http.StatusOK, "application/x-ndjson", reader)
return c.NoContent(http.StatusNoContent)

return c.File("storage/app/report.pdf")                 // Range and caching supported
return c.FileFS(assets, "logo.svg")
return c.Attachment("storage/app/report.pdf", "Q4 report.pdf") // download
return c.Inline("storage/app/report.pdf", "report.pdf")

return c.Redirect("/login")                             // 302
return c.Redirect("/new-home", http.StatusMovedPermanently)
return c.RedirectRoute("posts.show", post.ID)
return c.Back("/")                                      // Referer, same host only
```

`JSON` encodes into a pooled buffer before writing anything, so an encoding error
still produces a clean 500 response.

Headers and cookies:

```go
c.SetHeader("Cache-Control", "no-store")
c.AddHeader("Vary", "Accept-Language")
c.SetCookie(&http.Cookie{Name: "theme", Value: "dark", HttpOnly: true, SameSite: http.SameSiteLaxMode})
```

`c.Response()` exposes the status, size and committed state, plus `Flush()` for
streaming and `Hijack()` for protocol upgrades.
