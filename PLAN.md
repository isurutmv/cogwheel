# Cogwheel — A Laravel-class Framework for Go

> **Cogwheel** is a working codename. Renaming it is cheap now and expensive after v0.1.
>
> **Progress:** Phase 0 ✅ · Phase 1 ✅ · Phase 2 ✅ · Phase 3 ✅ · Phase 4 ✅ (MVP) · Phase 5 ✅ · Phase 6 ✅ · Phase 7 ✅ · Phase 8 ✅ · Phase 9 ✅ (v1.0)

## 1. Vision

Give Go developers the **productivity of Laravel**: one command to start a project, generators for everything,
batteries included. Keep the **speed, type safety and single-binary deploys** of Go.

```bash
cogwheel new blog
cd blog
cogwheel make:model Post --migration --controller --resource
cogwheel migrate
cogwheel dev            # hot reload + Vite, http://localhost:8000
cogwheel build          # one static binary with assets, views and migrations embedded
```

### Guiding principles

1. **Laravel ergonomics, Go idioms.** Familiar names (routes, controllers, migrations, jobs, policies),
   but explicit errors, `context.Context` everywhere, and no hidden global state you can't test.
2. **Fast by construction.** Reflection and dynamic lookups happen at boot or at generate time, not per request.
   Code generation replaces runtime magic (typed ORM, validators, route helpers).
3. **Pay for what you use.** Every subsystem is its own package. If you don't import the queue, it isn't in your binary.
   Heavy third-party drivers (AWS, GCP) live in separate Go modules.
4. **`net/http` compatible.** Any standard `http.Handler` or middleware works. HTTP/2 and HTTP/3 work, and
   the existing Go ecosystem is usable.
5. **Convention over configuration, with escape hatches.** Sensible defaults; everything can be swapped through
   the service container.
6. **Performance budgets enforced in CI.** Benchmarks run on every PR; regressions fail the build.

### Why another framework? (positioning)

| Existing | Gap Cogwheel fills |
|---|---|
| Gin / Echo / Fiber / chi | Routers, not full-stack frameworks: no ORM, migrations, queues, auth or generators |
| Goravel (Laravel-inspired) | Wraps GORM (reflection-heavy); facade-style globals; less focus on raw speed |
| Buffalo | Rails-inspired, effectively unmaintained |
| Beego / Revel | Older designs, pre-generics |

**Differentiators:** codegen typed ORM, strict perf budget, single-binary deploys, first-class templ + Inertia + HTMX,
automatic OpenAPI from routes + request structs, built-in dev dashboard.

---

## 2. Key Architecture Decisions

| # | Decision | Choice | Why |
|---|---|---|---|
| 1 | HTTP engine | `net/http` + custom radix-tree router | Ecosystem compat, HTTP/2/3. Zero-alloc routing + pooled contexts gets within a few % of fasthttp |
| 2 | Handler signature | `func(c *http.Context) error` | Centralized error handling (validation → 422, not found → 404, panics → error page) |
| 3 | Dependency injection | Generic typed container + service providers (`Register`/`Boot`) | Laravel-familiar; resolution done once at boot, not per request |
| 4 | ORM | Own query builder + **code-generated typed models** | Compile-time safe queries, no per-row reflection. Eloquent-like API |
| 5 | DB drivers | PostgreSQL (pgx), MySQL, SQLite (pure-Go option) | Covers 95% of apps; pgx is the fastest Postgres driver |
| 6 | Views | `templ` first-class, `html/template` supported | templ is type-safe and compiled; html/template needs no extra tooling |
| 7 | Frontend | Vite integration, Inertia.js adapter, HTMX helpers | Matches what Laravel devs use today |
| 8 | Config | `.env` + typed Go config structs in `config/` | Compile-time checked config instead of string keys |
| 9 | Logging | `log/slog` with channels (stack, daily file, JSON stderr) | Standard library, structured, fast |
| 10 | Facades | Optional `facades` package over explicit DI | Convenience for those who want it; core never depends on globals |
| 11 | Go version | Go 1.26+ (matches your installed 1.26.3); support the latest two releases | Generics, range-over-func iterators, slog, enhanced ServeMux |
| 12 | Repo layout | Monorepo; core = one module, heavy drivers = sub-modules | Simple versioning; users don't pull the AWS SDK unless they use S3 |
| 13 | License | MIT | Same as Laravel; maximum adoption |

---

## 3. Framework Repository Layout

```
cogwheel/                         (github.com/isurutmv/cogwheel)
├── cmd/cogwheel/                 # Global CLI entry point
├── internal/cli/               # CLI commands: new, make:*, dev (watcher + live-reload proxy), build, project passthrough
├── foundation/                 # Application, kernel, lifecycle, service providers
├── container/                  # Generic DI container
├── env/                        # .env loading, typed getters (config itself is typed Go structs)
├── http/                       # Context, request, response, cookies, uploads
│   │                           # (router, groups, named routes, resources, binding, errors live here)
│   └── middleware/             # CORS, recover, logger, gzip, request ID, timeout, body limit, secure headers (+ CSRF, rate limit later)
├── validation/                 # Rules, struct tags, form requests, messages, i18n
├── database/                   # Connections, transactions, query builder, dialects (one package)
│   ├── schema/                 # Blueprint schema builder (create/alter tables)
│   ├── migrate/                # Migrator (up, rollback, reset, fresh, status, locking) + migrate/db:* commands
│   ├── seed/  factory/         # Seeders, model factories
├── fake/                       # Fake data for factories and tests
├── orm/                        # Model runtime: typed tables/columns, relations, eager loading, scopes, hooks, soft deletes, pagination
├── internal/ormgen/            # Code generator for typed models (`cogwheel generate`)
├── integration/                # Separate module: database tests on SQLite, PostgreSQL, MySQL (keeps drivers out of go.mod)
├── auth/                       # Guards (session, token, JWT), users, password reset, email verification
├── authz/                      # Gates and policies
├── session/                    # cookie, file, database, redis, memory drivers, CSRF
├── redis/                      # Redis client (RESP2, pooling, TLS, Lua scripts)
├── cache/                      # memory, redis, file, database; Remember, tags, atomic locks
├── queue/                      # redis, database, sync, memory drivers; workers, retries, batches, chains, failed jobs
├── event/                      # Events, sync + queued listeners
├── schedule/                   # Cron-style task scheduler, overlap protection, single-server locks
├── mail/                       # SMTP + API transports (SES, Mailgun, Postmark, Resend), queued mail, preview
├── notify/                     # mail, database, slack channels
├── storage/                    # Local disks (os.Root) and S3-compatible buckets (S3, R2, MinIO, GCS)
├── broadcast/                  # WebSocket hub, channels, presence, SSE
├── view/                       # templ + html/template engines, layouts, Vite manifest
├── inertia/                    # Inertia.js server adapter
├── i18n/                       # Translations, pluralization
├── crypt/  hash/               # AES-GCM encryption with APP_KEY; bcrypt/argon2id
├── logging/                    # slog channels
├── console/                    # Command framework: Laravel-style signatures, help, output, tables, prompts
├── apptest/                    # HTTP test client, DB refresh, fakes (mail, queue, events, storage); clock/ moves time
├── support/                    # Generic collections, string helpers, Carbon-like time helpers
├── devtools/                   # Dev dashboard (requests, queries, jobs, mail, logs, cache)
├── openapi/                    # OpenAPI 3.1 generation from routes + request/response types
├── resource/                   # API resources: models shaped into JSON, pagination envelopes
├── stubs/                      # Templates used by make:* generators
├── skeleton/                   # The default project template used by `cogwheel new`
├── examples/                   # hello (single file), blog (CRUD API on all three databases)
├── benchmarks/                 # Perf suite vs gin/echo/chi/fiber; CI budget checks
└── docs/                       # Documentation site source
```

---

## 4. Generated Project Layout (what `cogwheel new` creates)

```
blog/
├── cmd/app/main.go             # Boots the app; binary doubles as the console (./app serve, ./app migrate)
├── app/
│   ├── http/
│   │   ├── controllers/
│   │   ├── middleware/
│   │   └── requests/           # Form requests (validation structs)
│   ├── models/                 # Model definitions (source of truth for codegen)
│   ├── jobs/   events/   listeners/
│   ├── mail/   notifications/  policies/
│   ├── providers/              # AppServiceProvider, RouteServiceProvider, ...
│   └── console/commands/
├── bootstrap/app.go            # Wires providers, middleware, exception handling
├── config/                     # app.go, database.go, cache.go, queue.go, mail.go ... (typed)
├── database/
│   ├── migrations/
│   ├── seeders/
│   └── factories/
├── resources/
│   ├── views/                  # .templ or .html
│   ├── js/   css/              # Vite entry points
│   └── lang/
├── routes/
│   ├── web.go   api.go   console.go   channels.go
├── storage/  (app, logs, framework/cache)
├── public/
├── tests/
├── .env  .env.example
├── cogwheel.yaml                 # CLI settings (dev watcher paths, build flags)
├── vite.config.js  package.json
└── go.mod
```

---

## 5. Developer Experience Targets (the API we're designing toward)

**Routes** — `routes/web.go`
```go
func Web(r *http.Router) {
    r.Get("/", controllers.Home).Name("home")

    r.Middleware(middleware.Auth).Group("/dashboard", func(r *http.Router) {
        r.Resource("posts", &controllers.PostController{})   // index, create, store, show, edit, update, destroy
        r.Get("/posts/{post}/publish", controllers.PublishPost).Name("posts.publish")
    })
}
```

**Controller with validation**
```go
type StorePost struct {
    Title string `form:"title" validate:"required,max=255"`
    Body  string `form:"body"  validate:"required"`
}

func (pc *PostController) Store(c *http.Context) error {
    var req requests.StorePost
    if err := c.Validate(&req); err != nil {
        return err // web: redirect back with errors + old input; API: 422 JSON
    }
    post, err := models.Posts.Create(c, models.Post{
        Title: req.Title, Body: req.Body, UserID: auth.User(c).ID,
    })
    if err != nil {
        return err
    }
    c.Flash("status", "Post created!") // Phase 4 (sessions)
    return c.RedirectRoute("posts.show", post.ID)
}
```

**Typed ORM queries** (generated from `app/models`)
```go
page, err := models.Posts.Query().
    Where(posts.Published.IsTrue(), posts.CreatedAt.After(lastWeek)).
    With(posts.Author, posts.Comments).
    OrderBy(posts.CreatedAt.Desc()).
    Paginate(ctx, c.QueryInt("page", 1), 15)
```

**Migration**
```go
func (CreatePostsTable) Up(s *schema.Builder) error {
    return s.Create("posts", func(t *schema.Blueprint) {
        t.ID()
        t.ForeignID("user_id").Constrained().CascadeOnDelete()
        t.String("title")
        t.Text("body")
        t.Boolean("published").Default(false)
        t.Timestamps()
        t.SoftDeletes()
    })
}
```

**Jobs, events, scheduling**
```go
queue.Dispatch(ctx, jobs.SendWelcomeEmail{UserID: user.ID}).Delay(5 * time.Minute)
events.Dispatch(ctx, events.OrderShipped{Order: order})
s.Command("reports:daily").DailyAt("02:00").WithoutOverlapping().OnOneServer()
```

**Tests**
```go
func TestCreatePost(t *testing.T) {
    app := apptest.New(t, bootstrap.App).RefreshDatabase(migrations.All()...)
    user := factories.User().MustCreate(app)

    app.ActingAs(user).
        Post("/dashboard/posts", apptest.Form{"title": "Hello", "body": "World"}).
        AssertRedirect("/dashboard/posts/1")

    app.AssertDatabaseHas("posts", apptest.Row{"title": "Hello"})
}
```

---

## 6. CLI Design

Two layers, like `laravel` + `php artisan`:

1. **Global `cogwheel` binary** (installed once with `go install`):
   - `cogwheel new <name>` — scaffold from `skeleton/` with interactive options (DB, frontend stack, auth starter kit)
   - `cogwheel make:*` — generators that only write files, so they work without compiling the project
   - `cogwheel dev` — file watcher (fsnotify) → incremental rebuild → graceful restart; runs Vite and `templ generate --watch` alongside
   - `cogwheel build` — production binary (`-trimpath -ldflags="-s -w"`, CGO off), assets/views/migrations embedded via `embed.FS`
   - Any other command is proxied to the project binary (`go run ./cmd/app <cmd>`)

2. **Project console** (compiled into your app, so it knows your models and commands):
   - `serve`, `migrate`, `migrate:rollback`, `migrate:fresh --seed`, `migrate:status`, `db:seed`
   - `route:list`, `queue:work`, `queue:retry`, `schedule:run`, `schedule:work`
   - `key:generate`, `down` / `up` (maintenance mode), `config:show`, `about`
   - Custom commands from `app/console/commands`

**Generators:** `make:controller`, `make:model` (`-m -c -r -f -s` combos), `make:migration`, `make:request`,
`make:middleware`, `make:job`, `make:event`, `make:listener`, `make:mail`, `make:notification`, `make:policy`,
`make:provider`, `make:command`, `make:seeder`, `make:factory`, `make:test`, `make:resource`, `make:auth`.

---

## 7. Performance Plan

| Area | Technique | Budget (Apple M-series / modern x86) |
|---|---|---|
| Routing | Radix tree, precomputed middleware chains, no regex on static paths | 0 allocs for static routes; < 100 ns lookup |
| Request context | `sync.Pool` reuse, lazy parsing of query/form/cookies | ≤ 1 alloc per request for hello world |
| JSON | Pluggable encoder (stdlib `encoding/json/v2` when stable, or sonic/go-json) | Within 10% of raw encoder |
| Validation | Struct metadata cached per type at first use; optional codegen | No reflection walk after first call |
| ORM | Generated scanners (no reflection per row), prepared statement cache, pgx native | Within 15% of hand-written `database/sql` |
| Boot | Providers registered eagerly, booted lazily (deferred providers) | Cold start < 50 ms |
| Memory | No per-request goroutines unless needed; pooled buffers | Hello world RSS < 15 MB |

CI runs `go test -bench` against Gin, Echo, chi and Fiber on the same machine and fails a PR on > 5% regression.
Load tests (k6/wrk) on a reference CRUD app for each release.

---

## 8. Roadmap

Each phase ends with something usable and released (tagged `v0.x`).

### Phase 0 — Foundations ✅
- Repo, Go module, MIT license, contribution guide
- CI: `go vet`, golangci-lint, `go test -race`, coverage, benchmarks
- Docs (Markdown in `docs/`; a site generator comes later)
- **Done when:** CI green on an empty package structure

### Phase 1 — Core runtime ✅
- `foundation` (Application, providers, lifecycle, graceful shutdown)
- `container`, `env` (.env + typed getters), `logging` (slog channels)
- `http` router: params, wildcards, groups, named routes, URL generation, resources, middleware chains
- `http.Context`: binding (JSON/form/query/path), responses (JSON, HTML, files, streams, redirects), cookies
- Core middleware: recover, logger, request ID, CORS, gzip, timeout, secure headers
- Error handling: dev error page with stack trace + source, JSON errors for APIs
- **Done when:** a hello-world app beats chi and matches Gin/Echo in benchmarks
  (result: 6× faster than chi, fastest on static routes, within ~10% of Gin/Echo on parameter routes; see README)

### Phase 2 — CLI and scaffolding ✅
- `console` command framework (signatures, help, colors, tables, prompts)
- Global `cogwheel` CLI: `new`, `make:*` (controller, middleware, request, provider, command), `dev` (hot reload), `build`
- Project console: `serve`, `route:list`, `key:generate`, `about`
- Default project skeleton
- **Done when:** `cogwheel new demo && cd demo && cogwheel dev` serves a welcome page and reloads on save
  (result: also live-reloads the browser, shows build errors in it, and keeps the port open during restarts;
  covered by an end-to-end test that generates, compiles and drives a project)

### Phase 3 — Database layer ✅
- Connections and pooling for Postgres, MySQL, SQLite; read/write splitting; transactions
- Query builder (select, joins, where groups, aggregates, upserts, chunking, cursors)
- Schema builder + migrator (embedded migrations, rollback, fresh, status, locking for concurrent deploys)
- Seeders and factories (with faker)
- ORM codegen: models, typed columns, relations (hasOne, hasMany, belongsTo, manyToMany, polymorphic),
  eager loading, scopes, timestamps, soft deletes, model hooks, pagination (offset + cursor), JSON serialization
- Generators: `make:model`, `make:migration`, `make:seeder`, `make:factory`
- **Done when:** a CRUD blog runs on all three databases with typed queries
  (result: `examples/blog` passes its API test on SQLite, PostgreSQL 16 and MySQL 8.4; the
  integration suite covers the builder, schema, migrator, ORM and factories on all three; the
  ORM loads 100 rows within ~1% of hand-written `database/sql`)
- Design notes, where the result differs from the sketch above:
  - Typed columns hang off the generated table (`models.Posts.Title`) instead of a package per
    model (`posts.Title`), so scopes written in `app/models` can use them without import cycles.
    `posts := models.Posts` gives the same reading.
  - PostgreSQL goes through pgx's `database/sql` adapter, so all three drivers share one code path.
  - Drivers are imported by the project (`bootstrap/database.go`), not the framework, which keeps
    the framework dependency-free. The pure-Go SQLite driver needs Go 1.26.
  - Transactions travel in `context.Context`; nested calls become savepoints.
  - Providers can contribute console commands (`foundation.CommandProvider`); the project's
    `DatabaseServiceProvider` adds `migrate` and `db:*` that way.
  - The race detector caught `database/sql` calling `Done()` on the pooled `http.Context` from a
    background goroutine after the Context was recycled (a nil dereference was possible). The
    context.Context methods now read the request through an atomic pointer: still 0 allocations,
    about 3 ns per request (static route 16 → 19 ns).

### Phase 4 — Web essentials  → **MVP / v0.5** ✅
- Validation (rules, custom rules, messages, form requests, error bags, old input)
- Sessions (cookie, file, redis, database), flash messages, CSRF
- Views: templ + html/template, layouts, components, Vite manifest helper, static files
- i18n
- **Done when:** a full server-rendered app with forms and validation can be built end-to-end
  (result: `examples/blog` has server-rendered posts and comments with create/edit/delete forms,
  validation errors with old input, flash messages, CSRF, PUT/DELETE through method override,
  English/Spanish pages and validation messages, and a custom 404, tested end to end on SQLite,
  PostgreSQL and MySQL)
- Design notes:
  - `html/template` is the default view layer, so new projects need no extra tooling; templ
    components render through `c.Render` because Cogwheel only needs their `Render(ctx, w)`
    method, and `cogwheel dev`/`build` run `templ generate` when `.templ` files exist.
  - The Redis session driver moves to Phase 6, together with the Redis client that cache and
    queues need. Custom stores plug in through `session.Store` today.
  - Encryption (`crypt`, AES-256-GCM with APP_KEY and key rotation) moved here from Phase 5,
    because cookie sessions need it.
  - `foundation.Routing.Public` serves `public/` when no route matches, outside the session
    middleware; API route names get an `api.` prefix so API and web resources can share names.
  - The CI performance budget caught a validation check that added an allocation to every error
    response (404 +32%); it was replaced with an allocation-free unwrap.

### Phase 5 — Auth and security ✅
- Hashing (bcrypt, argon2id); encryption with APP_KEY already shipped in Phase 4
- Auth guards: session, API tokens (Sanctum-style), JWT
- Gates and policies (`authz.Allows(c, "update", post)`)
- Rate limiting (memory/redis), signed URLs
- `make:auth` starter kit: login, register, logout, password reset, email verification, remember me
- **Done when:** a scaffolded app has working auth with tests
  (result: `cogwheel make:auth` adds the pages, routes and end-to-end tests for registration, email
  verification, login with throttling, logout and password resets; the CLI's end-to-end test
  generates a project, runs it and runs those tests. `examples/blog` has accounts, a post policy
  and API tokens for writes, tested on SQLite, PostgreSQL and MySQL)
- Design notes:
  - The default hasher is PBKDF2-HMAC-SHA256 (600,000 iterations, from the standard library), so
    the framework keeps zero dependencies; bcrypt and argon2id live in the `hash/xcrypto` module
    with PHP-compatible formats, and any registered format verifies and is upgraded at login.
  - The user model implements small interfaces (`AuthID`, `AuthPassword`, ...) with an `Auth`
    prefix so they never clash with fields; `auth.ORM` builds the user provider from a generated
    table.
  - Remember-me cookies are encrypted and carry a fingerprint of the password hash, so changing
    the password or logging out invalidates them everywhere. API tokens and reset tokens are
    stored as SHA-256 hashes.
  - Policies are plain structs whose methods are named after abilities, found by reflection when
    a check runs (cached per method); abilities without a model take a typed nil.
  - The Redis rate limit store moves to Phase 6 with the Redis client, like Redis sessions;
    `ratelimit.Store` takes custom stores today. Reset and verification links are logged until
    the mail package arrives.
  - Building auth surfaced two framework fixes: SQLite connections now write times in a format the
    driver reads back, and resources take `http.Only`/`http.Except` so actions can get different
    middleware.

### Phase 6 — Async and infrastructure services ✅
- Cache (memory, redis, file, database; Remember, tags, locks)
- Queues + `queue:work` (redis, database, sync; retries, backoff, delays, batches, chains, failed jobs, graceful drain)
- Events + listeners (sync and queued)
- Scheduler (`schedule:run` / `schedule:work`)
- Mail (SMTP, SES, Mailgun, Postmark, Resend; templates; queued; local preview)
- Notifications (mail, database, Slack)
- Storage (local; S3/R2/MinIO and GCS as sub-modules; temporary URLs)
- **Done when:** the reference app sends queued welcome emails and runs scheduled reports
  (result: in `examples/blog`, registering announces `UserRegistered` and a queued listener sends
  the welcome email from a worker; `blog:report` is scheduled daily and emails the numbers through
  a notification. A test checks both on SQLite, PostgreSQL and MySQL, and `cogwheel dev` runs the
  worker and the scheduler inside the dev server)
- Design notes:
  - The framework still has no third-party dependencies. Redis is a small RESP2 client of our own
    (pooling, TLS, ACL auth, Lua scripts, cancellable blocking commands); the mail APIs and S3 are
    plain HTTP, with an in-house AWS Signature V4 signer checked against AWS's published examples.
    So S3, R2, MinIO and GCS (through its S3-compatible API with HMAC keys) live in the framework
    instead of sub-modules.
  - Jobs are registered Go types stored as JSON; workers find them by name. Queued listeners, mail
    and notifications are jobs too. The redis driver bumps the attempt count with a string edit in
    Lua instead of cjson, which would turn empty JSON arrays into objects.
  - The database queue takes jobs with `FOR UPDATE SKIP LOCKED` (added to the query builder as
    `SkipLocked()`); every driver passes the same conformance suite (`queuetest`), as every cache
    store passes `cachetest`.
  - Workers run jobs in goroutines with per-job timeouts; on SIGTERM they stop taking jobs and let
    running ones finish. A job that ignores its context past the timeout is reported and left to
    finish, since a goroutine can't be killed.
  - Mail renders before queueing, so workers don't need the data a message was built from. Local
    mail goes to a preview at `/_cogwheel/mail`, shown in a sandboxed frame.
  - Local disks use `os.Root` (Go 1.24+), so paths and symlinks can't leave the disk.
  - Wiring it into the blog found real bugs, now fixed and tested: SQLite time round-trips (Phase 5),
    listeners registered twice when an app boots twice, a generator mistaking a comment for a
    registration, and the preview frame refused by X-Frame-Options.

### Phase 7 — Realtime and frontend stacks ✅
- Broadcasting: built-in WebSocket server, private/presence channels, SSE; JS client
- Inertia.js adapter (React/Vue/Svelte starter kits)
- HTMX helpers (partials, `HX-*` headers)
- `cogwheel new` options: templ+HTMX, Inertia+React, Inertia+Vue, API-only
- **Done when:** each starter kit ships with auth and a demo page
  (result: `cogwheel new --stack=htmx|react|vue|api`, and `--auth` for the default web stack, create
  projects with login, registration, password reset and email verification, and a notes dashboard
  that updates live in every open tab over a private channel. Each kit ships tests for all of it;
  an end-to-end test generates all five and runs them, and each was also checked in a browser,
  including `cogwheel dev` with Vite hot reload for React and Vue)
- Design notes:
  - Still no third-party dependencies. The WebSocket implementation (RFC 6455: handshake, framing,
    masking, fragmentation, ping/pong, close codes, origin checks, read limits) is our own, in
    `websocket`, with a client `Dial` used by the tests.
  - The broadcasting server speaks the Pusher protocol, as Laravel Reverb does: channel
    authorizations are HMAC signatures bound to one connection, presence members are tracked per
    user across tabs, and other services can publish through the Pusher REST API. Rules for private
    and presence channels are Go functions in `routes/channels.go`. With several servers, events go
    through Redis pub/sub and presence lives in Redis. Pages that only listen can use Server-Sent
    Events instead.
  - The JavaScript client is served by the app at `/broadcasting/client.js`, so the htmx kit needs
    no build step. It reconnects with backoff and resubscribes.
  - The Inertia adapter implements protocol v2: partial reloads, optional, deferred, always and
    merge props, history encryption flags, and asset versions from a hash of Vite's manifest.
    Validation errors reach Inertia's XHRs as a redirect with the errors in the session, as it
    expects, through a new `c.ExpectHTML()`.
  - htmx support renders one `{{block}}` of a page for partial requests (`c.ViewBlock`), so a page
    and its fragments share one template.
  - The kits are overlays (`skeleton/stacks`) composed over the base skeleton and the `make:auth`
    files, so all the generated code is ordinary project code. Svelte works with the adapter but has
    no kit yet.
  - Building the kits found real bugs, now fixed and tested: templ renders with a context derived
    from the request, which hid the session and user from it (`http.FromContext` now finds the
    request through any wrapping); laravel-vite-plugin writes its manifest where the asset version
    wasn't looking; React's fast refresh needs a preamble in development (`{{viteReactRefresh}}`).

### Phase 8 — Testing and developer tools ✅
- Testing package: HTTP client with assertions, `RefreshDatabase`, factories, fakes for mail/queue/events/storage/time
- Telescope-style dev dashboard (requests, queries + N+1 detection, jobs, mail, logs, cache)
- OpenAPI 3.1 generation from routes + request/response structs; Swagger/Scalar UI in dev
- API resources (response transformers) and versioning helpers
- VS Code extension (route/view navigation, snippets)
- **Done when:** `cogwheel make:test` + `go test ./...` covers a scaffolded app; dashboard works in `dev`
  (result: new projects have `tests/` with an `apptest`-based `newApp` and example tests, so
  `go test ./...` passes from the start; the CLI end-to-end test runs `make:test` and `go test ./...`
  in a generated project, and every starter kit's tests now use `apptest`. The dashboard was
  checked in a browser under `cogwheel dev`, recording real requests with their queries and mail)
- Design notes:
  - The testing package is `apptest` (like `httptest`), not `testing`, which would clash with Go's.
    Requests run in-process through the app's handler, with a cookie jar, so sessions and logins
    carry over. CSRF checks are skipped unless asked for, as Laravel does; `ActingAs` sets the
    user for the request without a session or token. A test middleware reads the session as the
    response is written, which is when failed validation flashes its errors, so `AssertInvalid`
    works for form posts as well as 422 JSON.
  - Fakes use small hooks rather than replacing services: `Intercept` on the mail manager, the
    queue manager and the event bus, `storage.Manager.Set`. Time travel needed a framework-wide
    clock: wall-clock decisions (expiry, delays, timestamps, schedules) moved to `clock.Now`,
    while latency measurements stay on `time.Now`.
  - API resources build `resource.Map`s whose conditional values are left out when they don't
    apply. OpenAPI response schemas for resources are learned by transforming an empty model in a
    throwaway request, so no annotations duplicate the resource. Request schemas reuse the
    validation rules, which already describe the input.
  - The dashboard is built on hooks others can use too: a context on query events (tying queries to
    their request or job, which is how N+1 patterns are counted per request), job events, mail
    observers, log taps (records at every level, even those a channel filters out) and cache
    events. Entries persist in a JSON lines file, since `cogwheel dev` restarts the app on every
    change. It has no login, so new projects install it only when `APP_ENV=local`.
  - The VS Code extension is plain JavaScript with no build step and no dependencies; its logic is
    tested with Node's test runner. `route:list --json` gained handler locations; method values
    have none (Go generates their wrapper), so the extension finds them by name.
  - Building it found and fixed the double `api.` prefix on the API kit's route names (Phase 7), and
    request logs that couldn't be tied to their request (`Context.Logger` now adds the request ID).

### Phase 9 — Production readiness and ecosystem → **v1.0** ✅
- Observability: OpenTelemetry tracing, Prometheus metrics, health/readiness endpoints
- Deployment: Dockerfile generator, systemd unit, zero-downtime restart, maintenance mode
- Package system: third-party packages ship a service provider; `cogwheel install <module>` adds and registers it
- Security audit, fuzzing of router/binders/validators
- Full docs, tutorials, reference app (e.g. a blog + API + admin)
- API stability promise and semver policy
- **Done when:** v1.0 is tagged with stability guarantees
  (result: version 1.0.0 with [docs/stability.md](docs/stability.md) as the promise; the tag follows
  the merge to main)
- Design notes:
  - Telemetry stays dependency-free: Prometheus's text format and OTLP/HTTP's JSON encoding are
    small enough to write directly. Traces were checked against a real OpenTelemetry collector, and
    follow W3C trace context across services and into queued jobs (job payloads carry it in Meta).
  - Restarts without downtime hand the listening socket to a new process on `SIGHUP` (the
    approach of tableflip and endless): no connection is refused, a broken build leaves the old
    process serving, and systemd learns the new main PID. Checked with 300 requests during a
    restart, all answered.
  - Maintenance mode is a file in `storage/framework`, so every process on a host notices within a
    second; workers pause and `/ready` answers 503 so load balancers drain the app.
  - The Dockerfile was checked by building and running the API, React and htmx kits: about 30 MB,
    distroless, unprivileged.
  - Packages describe themselves in an optional `cogwheel.json`; without one the installer finds
    exported `...ServiceProvider` types. Local directories install with a replace directive, for
    package authors.
  - The audit found and fixed an open redirect (back URLs could be `//host`), a missing default body
    limit, and, by fuzzing, unbounded allocation in the Redis reply reader. Twelve fuzz targets cover
    the code that parses untrusted input.
  - The tutorial was run step by step in a generated project; the blog gained an admin area, tested
    on all three databases.

---

## 9. Quality Strategy

- **Testing:** unit tests per package, integration tests against real Postgres/MySQL/Redis in CI (Docker services),
  golden-file tests for generators, end-to-end test that runs `cogwheel new` → `make:*` → `migrate` → HTTP checks
- **Fuzzing:** router matching, request binding, validation, template escaping
- **Race detector** on every CI run
- **Docs-first API reviews:** each public API is written as a docs page with examples before it is implemented
- **Compatibility:** test matrix of the latest two Go versions on Linux, macOS, Windows

---

## 10. Risks

| Risk | Mitigation |
|---|---|
| Scope is enormous (Laravel has 10+ years and a large team) | Strict phasing; MVP at Phase 4; say no to features until v1 |
| ORM codegen is the hardest and riskiest part | Ship the query builder first (useful alone); iterate the codegen API with real apps before freezing |
| "Laravel-like" can fight Go idioms (magic, globals) | Explicit context + errors; facades optional; get feedback from Go developers early |
| Performance claims need proof | Public, reproducible benchmark suite from Phase 1 |
| Adoption against established routers | Differentiate on productivity (generators, starter kits, docs), not just speed |

---

## 11. Open Decisions

1. ~~**Final name** (and GitHub org / module path)~~ Decided: Cogwheel, `github.com/isurutmv/cogwheel`
2. **MVP focus:** full-stack server-rendered apps first, or API-first? (plan assumes both, with web first)
3. ~~**Databases in v1:** Postgres + MySQL + SQLite, or Postgres-only first to move faster?~~ Built: all three
4. ~~**ORM approach:** build the codegen ORM (recommended), or wrap an existing one (GORM / ent / bob) to ship sooner?~~ Built: codegen ORM
5. ~~**Default view layer:** templ (recommended) or html/template?~~ Built: html/template by default (no extra tooling), templ components supported
