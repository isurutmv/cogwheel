# Security

What Cogwheel does for you by default, and what stays your job. To report a
vulnerability, see [SECURITY.md](../SECURITY.md).

## Done by default

| Threat | Protection |
|---|---|
| Cross-site request forgery | `POST`, `PUT`, `PATCH` and `DELETE` on web routes need the session's token (`{{.csrf_field}}`, or the `X-XSRF-TOKEN` header that JavaScript clients send from the `XSRF-TOKEN` cookie); a mismatch is a 419 |
| Cross-site scripting | `html/template` escapes by context (HTML, attributes, URLs, JavaScript); templ escapes too; responses carry `X-Content-Type-Options: nosniff` |
| SQL injection | the query builder and ORM always bind values; identifiers (columns in `OrderBy`, for example) are quoted with embedded quotes escaped |
| Session fixation and theft | session IDs change at login and logout; cookies are `HttpOnly`, `SameSite=Lax` and `Secure` when `SESSION_SECURE_COOKIE=true`; the cookie driver encrypts with AES-256-GCM |
| Weak password storage | PBKDF2-SHA256 with 600,000 iterations by default (bcrypt and argon2id in `hash/xcrypto`), rehashed at login when the settings change |
| Brute force | login is throttled per address and IP; password reset links are throttled; `ratelimit` limits any route |
| Account enumeration | password reset answers the same whether or not the address has an account |
| Forged links | verification, password reset and signed URLs are HMACs with expiry, compared in constant time |
| Open redirects | the pages redirected back to (after login, after a failed form) must be paths on the site: `//host` and `/\host` are refused |
| Large or slow requests | bodies over 32 MiB get 413 (`APP_MAX_BODY_BYTES`), headers are limited to 1 MiB, and the server has read, write and idle timeouts |
| Path traversal | public files are served from an `fs.FS`; local disks open files through `os.Root`, so neither `..` nor symlinks leave them |
| Clickjacking, leaking referrers | `X-Frame-Options: SAMEORIGIN`, `Referrer-Policy: strict-origin-when-cross-origin`, `Cross-Origin-Opener-Policy: same-origin`; `Strict-Transport-Security` when configured |
| Stolen API tokens | tokens are stored as SHA-256 hashes, can be scoped with abilities and revoked; JWTs are HS256 with the algorithm checked |
| WebSocket hijacking | the broadcasting server checks the `Origin`, limits message size, and channel authorizations are signatures bound to one connection |
| Leaking internals | debug pages only with `APP_DEBUG=true`; the dev dashboard, mail preview and API docs are installed only when `APP_ENV=local` |

## Your job

- **Authorization**: deciding who may do what (policies, `authz.Authorize`). An
  authenticated user isn't an authorized one.
- **Mass assignment**: bind requests into request structs that list the fields a
  user may set, not straight into models.
- **Output in unusual places**: `template.HTML`, `templ.Raw` and `c.HTML` skip
  escaping; only pass them trusted markup.
- **Redirects to user input**: `c.Redirect` goes wherever it is told; check user
  supplied targets with `http.IsLocalPath`.
- **Secrets**: keep `APP_KEY` and `.env` out of version control (new projects
  ignore `.env`), and rotate `APP_KEY` if it leaks (see `crypt` key rotation).
- **Content-Security-Policy**: set one in `middleware.SecureHeaders` for your
  pages and assets.
- **Uploads**: validate type and size (`mimes:`, `max:` rules) and store files
  under generated names.
- **TLS**: terminate HTTPS in front of the app or set `TLSCertFile`, and set
  `TRUST_PROXY=true` only behind a proxy you control.

## How it's tested

Besides unit and integration tests, the parts that read untrusted input are
fuzzed with Go's native fuzzing: routing, request binding, validation rules,
WebSocket frames, the Redis protocol reader, `.env` parsing, cron expressions,
identifier quoting, storage paths, trace headers and decryption. Their seed
inputs run with every `go test ./...`; run a fuzzer longer with:

```bash
go test -run='^$' -fuzz=FuzzRouter -fuzztime=5m ./http
```
