# Authentication

The `auth` package logs users in and keeps track of who is making each request:

- **sessions** with "remember me" for browsers (the `web` guard);
- **API tokens** with abilities, like Laravel Sanctum (the `api` guard);
- **JWTs** for clients that want stateless tokens (the `jwt` guard);
- **password resets** and **email verification**;
- **signed URLs**, for links that can't be altered.

Passwords are hashed with the [hash package](hashing.md).

## Starter kit

New projects come with authentication wired up: the `User` model implements the
interfaces below, `AuthServiceProvider` builds the auth manager from
`config/auth.go`, and the first migrations create the `password_reset_tokens`
and `personal_access_tokens` tables. Add the pages with one command:

```bash
cogwheel make:auth
cogwheel migrate
```

It adds:

| | |
|---|---|
| `routes/auth.go` | the routes below, called from `routes/web.go` |
| `app/http/controllers/` | `LoginController`, `RegisterController`, `PasswordResetController`, `EmailVerificationController`, `DashboardController` |
| `app/http/requests/auth_requests.go` | the forms' input and validation rules |
| `resources/views/auth/`, `dashboard.html` | the pages, extending `layouts/app` |
| `resources/views/partials/auth-nav.html` | "Log in / Register" or "Dashboard / Log out" links, added to the layout |
| `tests/` | end-to-end tests for every flow; run `go test ./tests` |

| Page | Route | Name |
|---|---|---|
| Register | `GET/POST /register` | `register` |
| Log in | `GET/POST /login` | `login` |
| Log out | `POST /logout` | `logout` |
| Forgot password | `GET/POST /forgot-password` | `password.request`, `password.email` |
| Reset password | `GET /reset-password/{token}`, `POST /reset-password` | `password.reset`, `password.store` |
| Verify email | `GET /verify-email`, `GET /verify-email/{id}/{hash}`, `POST /email/verification-notification` | `verification.notice`, `verification.verify`, `verification.send` |
| Dashboard | `GET /dashboard` (verified users only) | `dashboard` |

Login allows five failed attempts a minute per email address and IP; the reset
and verification emails are limited to six requests a minute. New projects send
those emails through the [mail](mail.md) package; with the default
`MAIL_MAILER=preview` they appear at `/_cogwheel/mail` in development.
The files are yours to change; `--force` overwrites ones that already exist.

## The user model

Your user model implements `auth.Authenticatable` on its pointer type. The other
interfaces are optional and enable the features named after them:

```go
type User struct {
	orm.Model
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	Password        string     `json:"-"`
	RememberToken   *string    `json:"-"`
	EmailVerifiedAt *time.Time `json:"email_verified_at"`
}

// auth.Authenticatable
func (u *User) AuthID() any          { return u.ID }
func (u *User) AuthPassword() string { return u.Password }

// auth.PasswordSetter: password resets and upgrading old hashes at login
func (u *User) SetAuthPassword(hash string) { u.Password = hash }

// auth.Rememberable: "remember me"
func (u *User) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}
	return *u.RememberToken
}
func (u *User) SetAuthRememberToken(t string) { u.RememberToken = &t }

// auth.Verifiable: email verification
func (u *User) AuthEmail() string       { return u.Email }
func (u *User) AuthEmailVerified() bool { return u.EmailVerifiedAt != nil }
func (u *User) MarkAuthEmailVerified()  { now := time.Now(); u.EmailVerifiedAt = &now }
```

The methods are prefixed with `Auth` so they never clash with your fields.

## Setting up

New projects do this in `AuthServiceProvider`. By hand:

```go
m, err := auth.NewManager(auth.Options{
	Provider:  auth.ORM(models.Users.Table), // loads users by ID and by email
	Encrypter: enc,                          // crypt.FromAppKey(cfg.App.Key)
	Router:    router,                       // for links to named routes
	BaseURL:   cfg.App.URL,                  // makes emailed links absolute
})
auth.Use(m)
views.Composer(auth.ViewComposer()) // .auth in templates
```

`auth.ORM` finds users by `email`; pass `auth.ORMOptions{Login: "username"}` to
log in with another column. Any type implementing `auth.Provider` (`ByID`,
`ByLogin`, `Save`) works instead, for users stored elsewhere.

Other options, with their defaults:

| Option | Default | |
|---|---|---|
| `Hasher` | the hash package's default manager | |
| `DB` | the ORM's default connection | stores API tokens and password resets |
| `Notifier` | logs links | delivers reset and verification links (new projects email them) |
| `RememberLifetime` | 400 days | |
| `SecureCookies` | false | send the remember cookie over HTTPS only |
| `LoginRoute`, `NoticeRoute`, `VerifyRoute`, `ResetRoute` | `login`, `verification.notice`, `verification.verify`, `password.reset` | route names auth links to |
| `TokensTable`, `ResetsTable` | `personal_access_tokens`, `password_reset_tokens` | |
| `ResetExpiry`, `ResetThrottle` | 60 minutes, 60 seconds | |
| `VerifyExpiry` | 60 minutes | |
| `JWTTTL`, `Issuer` | 1 hour, empty | |

## Logging in

```go
func (ctl *SessionController) Store(c *http.Context) error {
	var req requests.LoginRequest
	if err := c.Validate(&req); err != nil {
		return err
	}
	ok, err := auth.Attempt(c, req.Email, req.Password, req.Remember)
	if err != nil {
		return err
	}
	if !ok {
		errs := validation.NewErrors()
		errs.Add("email", "These credentials do not match our records.")
		return errs // back to the form, like any validation error
	}
	return auth.Intended(c, "/dashboard")
}
```

- `Attempt` checks the password and logs the user in. It takes the same time
  whether or not the user exists, so it doesn't reveal who has an account.
- After a successful login, a hash made with old settings (or another algorithm,
  such as bcrypt from a Laravel app) is rehashed with the current ones.
- Logging in regenerates the session ID, which prevents session fixation.
- `auth.Login(c, user, remember)` logs a user in without a password, for example
  right after registration.
- `auth.Intended(c, fallback)` sends the user back to the page they tried to open
  before being asked to log in.
- `auth.Logout(c)` logs out, clears the session and the remember cookie, and
  rotates the remember token so remembered devices are logged out too.

### Remember me

With `remember` true, a cookie (encrypted with `APP_KEY`) keeps the user logged in
after the session expires, for `RememberLifetime`. It holds the user's ID, their
remember token and a fingerprint of their password hash, so it stops working when
they log out or change their password.

## The current user

```go
user := auth.User[*models.User](c) // nil for guests
auth.Check(c)                      // logged in?
auth.ID(c)                         // the user's ID, or nil
auth.Current(c)                    // the user as auth.Authenticatable
```

These work with any `context.Context` that comes from the request, and with
every guard.

In templates:

```html
{{if .auth.Check}}
	Hello, {{.auth.User.Name}}
	{{if .auth.Can "update" .post}}<a href="{{route "posts.edit" .post.ID}}">Edit</a>{{end}}
{{else}}
	<a href="{{route "login"}}">Log in</a>
{{end}}
```

`.auth.Can` asks the [authorization](authorization.md) gates and policies.

## Protecting routes

```go
r.Middleware(auth.Authenticate()).Group("/dashboard", func(r *http.Router) { ... })
r.Middleware(auth.Guest("/dashboard")).Get("/login", sessions.Create).Name("login")
r.Middleware(auth.Authenticate(), auth.Verified()).Get("/billing", billing.Show)
api.Middleware(auth.Authenticate("api")).Get("/user", users.Me)
```

| Middleware | Lets through | Others get |
|---|---|---|
| `Authenticate(guards...)` | users authenticated by one of the guards (default `web`) | browsers: a redirect to the `login` route; JSON clients: 401 |
| `Guest(home)` | guests | a redirect to `home` (default `/`); JSON clients: 403 |
| `Verified()` | users with a verified email | browsers: a redirect to the `verification.notice` route; JSON clients: 403 |
| `Abilities(abilities...)` | API tokens granting every ability; session users | 403 |

## API tokens

Users can create tokens for scripts, CLIs and mobile apps. Each token has a name,
optional abilities and an optional expiry. Only a SHA-256 hash of the token is
stored, so a leaked database doesn't leak working tokens.

```go
plain, token, err := auth.Default().CreateToken(c, user, "deploy script", []string{"posts:read", "posts:write"}, time.Time{})
// Show plain ("42|kq3...") once; it can't be recovered.
```

Clients send it as `Authorization: Bearer 42|kq3...`. Routes using
`auth.Authenticate("api")` accept it:

```go
api.Middleware(auth.Authenticate("api")).Get("/posts", posts.Index)
api.Middleware(auth.Authenticate("api"), auth.Abilities("posts:write")).Post("/posts", posts.Store)

auth.TokenCan(c, "posts:write") // in a handler
auth.CurrentToken(c)            // the token: Name, Abilities, LastUsedAt...
```

`"*"` grants every ability. A request authenticated by a session passes ability
checks, so your own front end can call the same API with its session.

```go
m.Tokens(ctx, user)         // the user's tokens, newest first
m.RevokeToken(ctx, user, id)
m.RevokeTokens(ctx, user)   // all of them
```

The table:

```go
s.Create("personal_access_tokens", func(t *schema.Blueprint) {
	t.ID()
	t.String("user_id", 64).Index()
	t.String("name")
	t.String("token", 64).Unique()
	t.Text("abilities").Nullable()
	t.Timestamp("last_used_at").Nullable()
	t.Timestamp("expires_at").Nullable()
	t.Timestamps()
})
```

## JWTs

The `jwt` guard accepts HS256 JWTs signed with a key derived from `APP_KEY`:

```go
token, err := auth.Default().IssueJWT(user)        // valid for JWTTTL
token, err = auth.Default().IssueJWT(user, 15*time.Minute)

api.Middleware(auth.Authenticate("jwt")).Get("/me", users.Me)
```

Tokens with another algorithm (including `none`), a bad signature, or an expired
`exp` are rejected. JWTs can't be revoked before they expire; prefer API tokens
unless you need stateless tokens, and keep their lifetime short.

## Password resets

```go
// The "forgot password" form:
err := auth.Default().SendResetLink(c, email)
if err != nil && !errors.Is(err, auth.ErrUserNotFound) && !errors.Is(err, auth.ErrResetThrottled) {
	return err
}
// Show the same message whatever happened, so the form doesn't reveal who has an account.

// The "choose a new password" form, reached from the link:
user, err := auth.Default().ResetPassword(c, email, token, newPassword)
if errors.Is(err, auth.ErrInvalidResetToken) { ... }
```

The link points at the `password.reset` route with the token as its parameter
and the email in the query: `/reset-password/{token}?email=...`. Tokens are
stored hashed, expire after `ResetExpiry`, work once, and can be requested once
per `ResetThrottle`. A reset also logs the user out of remembered devices.

```go
s.Create("password_reset_tokens", func(t *schema.Blueprint) {
	t.String("email").Primary()
	t.String("token")
	t.Timestamp("created_at").Nullable()
})
```

## Email verification

```go
auth.Default().SendVerificationLink(c, user) // after registering

r.Middleware(auth.Authenticate()).Get("/verify-email", verify.Notice).Name("verification.notice")
r.Middleware(auth.Default().Signer().Middleware(), auth.Authenticate()).
	Get("/verify-email/{id}/{hash}", func(c *http.Context) error {
		if err := auth.Default().VerifyEmail(c); err != nil {
			return err
		}
		return c.Redirect("/dashboard")
	}).Name("verification.verify")
```

The link is a signed URL that expires after `VerifyExpiry`. `VerifyEmail` checks
that it belongs to the logged-in user, then marks their email verified.

For users who open the link without being logged in (API clients reading mail
on another device), `VerifyLink` loads the user the link names instead. Keep
the route behind the signature check:

```go
r.Middleware(auth.ValidSignature()).Get("/verify-email/{id}/{hash}", func(c *http.Context) error {
	if _, err := auth.Default().VerifyLink(c); err != nil {
		return err
	}
	return c.JSON(http.StatusOK, http.Map{"message": "Verified."})
}).Name("verification.verify")
```

## Signed URLs

The `signedurl` package makes links that can't be altered: unsubscribe links,
download links, invitations.

```go
signer := signedurl.New(enc)
link, err := signer.Route(router, "unsubscribe", time.Now().Add(24*time.Hour), user.ID)
link, err = signer.Sign("/downloads/report.pdf?v=2", time.Time{}) // never expires

r.Middleware(signer.Middleware()).Get("/unsubscribe/{id}", newsletter.Unsubscribe).Name("unsubscribe")
signer.Valid(c.Request()) // or check by hand
```

The signature (HMAC-SHA256 with a key derived from `APP_KEY`) covers the path and
the whole query, including the expiry. Changing anything gives 403.

## Custom guards

A guard is anything with `Name()` and `User(c) (auth.Authenticatable, error)`:

```go
auth.Default().Extend("partner", partnerKeyGuard{})
api.Middleware(auth.Authenticate("partner")).Get("/feed", feed.Show)
```
