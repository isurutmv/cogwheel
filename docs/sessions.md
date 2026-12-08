# Sessions, flash messages and CSRF

Sessions keep per-visitor state across requests: values, flash messages, the input
of a form that failed validation, its errors, and the CSRF token. New projects
install the session and CSRF middleware on the web routes for you.

## Configuration

`config/session.go`:

| Setting | Env | Default |
|---|---|---|
| `Driver` | `SESSION_DRIVER` | `file` |
| `Lifetime` | `SESSION_LIFETIME` (minutes) | 120 |
| `ExpireOnClose` | `SESSION_EXPIRE_ON_CLOSE` | false |
| `Cookie` | `SESSION_COOKIE` | `<app>_session` |
| `Domain` | `SESSION_DOMAIN` | the request's host |
| `Secure` | `SESSION_SECURE_COOKIE` | false; turn it on in production (HTTPS only) |
| `SameSite` | `SESSION_SAME_SITE` | `lax` |

Drivers:

| Driver | Stores sessions in |
|---|---|
| `file` | `storage/framework/sessions`, one file per session |
| `cookie` | the cookie itself, encrypted with `APP_KEY` (AES-256-GCM). No server storage, but browsers cap cookies at 4 KB |
| `database` | a `sessions` table; create it with `cogwheel make:session-table && cogwheel migrate` |
| `redis` | [Redis](redis.md), which expires sessions itself; servers behind a load balancer share them |
| `memory` | memory, for tests |

Custom drivers implement `session.Store` (`Read`, `Write`, `Destroy`, `GC`) and
are passed with `session.WithStore`. The `redis` driver needs
`session.WithRedis(...)`, which new projects pass.

## Using the session

```go
s := session.From(c)

s.Put("theme", "dark")
s.Put("cart", cart)                    // any JSON-encodable value
theme := s.String("theme")
n := s.Int("visits")
cart, ok := session.Value[Cart](s, "cart") // typed
s.Has("theme")
s.Forget("theme")
v := s.Pull("token")                   // read and remove
s.Flush()                              // remove everything
```

Values are stored as JSON. `Get` returns decoded JSON (numbers as `float64`), so
use `String`, `Int`, `Bool` or `session.Value[T]` for exact types.

### Flash messages

Flash data lives for the next request only, typically across a redirect:

```go
session.From(c).Flash("status", "Post created!")
return c.RedirectRoute("posts.index")
```

```html
{{with .flash.status}}<div class="alert">{{.}}</div>{{end}}
```

`Now(key, value)` stores a value for the current request only, `Reflash()` keeps
all flash data one more request, and `Keep(keys...)` keeps some of it.

### Forms that fail validation

With the session middleware installed, a browser request that fails
`c.Validate` is redirected back to the form (303). The errors and the submitted
input (except passwords) are flashed, so the form can show them:

```html
<input name="title" value="{{.old.Get "title" .post.Title}}">
{{if .errors.Has "title"}}<p class="error">{{.errors.First "title"}}</p>{{end}}
```

In Go: `s.Errors().First("title")`, `s.Old("title", fallback)`. Pages with several
forms can use named error bags with `s.FlashErrors(errs, "login")` and
`s.Errors("login")`.

"Back" means the last page the visitor loaded with GET (`s.PreviousURL()`),
falling back to the Referer when it's on the same host.

### Security

- Call `s.Regenerate()` when privileges change (log in, log out). It issues a new
  ID, keeps the data and deletes the old session. `s.Invalidate()` also removes
  the data.
- Session IDs the server didn't issue are never adopted. An unknown or expired ID
  starts a new session with a fresh ID, which prevents session fixation.
- The cookie is `HttpOnly` and `SameSite=Lax`. Set `SESSION_SECURE_COOKIE=true`
  behind HTTPS.

## CSRF protection

`session.CSRF()` rejects POST, PUT, PATCH and DELETE requests that don't carry the
session's token, with **419 Page Expired**. Put the token in every form:

```html
<form method="POST" action="/posts">
	{{.csrf_field}}
	...
</form>
```

The middleware accepts the token from:

- a `_token` form field (`.csrf_field` renders it);
- an `X-CSRF-TOKEN` header, for example from `<meta name="csrf-token" content="{{.csrf_token}}">`;
- an `X-XSRF-TOKEN` header. The middleware sets an `XSRF-TOKEN` cookie that axios
  and similar libraries send back automatically.

Skip paths that receive requests from other sites, such as webhooks:

```go
session.CSRF(session.CSRFConfig{Except: []string{"/webhooks/*"}})
```

The `/api` routes don't use sessions or CSRF; they are stateless.

## PUT, PATCH and DELETE from forms

HTML forms only send GET and POST. `middleware.MethodOverride()` (installed in new
projects with `r.Pre`) routes a POST with a `_method` field as that method:

```html
<form method="POST" action="/posts/{{.post.ID}}">
	{{.csrf_field}}
	{{method_field "DELETE"}}
	<button>Delete</button>
</form>
```

## Encryption

The cookie driver uses the `crypt` package, which you can use directly:

```go
enc, err := crypt.FromAppKey(cfg.Key)
token, err := enc.EncryptString("secret")
plain, err := enc.DecryptString(token)
sig := enc.Sign(data)
ok := enc.Verify(data, sig)
```

It uses AES-256-GCM, so tampering is detected, with separate keys for encryption
and signing derived from `APP_KEY`. To rotate keys, generate a new `APP_KEY` and
pass the old one as a previous key (`crypt.FromAppKey(newKey, oldKey)`): data made
with either still decrypts.
