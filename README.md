# Cogwheel

**Laravel's productivity, Go's speed.** A batteries-included web framework for Go.

**Website and documentation: [cogwheel-two.vercel.app](https://cogwheel-two.vercel.app)**

> **Cogwheel 1.0.** Accounts, forms and translations, a typed ORM on PostgreSQL,
> MySQL or SQLite, JSON APIs with tokens and OpenAPI docs, queues and scheduled
> tasks, mail, notifications, caching, file storage, live updates over
> WebSockets, starter kits for htmx, React, Vue and APIs, a testing package, a
> dev dashboard, health checks, metrics and tracing, and deployment tooling. The
> API is stable within 1.x; see [docs/stability.md](docs/stability.md).

```bash
go install github.com/isurutmv/cogwheel/cmd/cogwheel@latest

cogwheel new blog                  # --database=postgres or mysql; SQLite by default
cd blog
cogwheel make:auth                 # login, registration, password reset, email verification
cogwheel migrate
cogwheel dev                       # http://localhost:8000, reloads on save; dashboard at /_cogwheel/dashboard
cogwheel make:model Post --all     # model, migration, factory, seeder, controller
cogwheel make:test PostTest        # then go test ./...
cogwheel route:list
cogwheel build                     # one static binary with views and assets embedded
```

Or start from a [starter kit](docs/starter-kits.md), with auth and a live demo
built in:

```bash
cogwheel new shop --stack=htmx     # templ + htmx
cogwheel new shop --stack=react    # React through Inertia (or --stack=vue)
cogwheel new shop --stack=api      # a JSON API with bearer tokens
```

A form, validated Laravel-style (browsers go back with errors and input, JSON
clients get a 422):

```go
type StorePostRequest struct {
	Title string `form:"title" validate:"required|max:255"`
	Email string `form:"email" validate:"required|email|unique:users,email"`
}

func (ctl *PostController) Store(c *http.Context) error {
	var req requests.StorePostRequest
	if err := c.Validate(&req); err != nil {
		return err
	}
	post, err := models.Posts.Create(c, models.Post{Title: req.Title})
	if err != nil {
		return err
	}
	session.From(c).Flash("status", "Post created!")
	return c.RedirectRoute("posts.show", post.ID)
}
```

A test, Laravel-style, with the app booted in-process:

```go
func TestCreatingAPost(t *testing.T) {
	app := newApp(t) // apptest.New(t, bootstrap.App).RefreshDatabase(...)
	mails := app.FakeMail()
	user := factories.User().MustCreate(app)

	app.ActingAs(user).
		Post("/posts", apptest.Form{"title": "Hello"}).
		AssertRedirect("/posts/1")

	app.AssertDatabaseHas("posts", apptest.Row{"title": "Hello"})
	mails.AssertSent(apptest.To("editor@example.com"))
}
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
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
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
				return c.String(http.StatusOK, "Hello, Cogwheel!")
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
| **CLI** | `cogwheel new` scaffolds a project in under a second; `cogwheel dev` rebuilds on save, keeps the port open during restarts, live-reloads the browser and shows build errors in it; `make:model/migration/seeder/factory/controller/middleware/request/policy/job/event/listener/notification/provider/command`; `make:auth`; starter kits (`--stack=htmx\|react\|vue\|api`); `cogwheel dev` also runs Vite, a queue worker and the scheduler; `cogwheel build` for static, stripped binaries; unknown commands run in your app, Artisan style |
| **Database** | PostgreSQL, MySQL/MariaDB and SQLite (pure Go); fluent query builder with joins, subqueries, aggregates, upserts, chunking and streaming cursors; transactions carried in the context with automatic savepoints; read replicas; query logging |
| **Migrations** | Go migrations compiled into the binary; Laravel-style schema builder; `migrate`, `rollback`, `fresh`, `refresh`, `status`, `--pretend`; transactional where the database allows; a lock so concurrent deploys are safe; seeders and factories with fake data |
| **ORM** | Code-generated typed tables and columns from plain structs; belongsTo, hasOne, hasMany, manyToMany and polymorphic relations with eager loading and `Has` filters; scopes, soft deletes, timestamps, hooks, JSON columns, UUID keys; offset and cursor pagination |
| **Validation** | Laravel rule syntax in struct tags (`required\|email\|max:255`), ~60 rules including `unique`/`exists`, nested structs, form-request hooks, custom rules, translated messages, Laravel's 422 JSON |
| **Sessions** | File, encrypted cookie, database and memory drivers; flash messages; old input and errors after failed forms; CSRF protection (419); method override for PUT/DELETE forms; AES-256-GCM encryption with key rotation |
| **Views** | `html/template` with layouts, partials and components; form helpers (`.csrf_field`, `.old`, `.errors`); `route`, `asset` (cache busting) and `vite` helpers; custom error pages; templ components with no templ dependency |
| **Auth** | Session guard with remember me, Sanctum-style API tokens with abilities, HS256 JWTs; password resets and email verification; `make:auth` adds the pages, routes and tests; PBKDF2 hashing built in, bcrypt and argon2id (PHP-compatible) as a module, upgraded at login |
| **Authorization** | Gates and policies (`authz.Authorize(c, "update", post)`), Before hooks, `.auth.Can` in templates |
| **Rate limiting** | Named and inline limits per user or IP, combined limits, 429 with `Retry-After`; attempt counters for login throttling; signed URLs |
| **Queues** | Jobs as plain structs; database (`SKIP LOCKED`), Redis, sync and memory drivers; retries with backoff, timeouts, delays, priorities, concurrency; chains, batches with callbacks, failed jobs with retry; graceful drain on deploys |
| **Events** | Typed events, function and struct listeners, queued listeners |
| **Scheduler** | A timetable in Go (`s.Command("reports:send").DailyAt("08:00")`), cron expressions, time zones, `WithoutOverlapping`, `OnOneServer`; `schedule:run` or `schedule:work` |
| **Mail** | SMTP, Amazon SES, Mailgun, Postmark and Resend without SDKs; HTML from your templates with a text version made for you; queued mail; a local preview at `/_cogwheel/mail` |
| **Notifications** | Mail, database inbox and Slack channels, queued or not |
| **Cache** | File, memory, database and Redis stores; `Remember` with stampede protection, tags, atomic locks |
| **Storage** | Local disks (sandboxed with `os.Root`) and S3-compatible buckets (S3, R2, MinIO, Spaces, GCS); uploads, public and temporary URLs |
| **Redis** | A built-in client (RESP2, pooling, TLS, Lua scripts) used by the cache, queues, sessions, rate limits and broadcasting |
| **Broadcasting** | A WebSocket server inside your app speaking the Pusher protocol; public, private and presence channels with rules in Go; client events; Server-Sent Events; a JS client served by the app; Redis pub/sub across servers |
| **Testing** | `apptest`: requests in-process with cookies, `ActingAs`, CSRF handled; assertions for status, HTML, JSON paths, validation errors, the session and Inertia pages; database assertions and `RefreshDatabase`; fakes for mail, queues, events and storage; time travel through a framework-wide clock; `make:test` |
| **Dev dashboard** | `/_cogwheel/dashboard` in development: requests with their queries (N+1 and slow queries flagged), jobs, mail, logs at every level and cache operations, kept across `cogwheel dev` restarts |
| **API tooling** | API resources (`resource.One/Many/Paginated`, conditional fields, loaded relations, `make:resource`); versioning by URL or header with deprecation headers; OpenAPI 3.1 built from routes and request structs (validation rules become schema constraints), browsable at `/_cogwheel/docs` |
| **Production** | `/health` and `/ready` checks, Prometheus metrics, OpenTelemetry tracing over OTLP (requests, queries, jobs, outgoing calls), maintenance mode (`down`/`up`), restarts without downtime on `SIGHUP`, request size limits; `make:docker` (a ~30 MB distroless image) and `make:systemd` |
| **Packages** | `cogwheel install` adds a package and registers its service providers, publishing its config, migrations and environment keys |
| **Editors** | A VS Code extension: go to route, links from view, Inertia page and route names, snippets |
| **Frontend** | An Inertia.js adapter (partial reloads, deferred, optional and merge props, asset versioning); htmx helpers for `HX-*` headers and rendering one block of a template; Vite with hot reload |
| **Translations** | JSON files per locale or group, `:placeholders`, plurals with per-language rules, locale from `?lang=`, session or `Accept-Language`, translated validation messages |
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

| Benchmark | Cogwheel | Gin | Echo | chi | ServeMux |
|---|---:|---:|---:|---:|---:|
| Static route | **19 ns** | 23 ns | 23 ns | 112 ns | 52 ns |
| One parameter | 31 ns | 25 ns | **24 ns** | 192 ns | 66 ns |
| Three parameters | 52 ns | **43 ns** | 46 ns | 273 ns | 169 ns |
| Catch-all | 48 ns | 45 ns | **43 ns** | 258 ns | 341 ns |
| All 100 routes | 3.8 µs | **3.3 µs** | 3.8 µs | 22.0 µs | 10.9 µs |
| Allocations (all routes) | **0** | 4 | **0** | 336 | 141 |

Cogwheel's pooled `Context` is safe to pass to libraries that watch it from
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

[examples/blog](examples/blog) is a blog generated with `cogwheel new` and the
generators: server-rendered pages with accounts, an admin area, a policy that lets only authors edit their
posts, forms, validation, flash messages and English/Spanish translations, a JSON
API written to with API tokens, a welcome email sent from the queue and a daily
report sent by the scheduler, tested end to end on all three databases.

## Development

```bash
git clone https://github.com/isurutmv/cogwheel.git && cd cogwheel
make test     # unit tests
make race     # with the race detector
make test-sqlite                                 # database layer on SQLite
make db-up && make test-integration              # ...and on PostgreSQL, MySQL and Redis (Docker)
make bench    # Cogwheel micro-benchmarks
make lint     # golangci-lint
make install  # install the cogwheel CLI
```

Start with the [tutorial](docs/tutorial.md); the rest of the documentation lives in [docs/](docs/README.md) and is published at [cogwheel-two.vercel.app/docs](https://cogwheel-two.vercel.app/docs/) (the site's source is in [website/](website/README.md)). Contributions: see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT
