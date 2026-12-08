# Changelog

All notable changes to Cogwheel. It follows [semantic versioning](https://semver.org);
see [docs/stability.md](docs/stability.md) for what that covers.

## 1.0.0 (2026-12-08)

The first stable release: a batteries-included web framework for Go, with no
third-party dependencies in the framework itself.

The project was developed as Torque and renamed to Cogwheel before this
release; there were no earlier releases under the old name.

### Core

- Router with a radix tree, zero allocations, named routes, groups, resources,
  versions and route documentation; a pooled `Context` that is a
  `context.Context`, with binding, responses and errors as values.
- Foundation: service providers, the service container, typed configuration
  from `.env`, `log/slog` channels, graceful shutdown, restarts without
  downtime on `SIGHUP`, maintenance mode, and default limits on request size.
- The `cogwheel` CLI: `new` with starter kits (web, htmx, React, Vue, API),
  `dev` with rebuilds, live reload, Vite and templ, `build` for static
  binaries, generators for every part of an app, `install` for packages, and
  `make:docker` / `make:systemd` for deployment.

### Data

- A query builder for PostgreSQL, MySQL and SQLite, with transactions, replicas
  and query events; migrations, seeders and factories.
- A code-generated, typed ORM: relations with eager loading, scopes, soft
  deletes, hooks, JSON columns, offset and cursor pagination.

### Web

- Validation with Laravel's rule syntax, sessions, CSRF protection, flash data,
  `html/template` views with layouts and components, templ support, Vite,
  translations.
- Authentication (sessions, API tokens, JWTs, password resets, email
  verification), authorization (gates, policies), rate limiting, signed URLs,
  password hashing.
- Broadcasting over WebSockets and Server-Sent Events (Pusher protocol), an
  Inertia.js adapter, htmx helpers, API resources, OpenAPI 3.1 generation.

### Infrastructure

- Cache, queues with workers, chains and batches, events, a scheduler, mail
  over SMTP and HTTP APIs, notifications, file storage (local and
  S3-compatible), a Redis client.

### Production and tooling

- Health and readiness checks, Prometheus metrics, OpenTelemetry tracing over
  OTLP.
- `apptest` for testing apps in-process, with fakes for mail, queues, events,
  storage and time; `make:test`.
- A development dashboard (requests, queries with N+1 detection, jobs, mail,
  logs, cache), an API reference page, a VS Code extension.
- Fuzz tests for everything that parses untrusted input, and a security policy.
