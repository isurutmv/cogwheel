# Cogwheel documentation

**Getting started**

- [Tutorial](tutorial.md): build a bookmarks app, from `cogwheel new` to a production build
- [The cogwheel CLI](cli.md): `cogwheel new`, `cogwheel dev`, generators, builds, project layout
- [Starter kits](starter-kits.md): `cogwheel new --stack=htmx|react|vue|api`, with auth and a live demo
- [Testing](testing.md): requests in-process, response and database assertions, fakes for mail, queues, events, storage and time
- [The dashboard](dashboard.md): requests, queries with N+1 warnings, jobs, mail, logs and cache in development
- [VS Code](vscode.md): go to routes, links from view, page and route names, snippets

**The basics**

- [Application lifecycle](application.md): `foundation.Application`, service providers, graceful shutdown
- [Configuration](configuration.md): `.env` files, typed config, environments
- [Routing](routing.md): routes, parameters, groups, named routes, resources, static files
- [Requests and responses](requests-and-responses.md): the `Context`, binding input, writing responses
- [Validation](validation.md): rules in struct tags, form requests, custom rules, messages
- [Sessions, flash messages and CSRF](sessions.md): drivers, flash data, old input, CSRF tokens, encryption
- [Views](views.md): templates, layouts, components, form helpers, assets, Vite, templ
- [Translations](i18n.md): JSON translation files, plurals, locale detection, translated validation
- [Middleware](middleware.md): built-in middleware and writing your own
- [Error handling](errors.md): returning errors, debug pages, custom handlers
- [Service container](container.md): dependency injection
- [Logging](logging.md): channels, formats, daily files
- [Console commands](console.md): writing commands, signatures, prompts

**Security**

- [Hashing](hashing.md): password hashing with PBKDF2, bcrypt and argon2id
- [Authentication](auth.md): sessions and remember me, API tokens, JWTs, password resets, email verification, signed URLs
- [Authorization](authorization.md): gates, policies, Before hooks, checks in handlers and templates
- [Rate limiting](rate-limiting.md): throttling routes per user or IP, login attempt limits
- [Security](security.md): what the framework protects against by default, and what stays your job

**Database**

- [Database and query builder](database.md): connections, queries, transactions, replicas
- [Migrations, seeders and factories](migrations.md): schema builder, migrate commands, fake data
- [ORM](orm.md): typed models, relations, eager loading, scopes, soft deletes, pagination
- [Redis](redis.md): the Redis client, commands, Lua scripts

**Infrastructure**

- [Cache](cache.md): file, memory, database and Redis stores; Remember, tags, atomic locks
- [Queues](queues.md): jobs, workers, retries, chains, batches, failed jobs
- [Events](events.md): events, listeners, queued listeners
- [Task scheduling](scheduling.md): a timetable in Go, schedule:run and schedule:work, overlap locks
- [Mail](mail.md): SMTP, SES, Mailgun, Postmark, Resend; templates, queued mail, local preview
- [Notifications](notifications.md): mail, database inbox and Slack channels, queued
- [File storage](storage.md): local disks and S3-compatible buckets, uploads, temporary URLs

**Production**

- [Observability](observability.md): health and readiness checks, Prometheus metrics, tracing
- [Deployment](deployment.md): maintenance mode, Docker, systemd, zero-downtime restarts
- [Packages](packages.md): `cogwheel install`, and writing packages with service providers

**Realtime and frontend**

- [Broadcasting](broadcasting.md): WebSockets and SSE, private and presence channels, a JS client
- [WebSockets](websockets.md): the WebSocket implementation underneath
- [htmx](htmx.md): partial page updates, HX-* request and response headers
- [Inertia.js](inertia.md): React, Vue or Svelte pages from Go handlers
- [API resources](api-resources.md): shaping models into JSON, pagination envelopes, API versioning and deprecation headers
- [OpenAPI](openapi.md): an OpenAPI 3.1 description built from your routes and request structs, browsable in development

**Project**

- [Stability and versioning](stability.md): what semantic versioning covers in Cogwheel, deprecations, Go versions
- [Changelog](../CHANGELOG.md) and [security policy](../SECURITY.md)
