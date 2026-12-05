# Torque

**Laravel's productivity, Go's speed.** A batteries-included web framework for Go.

> Status: **Phase 3 of 9.** The core runtime, the CLI and the database layer are
> done: query builder, migrations, seeders, factories and a code-generated typed ORM
> on PostgreSQL, MySQL and SQLite. Not yet ready for production; see
> [PLAN.md](PLAN.md) for the roadmap.

```bash
go install github.com/isurutmv/torque/cmd/torque@latest

torque new blog                  # --database=postgres or mysql; SQLite by default
cd blog
torque migrate
torque dev                       # http://localhost:8000, reloads on save
torque make:model Post --all     # model, migration, factory, seeder, controller
torque route:list
torque build                     # one static binary with views and assets embedded
```

Typed queries, checked by the compiler:

```go
posts := models.Posts
page, err := posts.Query().
	Where(posts.Published.IsTrue(), posts.Title.Contains("go")).
	With(posts.Author, posts.Comments.With(models.Comments.User)).
	OrderBy(posts.CreatedAt.Desc()).
	Paginate(ctx, c.QueryInt("page", 1), 15)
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
| **CLI** | `torque new` scaffolds a project in under a second; `torque dev` rebuilds on save, keeps the port open during restarts, live-reloads the browser and shows build errors in it; `make:model/migration/seeder/factory/controller/middleware/request/provider/command`; `torque build` for static, stripped binaries; unknown commands run in your app, Artisan style |
| **Database** | PostgreSQL, MySQL/MariaDB and SQLite (pure Go); fluent query builder with joins, subqueries, aggregates, upserts, chunking and streaming cursors; transactions carried in the context with automatic savepoints; read replicas; query logging |
| **Migrations** | Go migrations compiled into the binary; Laravel-style schema builder; `migrate`, `rollback`, `fresh`, `refresh`, `status`, `--pretend`; transactional where the database allows; a lock so concurrent deploys are safe; seeders and factories with fake data |
| **ORM** | Code-generated typed tables and columns from plain structs; belongsTo, hasOne, hasMany, manyToMany and polymorphic relations with eager loading and `Has` filters; scopes, soft deletes, timestamps, hooks, JSON columns, UUID keys; offset and cursor pagination |
| **Console** | Laravel-style command signatures (`mail:send {user} {--queue=default}`), help and listing, colored output, tables, prompts; built-in `serve`, `route:list`, `about`, `key:generate` |
| **Router** | Radix tree + static-route map, zero allocations, `{param}` and `{path...}` segments, groups, named routes and URL generation, resource controllers, trailing-slash redirects, automatic `OPTIONS`/`405` with `Allow`, static files, mounting any `http.Handler` |
| **Context** | Pooled; implements `context.Context`; params, query, form, cookies, headers, client IP (proxy-aware, spoof-safe); `Bind` from JSON/form/multipart/query/headers/params; JSON, text, HTML, files, streams, redirects |
| **Errors** | Handlers return `error`; `http.Abort(403)`; JSON for API clients; a debug page with stack trace and source in development; minimal pages in production; 5xx logged with stack traces |
| **Middleware** | Recover, request logger, request ID, CORS, gzip, timeout, body limit, security headers; adapter for standard `func(http.Handler) http.Handler` middleware |
| **Container** | Type-safe generic DI: `Singleton`, `Bind`, `Instance`, named bindings, cycle detection |
| **Config** | `.env` loading (quotes, escapes, `${VAR:-default}`, multi-line), typed getters, typed config structs |
| **Logging** | `log/slog` channels: stderr/stdout, file, daily rotation with retention, stack; console, text and JSON formats |
| **Foundation** | Service providers (`Register` → `Boot` → `Shutdown`), web/API route groups, graceful shutdown, secure server timeouts |

Zero third-party dependencies in the framework itself; projects import only the
database driver they use.

## Performance

Head-to-head on the GitHub API route set (≈100 routes), empty handlers, Apple M5 Pro,
Go 1.26.3. Lower is better. Reproduce with `make bench-compare`.

| Benchmark | Torque | Gin | Echo | chi | ServeMux |
|---|---:|---:|---:|---:|---:|
| Static route | **19 ns** | 23 ns | 23 ns | 112 ns | 52 ns |
| One parameter | 31 ns | 25 ns | **24 ns** | 192 ns | 66 ns |
| Three parameters | 52 ns | **43 ns** | 46 ns | 273 ns | 169 ns |
| Catch-all | 48 ns | 45 ns | **43 ns** | 258 ns | 341 ns |
| All 100 routes | 3.8 µs | **3.3 µs** | 3.8 µs | 22.0 µs | 10.9 µs |
| Allocations (all routes) | **0** | 4 | **0** | 336 | 141 |

Torque's pooled `Context` is safe to pass to libraries that watch it from
background goroutines (`database/sql`, HTTP clients), which costs about 3 ns per
request. Other numbers from `make bench`: 5 middleware layers add 5 ns; a JSON response is
~375 ns; a 404 page is ~180 ns.

The ORM loads 100 rows in 82 µs on SQLite, against 81 µs for hand-written
`database/sql` scanning, with fewer allocations (`make bench-db`).

## Try it

```bash
go run ./examples/hello           # single-file example
curl localhost:8000/api/posts
open http://localhost:8000/boom   # the debug error page
```

[examples/blog](examples/blog) is a CRUD blog API generated with `torque new` and
the generators, tested on all three databases.

## Development

```bash
git clone https://github.com/isurutmv/torque.git && cd torque
make test     # unit tests
make race     # with the race detector
make test-sqlite                                 # database layer on SQLite
make db-up && make test-integration              # ...and on PostgreSQL and MySQL (Docker)
make bench    # Torque micro-benchmarks
make lint     # golangci-lint
make install  # install the torque CLI
```

Documentation lives in [docs/](docs/README.md). Contributions: see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT
