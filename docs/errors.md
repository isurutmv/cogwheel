# Error handling

Handlers return errors. The router's error handler turns them into responses, so
handlers never need to write error pages themselves.

```go
func (pc *PostController) Update(c *http.Context) error {
	post, err := pc.posts.Find(c, c.Param("post"))
	if err != nil {
		return err                          // 404 if the error says so, else 500
	}
	if post.AuthorID != currentUser(c).ID {
		return http.Abort(403, "You can't edit this post.")
	}
	...
}
```

## HTTP errors

```go
return http.Abort(404)                                   // message defaults to "Not Found"
return http.NewError(http.StatusConflict, "Email already taken.")
return http.ErrUnauthorized                              // predefined errors
return http.ErrNotFound.WithInternal(err)                // keep the cause for logs
```

An `HTTPError`'s `Message` is shown to clients. `Internal` is only logged or shown on
the debug page.

Errors from other packages can carry a status by implementing `StatusCode() int`
(`http.StatusCoder`). The database layer will use this so "record not found" becomes a
404 automatically. A few standard errors are mapped too:

| Error | Status |
|---|---|
| `*http.HTTPError` | its `Code` |
| `*http.MaxBytesError` (body too large) | 413 |
| `context.DeadlineExceeded` | 503 "The request timed out." |
| implements `StatusCode() int` | that code |
| anything else | 500 |

If the client disconnects (`context.Canceled`), nothing is written.

## What clients see

| Request | Debug off | Debug on |
|---|---|---|
| Wants JSON (`Accept: application/json`, XHR, or any `/api` route) | `{"message": "..."}` | adds `error`, `type` and, for panics, `trace` |
| Browser, 4xx | minimal page with status and message | same |
| Browser, 5xx | minimal page; internal details hidden | **debug page** |

The debug page shows the error message and type, the stack trace with source code
around each frame (your code highlighted, framework and library frames collapsed), the
error wrap chain, the route, request headers (with `Authorization`, `Cookie` and
similar headers redacted) and environment details.

> **Never enable `APP_DEBUG` in production.** The debug page reveals source code.

All 5xx errors are logged at error level with method, path, status, request ID and,
for panics, the stack trace. 4xx errors are not logged as failures; the request logger
records them at warn level.

## Panics

The default `Recover` middleware converts panics into `*http.PanicError`, which carries
the stack trace from the point of the panic. `http.ErrAbortHandler` is re-panicked as
`net/http` expects.

## Rendering errors early

`c.Error(err)` renders an error immediately. Only the first call per request has an
effect, and the router won't render the same request twice. Middleware that needs the
final status, such as the request logger, uses this.

## Custom error handling

Replace the handler entirely, or wrap the default to add reporting:

```go
app.WithErrorHandler(func(c *http.Context, err error) {
	if http.StatusOf(err) >= 500 {
		sentry.CaptureException(err)
	}
	http.DefaultErrorHandler(c, err)
})
```

Custom 404 and 405 handlers are covered in [routing](routing.md#trailing-slashes-options-and-405).
