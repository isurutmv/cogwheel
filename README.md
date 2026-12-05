# Torque

**Laravel's productivity, Go's speed.** A batteries-included web framework for Go.

> Status: **Phase 2 of 9.** The core runtime and the CLI are done: project generator,
> hot-reload dev server, code generators and production builds. Not yet ready for
> production; see [PLAN.md](PLAN.md) for the roadmap.

```bash
go install github.com/isurutmv/torque/cmd/torque@latest

torque new blog
cd blog
torque dev                       # http://localhost:8000, reloads on save
torque make:controller PostController --resource
torque route:list
torque build                     # one static binary with views and assets embedded
```

Or, as a library, a complete app in one file:

```go
package main

import (
	"github.com/isurutmv/torque/env"
	"github.com/isurutmv/torque/foundation"
	"github.com/isurutmv/torque/http"
)

func main() {
	_ = env.Load()

	app := foundation.New(foundation.Config{
		Name:  env.String("APP_NAME", "Blog"),
		Env:   env.String("APP_ENV", "local"),
		Debug: env.Bool("APP_DEBUG", true),
	}).WithRouting(foundation.Routing{
		Web: func(r *http.Router) {
			r.Get("/", func(c *http.Context) error {
				return c.String(http.StatusOK, "Hello, Torque!")
			}).Name("home")
		},
		API: func(r *http.Router) {
			r.Get("/users/{id}", func(c *http.Context) error {
				return c.JSON(http.StatusOK, http.Map{"id": c.Param("id")})
			})
		},
	})

	if err := app.Run(); err != nil { // graceful shutdown on Ctrl+C / SIGTERM
		panic(err)
	}
}
```

## Features so far

| Area | Highlights |
|---|---|
| **CLI** | `torque new` scaffolds a project in under a second; `torque dev` rebuilds on save, keeps the port open during restarts, live-reloads the browser and shows build errors in it; `make:controller/middleware/request/provider/command`; `torque build` for static, stripped binaries; unknown commands run in your app, Artisan style |
| **Console** | Laravel-style command signatures (`mail:send {user} {--queue=default}`), help and listing, colored output, tables, prompts; built-in `serve`, `route:list`, `about`, `key:generate` |
| **Router** | Radix tree + static-route map, zero allocations, `{param}` and `{path...}` segments, groups, named routes and URL generation, resource controllers, trailing-slash redirects, automatic `OPTIONS`/`405` with `Allow`, static files, mounting any `http.Handler` |
| **Context** | Pooled; implements `context.Context`; params, query, form, cookies, headers, client IP (proxy-aware, spoof-safe); `Bind` from JSON/form/multipart/query/headers/params; JSON, text, HTML, files, streams, redirects |
| **Errors** | Handlers return `error`; `http.Abort(403)`; JSON for API clients; a debug page with stack trace and source in development; minimal pages in production; 5xx logged with stack traces |
| **Middleware** | Recover, request logger, request ID, CORS, gzip, timeout, body limit, security headers; adapter for standard `func(http.Handler) http.Handler` middleware |
| **Container** | Type-safe generic DI: `Singleton`, `Bind`, `Instance`, named bindings, cycle detection |
| **Config** | `.env` loading (quotes, escapes, `${VAR:-default}`, multi-line), typed getters, typed config structs |
| **Logging** | `log/slog` channels: stderr/stdout, file, daily rotation with retention, stack; console, text and JSON formats |
| **Foundation** | Service providers (`Register` → `Boot` → `Shutdown`), web/API route groups, graceful shutdown, secure server timeouts |

Zero third-party dependencies in the framework itself.

## Performance

Head-to-head on the GitHub API route set (≈100 routes), empty handlers, Apple M5 Pro,
Go 1.26.3. Lower is better. Reproduce with `make bench-compare`.

| Benchmark | Torque | Gin | Echo | chi | ServeMux |
|---|---:|---:|---:|---:|---:|
| Static route | **16 ns** | 23 ns | 24 ns | 113 ns | 54 ns |
| One parameter | 29 ns | 26 ns | **25 ns** | 199 ns | 67 ns |
| Three parameters | 52 ns | **44 ns** | 48 ns | 277 ns | 170 ns |
| Catch-all | 49 ns | 46 ns | **45 ns** | 267 ns | 377 ns |
| All 100 routes | 3.6 µs | **3.5 µs** | 3.9 µs | 22.6 µs | 11.7 µs |
| Allocations (all routes) | **0** | 4 | **0** | 336 | 141 |

Other numbers from `make bench`: 5 middleware layers add 5 ns; a JSON response is
~375 ns; a 404 page is ~180 ns.

## Try it

```bash
go run ./examples/hello           # single-file example
curl localhost:8000/api/posts
open http://localhost:8000/boom   # the debug error page
```

## Development

```bash
git clone https://github.com/isurutmv/torque.git && cd torque
make test     # unit tests
make race     # with the race detector
make bench    # Torque micro-benchmarks
make lint     # golangci-lint
make install  # install the torque CLI
```

Documentation lives in [docs/](docs/README.md). Contributions: see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT
