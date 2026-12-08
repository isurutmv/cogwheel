# Testing

The `apptest` package tests your application the way a browser or an API
client uses it: it boots the app, sends requests to it in-process (no network,
no server), and checks the responses, the database, and the mail, jobs, events
and files the app produced. Tests are ordinary Go tests: run them with
`go test ./...`.

```go
func TestCreatingAPost(t *testing.T) {
	app := newApp(t)
	user := factories.User().MustCreate(app)

	app.ActingAs(user).
		Post("/posts", apptest.Form{"title": "Hello", "body": "World"}).
		AssertRedirect("/posts/1")

	app.AssertDatabaseHas("posts", apptest.Row{"title": "Hello", "user_id": user.ID})
}
```

New projects have a `tests/` directory with a `newApp` helper and an example
test. `cogwheel make:test PostTest` adds a test file.

## Booting the application

```go
// tests/main_test.go
func newApp(t *testing.T) *apptest.App {
	return apptest.New(t, bootstrap.App).RefreshDatabase(migrations.All()...)
}
```

`apptest.New` boots the application configured for testing and shuts it down
when the test ends:

| Setting | Value |
|---|---|
| `APP_ENV` | `testing` |
| `DB_CONNECTION`, `DB_DATABASE` | SQLite, a new file for every test |
| `SESSION_DRIVER`, `CACHE_STORE` | `memory` |
| `QUEUE_CONNECTION` | `sync` (jobs run right away) |
| `MAIL_MAILER` | `array` (nothing is sent) |
| `LOG_CHANNEL`, `LOG_LEVEL` | `stderr`, `error` |

Values in a `.env.testing` file at the project root override these, for
example to run the suite against PostgreSQL. `apptest.Env("KEY", "value")`
overrides both for one test. Because `New` sets environment variables, tests
that use it can't call `t.Parallel()`.

`RefreshDatabase` drops every table and runs the migrations, so each test starts
from an empty schema; `Seed(seeders...)` runs seeders. `app.DB()` is the
default connection, and `apptest.Make[T](app)` resolves a service from the
container.

The `App` is a `context.Context` (the test's), so pass it wherever a context is
needed: `factories.User().MustCreate(app)`, `models.Posts.Find(app, id)`.

## Making requests

```go
app.Get("/posts")
app.GetJSON("/api/posts")
app.Post("/posts", apptest.Form{"title": "Hello", "tags": []string{"go", "web"}})
app.PostJSON("/api/posts", apptest.JSON{"title": "Hello"})
app.Put("/posts/1", form)       // PutJSON, Patch, PatchJSON
app.Delete("/posts/1")           // DeleteJSON
app.Do(req)                      // a request you built yourself
```

Form bodies are `apptest.Form`, `url.Values` or `map[string]string`. An
`apptest.File` value makes the form a multipart upload:

```go
app.Post("/avatar", apptest.Form{"avatar": apptest.File{Name: "me.png", Content: png}})
```

The client keeps cookies between requests, as a browser does, so a login or a
session carries over. Its settings last for the rest of the test:

| Method | |
|---|---|
| `ActingAs(user, guards...)` | requests are made as `user`, without logging in |
| `WithToken(token)` | `Authorization: Bearer <token>` |
| `WithHeader(name, value)`, `WithCookie(name, value)` | |
| `FollowRedirects()` | return the page a redirect leads to |
| `From(path)` | the page a form is on (where failed validation sends you back) |
| `Htmx()` | send `HX-Request`, as htmx does |
| `Inertia(version)` | make Inertia requests (JSON page objects) |
| `WithCSRF()` | check CSRF tokens, which tests skip by default |

`app.NewClient()` is a second visitor with its own cookies and settings.

## Checking responses

Every assertion fails the test with what came back (status, redirect and body),
and returns the response so they chain:

```go
app.Get("/posts").AssertOK().AssertSee("Hello", "World").AssertDontSee("Draft")

app.PostJSON("/api/posts", apptest.JSON{"title": "Hi"}).
	AssertCreated().
	AssertJSON(apptest.JSON{"data": apptest.JSON{"title": "Hi"}}). // a fragment
	AssertJSONPath("data.author.name", "Ann").
	AssertJSONCount(2, "data.tags")
```

| Status | Content |
|---|---|
| `AssertStatus(code)` | `AssertSee(texts...)`, `AssertDontSee`, `AssertSeeInOrder` |
| `AssertOK`, `AssertCreated`, `AssertNoContent` | `AssertJSON(fragment)`, `AssertExactJSON(v)` |
| `AssertNotFound`, `AssertForbidden`, `AssertUnauthorized` | `AssertJSONPath(path, v)`, `AssertJSONMissing(path)`, `AssertJSONCount(n, path)` |
| `AssertUnprocessable`, `AssertSuccessful` | `AssertHeader`, `AssertHeaderMissing`, `AssertCookie` |
| `AssertRedirect(path)` | `AssertSessionHas(key, value)`, `AssertSessionMissing(key)` |

`AssertSee` checks the text as a template prints it (HTML-escaped). JSON paths
use dots, with numbers for array items: `data.0.title`. Expected JSON values are
compared as JSON, so `1` matches `1.0` and structs match objects.

To use the response yourself: `Body()`, `Decode(&v)`, `JSON()`,
`JSONPath(path)`, `Location()`, `Cookie(name)`, `Session(key)`, and `Dump()`
prints it to the test log.

### Validation

`AssertInvalid` works for both kinds of clients: the errors of a 422 JSON
response, or those a form submission flashed to the session before redirecting
back.

```go
app.Post("/register", apptest.Form{"email": "nope"}).
	AssertRedirect("/register").
	AssertInvalid("email", "password").
	AssertInvalidMessage("email", "valid email")

app.Post("/register", validForm).AssertValid()
```

### Inertia

```go
app.Inertia().Get("/dashboard").
	AssertInertia("Dashboard", "auth.user.name", "Ann", "notes", []any{})
```

`AssertInertia` checks the component and props at dotted paths; `Inertia()`
returns the page object. Both work on Inertia requests and on first visits (the
page embedded in the HTML).

## The database

```go
app.AssertDatabaseHas("users", apptest.Row{"email": "ann@example.com"})
app.AssertDatabaseMissing("users", apptest.Row{"email": "bob@example.com"})
app.AssertDatabaseCount("posts", 3)
app.AssertDatabaseEmpty("notes")
```

A `nil` value in a `Row` matches `NULL`.

## Fakes

Fakes record what the application does instead of doing it, and check it
afterwards. Each lasts until the end of the test.

### Mail

```go
mails := app.FakeMail()
app.Post("/register", form)

msg := mails.AssertSent(apptest.To("ann@example.com"), apptest.Subject("Verify"))
// msg.HTML and msg.Text are rendered
mails.AssertSentCount(1)
mails.AssertNotSent(apptest.To("bob@example.com"))
mails.AssertQueued(apptest.Subject("Welcome")) // sent with mail.Queue
mails.AssertNothingSent()
```

Filters are functions of `*mail.Message`, so you can write your own.

### Queues

```go
jobs := app.FakeQueue()
app.Post("/orders", form)

jobs.AssertPushed(&jobs.SendReceipt{})                    // by type
jobs.AssertPushed(&jobs.SendReceipt{}, func(j queue.Job) bool { return j.(*jobs.SendReceipt).OrderID == 7 })
jobs.AssertPushedOn("emails", &jobs.SendReceipt{})
jobs.AssertPushedTimes(&jobs.SendReceipt{}, 1)
receipts := apptest.Pushed[*jobs.SendReceipt](jobs)        // typed

jobs.Run(app) // handle the recorded jobs now, to check their effects
```

### Events

```go
events := app.FakeEvents(events.OrderPlaced{}) // only these; others run as usual
app.Post("/orders", form)

events.AssertDispatched(events.OrderPlaced{})
placed := apptest.Dispatched[events.OrderPlaced](events)
```

Faked events don't reach their listeners. `FakeEvents()` with no arguments
fakes every event.

### Storage

```go
disk := app.FakeStorage("public") // an empty temporary directory
app.Post("/avatar", apptest.Form{"avatar": apptest.File{Name: "me.png", Content: png}})

disk.AssertExists("avatars/1.png").AssertMissing("avatars/2.png").AssertCount("avatars", 1)
```

The fake is a real disk, so `disk.Read`, `disk.Put` and the other storage
methods work on it.

## Time

```go
app.TravelTo(time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC))
app.Travel(2 * time.Hour) // the reset link has expired now
app.Freeze()              // stop the clock where it is
```

These move the framework's clock (the `clock` package), which decides when
sessions, cache entries, tokens, reset links and signed URLs expire, when
delayed jobs are due and what time ORM timestamps record. The clock is reset
when the test ends. Use `clock.Now()` in your own code for the same effect.
