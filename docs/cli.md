# The `cogwheel` CLI

The `cogwheel` command creates projects, generates code, runs the development server
and builds production binaries. Commands it doesn't know are passed to your
application's own binary, so `cogwheel route:list` works like `php artisan route:list`.

## Installing

```bash
go install github.com/isurutmv/cogwheel/cmd/cogwheel@latest
```

Or, from a checkout of the framework (to work on Cogwheel itself):

```bash
git clone https://github.com/isurutmv/cogwheel.git
cd cogwheel
go install ./cmd/cogwheel
```

## Creating a project

```bash
cogwheel new blog
cogwheel new blog --module=github.com/you/blog --database=postgres
cogwheel new blog --stack=react   # a starter kit: auth pages and a live demo
cd blog
cogwheel migrate
cogwheel dev
```

`cogwheel new`:

1. copies the application skeleton (including a `User` model, its migration,
   factory and seeder) and generates the typed model code,
2. writes `go.mod` and runs `go mod tidy`, which adds the database driver,
3. creates `.env` from `.env.example` with a fresh `APP_KEY`,
4. for the react and vue kits, runs `npm install`,
5. runs `git init` (skip with `--no-git`).

| Option | Meaning |
|---|---|
| `--module=` | Go module path. Default: the directory name |
| `--database=` | `sqlite` (default, a file in `database/`), `postgres` or `mysql` |
| `--stack=` | Starter kit: `web` (default), `htmx`, `react`, `vue` or `api`; see [starter kits](starter-kits.md) |
| `--auth` | Add the login, registration and password reset pages to the `web` stack (the other kits include them) |
| `--no-npm` | Skip `npm install` for the `react` and `vue` kits |
| `--framework=` | Use a local Cogwheel checkout (adds a `replace` directive) |
| `--no-git` | Don't initialize a git repository |
| `--force` | Create the project in a directory that isn't empty |

A `cogwheel` installed with `go install ...@version` pins new projects to that same
framework version. A `cogwheel` built from a checkout points new projects at that
checkout with a `replace` directive, so framework changes show up immediately.

See [the generated layout](#project-layout) below.

## The development server

```bash
cogwheel dev
```

- Builds `./cmd/app` and runs `serve --queue --schedule`, so a queue worker and the
  scheduler run inside the dev server and queued jobs and scheduled tasks just work.
  When a Go file, `go.mod`, `go.sum` or `.env` changes, it rebuilds and restarts the
  app gracefully.
- Sent mail is saved and listed at `/_cogwheel/mail` (with `MAIL_MAILER=preview`, the
  default in new projects).
- If a build fails, the last working version keeps running, the terminal shows the
  compiler errors, and the browser shows them too. Fix and save to recover.
- Editing views, translations (`resources/`) or public files (`public/`) reloads the
  browser without a rebuild, because with `APP_ENV=local` the app reads them from disk.
- Projects with `.templ` files get `templ generate` before every build, and editing a
  `.templ` file rebuilds (see [views](views.md#templ)).
- Projects with a `vite.config.js` (and npm) get `npm run dev` started alongside;
  Vite handles JavaScript and CSS changes itself (see [views](views.md#vite)).
- A small proxy sits in front of the app. It keeps the port open during restarts
  (requests wait instead of failing) and injects a live-reload script into HTML pages,
  so the browser refreshes after every change.

| Option | Meaning |
|---|---|
| `--addr=` | Address to serve on. Default: `APP_ADDR` from `.env`, or `:8000` |
| `--no-proxy` | Run the app directly, without the proxy and live reload |
| `--interval=300ms` | How often to check for changes |

The watcher ignores `storage/`, `bin/`, `vendor/`, `node_modules/`, hidden
directories, test files and editor swap files. Build artifacts go to
`storage/framework/dev/`.

> **macOS tip:** macOS scans every newly built binary the first time it runs, which
> adds about 0.3 s to each restart. Adding your terminal app under **System Settings →
> Privacy & Security → Developer Tools** removes that delay.

## Generators

| Command | Creates |
|---|---|
| `cogwheel make:controller PostController` | a controller with an `Index` action |
| `cogwheel make:controller PostController --resource` | all seven resource actions |
| `cogwheel make:controller PostController --api` | API resource actions (no create/edit forms) |
| `cogwheel make:controller Admin/UserController` | a controller in the `admin` package |
| `cogwheel make:middleware EnsureTokenIsValid` | middleware in `app/http/middleware` |
| `cogwheel make:request StorePostRequest` | an input struct in `app/http/requests` |
| `cogwheel make:resource PostResource` | an API resource in `app/http/resources`, listing the model's fields (`--model=` to pick it); see [API resources](api-resources.md) |
| `cogwheel install github.com/acme/pkg` | add a package and register its providers; `cogwheel uninstall` removes it; see [packages](packages.md) |
| `cogwheel make:docker` | a `Dockerfile` and `.dockerignore` for a small production image; see [deployment](deployment.md#docker) |
| `cogwheel make:systemd` | systemd units for the server, workers and scheduler (`--user=`, `--dir=`) |
| `cogwheel make:test PostTest` | a test in `tests/` that boots the app (`--unit` for a plain Go test); see [testing](testing.md) |
| `cogwheel make:auth` | login, registration, password reset and email verification pages, with routes and tests (see [authentication](auth.md#starter-kit)) |
| `cogwheel make:policy PostPolicy` | a policy in `app/policies` (`--model` names the model), registered in `AuthServiceProvider` |
| `cogwheel make:provider BillingServiceProvider` | a provider, registered in `bootstrap/providers.go` |
| `cogwheel make:job SendWelcomeEmail` | a queued job in `app/jobs`, registered in `app/jobs/jobs.go` |
| `cogwheel make:notification InvoicePaid` | a notification in `app/notifications`, registered in `app/notifications/notifications.go` |
| `cogwheel make:event UserRegistered` | an event in `app/events` |
| `cogwheel make:listener SendWelcomeEmail --event=UserRegistered` | a listener in `app/listeners`, registered in `EventServiceProvider` (`--queued` runs it on a worker) |
| `cogwheel make:command SendReports` | a console command, registered in `bootstrap/commands.go` |
| `cogwheel make:model Post` | a model in `app/models`, plus its typed code |
| `cogwheel make:model Post -mfsc` | ...with a migration, factory, seeder and controller (`-r` resource, `--api`) |
| `cogwheel make:model Post --all` | ...with all of them and a resource controller |
| `cogwheel make:migration create_posts_table` | a migration, registered in `database/migrations/migrations.go` |
| `cogwheel make:migration add_slug_to_posts_table` | a migration that changes `posts` (`--create=`/`--table=` to be explicit) |
| `cogwheel make:seeder PostSeeder` | a seeder, registered in `database/seeders/seeders.go` |
| `cogwheel make:factory PostFactory` | a factory function `factories.Post()` (`--model=` to pick the model) |
| `cogwheel generate` | regenerate the typed ORM code for `app/models` (`--dir=` for another directory) |
| `cogwheel make:view posts.index` | a page in `resources/views/posts/index.html` extending `layouts/app` (`--partial`, `--component`) |
| `cogwheel make:session-table` | the migration for the database session driver |
| `cogwheel make:cache-table` | the migration for the database cache driver |
| `cogwheel make:notifications-table` | the migration for the database notification channel |
| `cogwheel make:queue-table` | the migration for the database queue driver (jobs, batches, failed jobs) |

- Names are normalized: `post`, `Post` and `post_controller` all produce
  `PostController` in `post_controller.go`. Controllers, providers and requests get
  their suffix added if it's missing.
- Existing files are never overwritten unless you pass `--force`.
- Providers, commands, migrations and seeders are registered automatically by
  inserting a line above the `// cogwheel:providers`, `// cogwheel:commands`,
  `// cogwheel:migrations` and `// cogwheel:seeders` markers. Keep those comments.
- Migration files start with a timestamp; migrations made in the same second get
  increasing timestamps so they still run in the order you created them.
- `cogwheel generate` runs by itself before `cogwheel dev` rebuilds, before
  `cogwheel build`, and before project commands such as `cogwheel migrate`, so the
  typed code never goes stale. The generated `*_gen.go` files are meant to be
  committed; `go generate ./...` regenerates them too.
- `make:command` names the command `app:<kebab-name>`; pass `--command=reports:send`
  to choose another.

More generators (jobs, events, policies) arrive with the phases that add those
features.

## Production builds

```bash
cogwheel build                       # bin/<name> for this machine
cogwheel build --os=linux --arch=amd64
cogwheel build -o dist/app --tags=netgo
```

Builds are static (`CGO_ENABLED=0`), stripped and reproducible (`-trimpath`).
Views, translations and public files are embedded, so the binary is all you deploy.
Projects using templ get `templ generate` first, and Vite projects `npm run build`
(skip it with `--no-assets`).

```bash
APP_ENV=production APP_KEY=... ./bin/blog serve
```

## Your application's commands

The project binary is also its console. Through `cogwheel` or directly:

```bash
cogwheel route:list            # same as: go run ./cmd/app route:list
cogwheel about
cogwheel key:generate
cogwheel app:send-reports --queue=high
./bin/blog serve --addr=:9000
```

Built-in commands:

| Command | Purpose |
|---|---|
| `serve` | Serve HTTP (`--addr` overrides `APP_ADDR`) with graceful shutdown |
| `route:list` | List routes with names and handlers (`--method`, `--name`, `--path`, `--json`) |
| `about` | Show application and environment information (`--json`) |
| `down`, `up` | Maintenance mode; see [deployment](deployment.md#maintenance-mode) |
| `key:generate` | Write a new `APP_KEY` to `.env` (`--show` prints it; asks before replacing an existing key unless `--force`) |
| `migrate`, `migrate:*`, `db:*` | Run migrations and seeders; see [migrations](migrations.md#commands) |
| `openapi:export` | Write the OpenAPI description of the API (`--output=file`); see [OpenAPI](openapi.md) |
| `list`, `help <command>` | Discover commands and their options |

Writing your own commands is covered in [console commands](console.md).

## Project layout

```
blog/
├── cmd/app/main.go          entry point: HTTP server and console
├── app/
│   ├── console/commands/    console commands
│   ├── events/              events (cogwheel make:event)
│   ├── jobs/                queued jobs, listed in jobs.go (cogwheel make:job)
│   ├── listeners/           event listeners (cogwheel make:listener)
│   ├── notifications/       notifications, listed in notifications.go
│   ├── http/
│   │   ├── controllers/
│   │   ├── middleware/
│   │   └── requests/        input structs with validation rules (c.Validate)
│   ├── models/              models; *_gen.go is generated by cogwheel generate
│   ├── policies/            authorization policies (cogwheel make:policy)
│   └── providers/           service providers (Database, Infrastructure, Web, Auth, Event, App)
├── bootstrap/               app.go (wiring), providers.go, commands.go, database.go (driver import)
├── config/                  typed configuration (app, auth, cache, database, filesystems, hashing, logging, mail, queue, redis, session)
├── database/
│   ├── migrations/          migrations and the list that registers them
│   ├── seeders/             seeders (DatabaseSeeder runs by default)
│   ├── factories/           model factories
│   └── database.sqlite      the SQLite database (git-ignored)
├── public/                  static files, served at / when no route matches: /assets/*, /favicon.svg, /robots.txt
├── resources/
│   ├── views/               templates: layouts/, partials/, components/, emails/, pages
│   └── lang/                translations (en.json, es.json, es/validation.json...)
├── routes/                  web.go, api.go, console.go (the schedule); auth.go after cogwheel make:auth
├── storage/                 logs, sessions, framework files (git-ignored)
├── tests/                   tests that boot the app (go test ./...): main_test.go has newApp
├── resources.go             embeds public/, resources/views/ and resources/lang/ into the binary
├── .env / .env.example      (.env.testing: settings for tests, on PostgreSQL and MySQL)
└── go.mod
```
