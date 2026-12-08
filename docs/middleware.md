# Middleware

A middleware wraps a handler:

```go
type Middleware func(next http.HandlerFunc) http.HandlerFunc
```

```go
func RequireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(c *http.Context) error {
		if c.Header("X-Admin") != "yes" {
			return http.ErrForbidden
		}
		return next(c) // call the next layer
	}
}
```

Chains are composed once at startup, so each layer costs only a function call
(5 layers ≈ 5 ns).

## Registering

```go
app.WithMiddleware(middleware.SecureHeaders(), middleware.Gzip()) // global (application)
r.Use(mw)                          // global (root router) or group-level (inside a group)
r.Middleware(auth).Group(...)      // a group
r.Get(...).Middleware(cache)       // a single route
r.Pre(mw)                          // before routing
```

The application adds three middleware by default, in this order: `RequestID`,
`Logger` and `Recover`. Remove them with `app.WithoutDefaultMiddleware()`.

## Built-in middleware

All are in `github.com/isurutmv/cogwheel/http/middleware`.

| Middleware | Purpose |
|---|---|
| `Recover()` | Converts panics into errors with stack traces |
| `Logger(l)` / `LoggerWithConfig` | One log line per request: method, path, status, duration, bytes, IP, request ID. `Skip` excludes paths |
| `RequestID()` / `RequestIDWithConfig` | Reuses a valid incoming `X-Request-ID` or generates one; stored under `http.KeyRequestID` |
| `CORS()` / `CORSWithConfig` | Origins (exact, `*`, `https://*.example.com`), methods, headers, credentials, max age. Answers preflight requests |
| `Gzip()` / `GzipWithConfig` | Compresses text-like responses of at least 1 KB for clients that accept gzip |
| `Timeout(d)` | Adds a deadline to the request context; a handler that returns `context.DeadlineExceeded` produces a 503 |
| `BodyLimit(n)` | Rejects bodies over `n` bytes with 413 |
| `SecureHeaders()` / `SecureHeadersWithConfig` | `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Cross-Origin-Opener-Policy`, optional CSP, Permissions-Policy and HSTS (HTTPS only) |

### Notes

- **CORS** should be global (`r.Use` or `app.WithMiddleware`) so preflight requests
  reach it even when the path only defines `POST`. Combining `AllowCredentials` with
  the `*` origin panics at startup, because it would let any website act as your users.
- **Timeout** is cooperative: code that ignores its context keeps running. Pass `c`
  (or `c.Request().Context()`) to anything that blocks.
- **Logger** renders the error before logging, so the logged status is the one the
  client received.

## Standard `net/http` middleware

Any `func(http.Handler) http.Handler` works through an adapter:

```go
r.Use(http.WrapMiddleware(someLibrary.Middleware))
```

The adapter allocates a little per request, so prefer native middleware on hot paths.
