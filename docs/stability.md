# Stability and versioning

Cogwheel follows [semantic versioning](https://semver.org) from v1.0.0: upgrading
within a major version (1.x) doesn't break code that uses the framework as
documented.

## What the promise covers

- **The Go API**: every exported identifier in the framework's packages
  (everything outside `internal/`, `examples/`, `integration/` and
  `benchmarks/`) and its documented behavior. Within 1.x, nothing is removed or
  renamed and signatures don't change in ways that break callers. New
  functions, methods, struct fields, interface methods on interfaces you aren't
  meant to implement, and options are added in minor versions.
- **Data the framework writes**: password hashes, encrypted session cookies,
  remember-me cookies, signed URLs, API tokens, queued job payloads, cache
  entries and the maintenance file. A new version reads what an older 1.x
  version wrote, so upgrading doesn't log users out, invalidate links or lose
  queued jobs.
- **The CLI**: commands, their arguments and flags, and the markers generators
  edit in projects (`// cogwheel:routes`, `// cogwheel:providers` and the others).
- **Configuration**: the environment variables the framework and new projects
  read (`APP_*`, `DB_*`, `SESSION_*`, `OTEL_*`...).
- **Endpoints it serves**: `/health`, `/ready`, `/metrics`, the broadcasting
  endpoints and the protocols they speak.

## What it doesn't cover

- **Generated code**: the skeleton, starter kits and generator templates
  improve between minor versions. They only shape new projects and new files;
  code already in your project is yours and is never rewritten.
- **Development tools**: the dashboard, the mail preview, the API reference
  page and the VS Code extension may change in any release. They never run in
  production.
- **Text and output**: error messages, log lines, console output and debug
  pages may be reworded.
- **Internals**: anything in `internal/`, unexported behavior, and performance
  characteristics (they only get better, but aren't contractual).
- **Bug fixes**: behavior that contradicts the documentation is fixed in patch
  releases, even if something relied on it.

## Deprecations

Something meant to go away is first marked `Deprecated:` in its doc comment,
with what to use instead, and listed in the [changelog](../CHANGELOG.md). It
keeps working for the rest of the major version and is removed only in the
next one.

## Go versions

Cogwheel supports the two most recent Go releases, as Go itself does. A minor
release may raise the minimum Go version, never a patch release.

## Releases

- **Patch** (1.0.1): bug and security fixes only.
- **Minor** (1.1.0): new features, deprecations, and new projects' skeleton
  changes, with notes on adopting them in existing projects.
- **Major** (2.0.0): removals and breaking changes, with an upgrade guide.

Security fixes go into the latest minor release (see
[SECURITY.md](../SECURITY.md)). `hash/xcrypto` is a separate module with its
own version tags (`hash/xcrypto/v1.x.y`) under the same policy.
