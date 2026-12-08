# Rate limiting

The `ratelimit` package caps how often something may happen: requests per
client, login attempts per email address, messages per user.

## Limiting routes

Name a limit, computed per request, and apply it with `Throttle`:

```go
// AppServiceProvider.Boot, or wherever you set up routes
ratelimit.For("api", func(c *http.Context) ratelimit.Limit {
	return ratelimit.PerMinute(60)
})

api.Middleware(ratelimit.Throttle("api"))
```

By default a limit counts per user when someone is logged in, and per IP address
otherwise. `By` picks another key, and different requests can get different
limits:

```go
ratelimit.For("uploads", func(c *http.Context) ratelimit.Limit {
	u := auth.User[*models.User](c)
	switch {
	case u == nil:
		return ratelimit.PerMinute(5)
	case u.IsAdmin:
		return ratelimit.None()
	default:
		return ratelimit.PerMinute(30).By(fmt.Sprint(u.TeamID)) // shared by the team
	}
})
```

Combine limits with `And`; all of them apply:

```go
ratelimit.PerMinute(10).And(ratelimit.PerDay(1000))
```

For a fixed limit on a few routes, skip the name:

```go
r.Middleware(ratelimit.Middleware("contact-form", ratelimit.PerHour(3))).Post("/contact", contact.Send)
```

The first argument keeps these counts apart from other routes'.

Limits: `PerSecond(n)`, `PerMinute(n)`, `PerHour(n)`, `PerDay(n)`,
`Every(n, duration)` and `None()`.

### Responses

Every throttled response carries `X-RateLimit-Limit` and
`X-RateLimit-Remaining`. Over the limit, the request gets **429 Too Many
Attempts.** with `Retry-After` (seconds) and `X-RateLimit-Reset` (a Unix time).
JSON clients get JSON and browsers an error page, like other errors. Replace it
per limit:

```go
ratelimit.PerMinute(10).WithResponse(func(c *http.Context, retryAfter time.Duration) error {
	return c.JSON(429, http.Map{"message": "Slow down.", "retry_in": int(retryAfter.Seconds())})
})
```

Limits use fixed windows: a window starts at a key's first hit and lasts the
limit's duration.

## Limiting anything else

The same counters work outside middleware, for example to slow down password
guessing:

```go
key := "login:" + strings.ToLower(email) + "|" + c.IP()
if ratelimit.TooManyAttempts(c, key, 5) {
	wait := int(ratelimit.AvailableIn(c, key).Seconds())
	errs := validation.NewErrors()
	errs.Add("email", fmt.Sprintf("Too many login attempts. Try again in %d seconds.", wait))
	return errs
}
ok, err := auth.Attempt(c, email, password, remember)
if err != nil {
	return err
}
if !ok {
	if _, err := ratelimit.Hit(c, key, time.Minute); err != nil {
		return err
	}
	// ...the "credentials do not match" error
}
_ = ratelimit.Clear(c, key) // a successful login resets the count
```

| Function | |
|---|---|
| `Hit(ctx, key, decay)` | counts an attempt and returns the attempts in the window |
| `TooManyAttempts(ctx, key, max)` | whether the key used up its attempts |
| `Remaining(ctx, key, max)` | attempts left |
| `AvailableIn(ctx, key)` | time until the window ends |
| `Clear(ctx, key)` | forgets the key |
| `Attempt(ctx, key, max, decay, fn)` | runs `fn` if attempts remain, counting it, and reports whether it ran |

The login and password reset forms of `cogwheel make:auth` are throttled this way.

## Stores

Counts live in a `ratelimit.Store`. The default memory store is right for a
single server and for tests. When several servers share the traffic, use the
Redis store, which counts atomically with a Lua script:

```go
ratelimit.Use(ratelimit.New(ratelimit.NewRedisStore(func() (*redis.Client, error) {
	return redisManager.Connection("")
})))
```

New projects do this when `RATE_LIMIT_STORE=redis`. Any type implementing
`Store` (`Hit`, `Get`, `Clear`) can be installed the same way.

`ratelimit.New` also makes separate limiters, for tests or for limits that
should not share counts with the rest of the app.
