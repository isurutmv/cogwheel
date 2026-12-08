# Tutorial: a bookmarks app

This tutorial builds a small app where people save links: accounts, a page to
add and delete bookmarks, a rule that only owners delete theirs, tests, a JSON
API, and a production build. It takes about half an hour and touches most of
what you use every day.

You need Go 1.25 or later.

## 1. Create the project

```bash
go install github.com/isurutmv/cogwheel/cmd/cogwheel@latest
cogwheel new bookmarks --auth
cd bookmarks
cogwheel migrate
cogwheel dev
```

`--auth` adds registration, login, password reset and email verification.
Open http://localhost:8000 and register: the verification email shows up at
http://localhost:8000/_cogwheel/mail, and everything the app does shows up at
http://localhost:8000/_cogwheel/dashboard. `cogwheel dev` rebuilds and reloads
the browser whenever you save, so keep it running.

## 2. The model and its table

```bash
cogwheel make:model Bookmark -mfcr
```

That made a model, a migration (`-m`), a factory (`-f`) and a resource
controller (`-cr`). Give the model its fields, in `app/models/bookmark.go`:

```go
// Bookmark is a link a user saved.
type Bookmark struct {
	orm.Model
	UserID int64  `json:"user_id"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	User   *User  `json:"user,omitempty" orm:"belongsTo"`
}
```

`cogwheel dev` regenerates the model's typed code (`bookmark_gen.go`) when you
save; elsewhere, run `cogwheel generate`. Then the table, in the migration under
`database/migrations`:

```go
func (CreateBookmarksTable) Up(s *schema.Builder) error {
	return s.Create("bookmarks", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("user_id").Constrained().CascadeOnDelete()
		t.String("title")
		t.String("url", 2048)
		t.Timestamps()
	})
}
```

```bash
cogwheel migrate
```

And fake data for tests, in `database/factories/bookmark_factory.go`:

```go
func Bookmark() *factory.Factory[models.Bookmark] {
	return factory.New(models.Bookmarks.Table, func(f *fake.Faker) models.Bookmark {
		return models.Bookmark{Title: f.Title(), URL: f.URL()}
	})
}

// BookmarkOf builds bookmarks belonging to user.
func BookmarkOf(user *models.User) *factory.Factory[models.Bookmark] {
	return Bookmark().State(func(b *models.Bookmark) { b.UserID = user.ID })
}
```

## 3. Validating input

```bash
cogwheel make:request StoreBookmarkRequest
```

```go
// StoreBookmarkRequest is a new bookmark.
type StoreBookmarkRequest struct {
	Title string `form:"title" json:"title" validate:"required|max:120"`
	URL   string `form:"url" json:"url" validate:"required|url|max:2048"`
}
```

## 4. The controller

Replace `app/http/controllers/bookmark_controller.go` with three actions:

```go
// BookmarkController lists, saves and deletes the user's bookmarks.
type BookmarkController struct{}

// Index lists the user's bookmarks, newest first: GET /bookmarks
func (ctl *BookmarkController) Index(c *http.Context) error {
	user := auth.User[*models.User](c)
	page, err := models.Bookmarks.Where(models.Bookmarks.UserID.Eq(user.ID)).
		OrderBy(models.Bookmarks.CreatedAt.Desc(), models.Bookmarks.ID.Desc()).
		Paginate(c, c.QueryInt("page", 1), 20)
	if err != nil {
		return err
	}
	return c.View("bookmarks/index", http.Map{"bookmarks": page})
}

// Store saves a bookmark: POST /bookmarks
func (ctl *BookmarkController) Store(c *http.Context) error {
	var req requests.StoreBookmarkRequest
	if err := c.Validate(&req); err != nil {
		return err // back to the form, with the errors and what was typed
	}
	user := auth.User[*models.User](c)
	if err := models.Bookmarks.Save(c, &models.Bookmark{UserID: user.ID, Title: req.Title, URL: req.URL}); err != nil {
		return err
	}
	session.From(c).Flash("status", "Bookmark saved.")
	return c.RedirectRoute("bookmarks.index")
}

// Destroy deletes a bookmark, if it's the user's: DELETE /bookmarks/{bookmark}
func (ctl *BookmarkController) Destroy(c *http.Context) error {
	bookmark, err := models.Bookmarks.Find(c, c.Param("bookmark"))
	if err != nil {
		return err // 404
	}
	if err := authz.Authorize(c, "delete", bookmark); err != nil {
		return err // 403
	}
	if err := models.Bookmarks.Delete(c, bookmark); err != nil {
		return err
	}
	session.From(c).Flash("status", "Bookmark deleted.")
	return c.RedirectRoute("bookmarks.index")
}
```

Errors are values: return them, and the framework renders the right page (a
404, a 403, or the form again with its errors).

## 5. Who may delete

```bash
cogwheel make:policy BookmarkPolicy --model=Bookmark
```

The generator registered the policy in `AuthServiceProvider`. Keep only the
method you need:

```go
// BookmarkPolicy lets users change only their own bookmarks.
type BookmarkPolicy struct{}

// Delete lets users delete their bookmarks.
func (BookmarkPolicy) Delete(ctx context.Context, user *models.User, bookmark *models.Bookmark) bool {
	return bookmark.UserID == user.ID
}
```

## 6. The page and the routes

```bash
cogwheel make:view bookmarks.index
```

```html
{{extends "layouts/app"}}

{{define "title"}}Bookmarks{{end}}

{{define "content"}}
<h1>Bookmarks</h1>

<form method="POST" action="{{route "bookmarks.store"}}">
  {{.csrf_field}}
  <label>Title <input name="title" value="{{.old.Get "title" ""}}"></label>
  {{with .errors.First "title"}}<p class="error">{{.}}</p>{{end}}
  <label>URL <input name="url" value="{{.old.Get "url" ""}}" placeholder="https://"></label>
  {{with .errors.First "url"}}<p class="error">{{.}}</p>{{end}}
  <button>Save</button>
</form>

<ul class="bookmarks">
  {{range .bookmarks.Items}}
    <li>
      <a href="{{.URL}}">{{.Title}}</a>
      <form method="POST" action="{{route "bookmarks.destroy" .ID}}">
        {{$.csrf_field}}{{method_field "DELETE"}}
        <button class="link-button">Delete</button>
      </form>
    </li>
  {{else}}
    <li>No bookmarks yet.</li>
  {{end}}
</ul>
{{end}}
```

In `routes/web.go`, for logged-in users with a verified address:

```go
r.Middleware(auth.Authenticate(), auth.Verified()).
	Resource("bookmarks", &controllers.BookmarkController{}, http.Only("index", "store", "destroy"))
```

Visit http://localhost:8000/bookmarks and save a few links. Try an invalid URL:
the form comes back with the error and your title still filled in.

## 7. Tests

```bash
cogwheel make:test BookmarkTest
```

```go
func TestSavingABookmark(t *testing.T) {
	app := newApp(t)
	user := factories.User().MustCreate(app)
	app.ActingAs(user)

	app.Get("/bookmarks").AssertOK().AssertSee("No bookmarks yet.")
	app.Post("/bookmarks", apptest.Form{"title": "Go", "url": "not a url"}).
		AssertRedirect("/bookmarks").
		AssertInvalid("url")
	app.Post("/bookmarks", apptest.Form{"title": "Go", "url": "https://go.dev"}).
		AssertRedirect("/bookmarks").
		AssertSessionHas("status", "Bookmark saved.")

	app.AssertDatabaseHas("bookmarks", apptest.Row{"user_id": user.ID, "url": "https://go.dev"})
	app.Get("/bookmarks").AssertSee("Go", "https://go.dev")
}

func TestOnlyOwnersDeleteBookmarks(t *testing.T) {
	app := newApp(t)
	owner := factories.User().MustCreate(app)
	bookmark := factories.BookmarkOf(owner).MustCreate(app)
	path := fmt.Sprintf("/bookmarks/%d", bookmark.ID)

	app.NewClient().ActingAs(factories.User().MustCreate(app)).Delete(path).AssertForbidden()
	app.ActingAs(owner).Delete(path).AssertRedirect("/bookmarks")
	app.AssertDatabaseMissing("bookmarks", apptest.Row{"id": bookmark.ID})
}

func TestGuestsAreSentToLogIn(t *testing.T) {
	newApp(t).Get("/bookmarks").AssertRedirect("/login")
}
```

```bash
go test ./...
```

Each test gets a fresh database. The tests `--auth` added (registration,
login, password reset) run too. See [testing](testing.md) for everything
`apptest` can do.

## 8. A JSON API

```bash
cogwheel make:resource BookmarkResource
```

The resource lists the model's fields; it decides what the API shows. Add a
route in `routes/api.go`, for API tokens:

```go
r.Middleware(auth.Authenticate("api")).Secured().
	Get("/bookmarks", func(c *http.Context) error {
		user := auth.User[*models.User](c)
		list, err := models.Bookmarks.Where(models.Bookmarks.UserID.Eq(user.ID)).Get(c)
		if err != nil {
			return err
		}
		return resource.Many(c, list, resources.BookmarkResource{}).Send()
	}).
	Name("bookmarks.index").
	Summary("List my bookmarks").
	Returns(200, resource.ManyOf(resources.BookmarkResource{}))
```

The last three lines document it: open http://localhost:8000/_cogwheel/docs for
the API reference. A test, with a token:

```go
func TestTheAPI(t *testing.T) {
	app := newApp(t)
	user := factories.User().MustCreate(app)
	factories.BookmarkOf(user).MustCreate(app)
	token, _, err := auth.Default().CreateToken(app, user, "test", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	app.GetJSON("/api/bookmarks").AssertUnauthorized()
	app.WithToken(token).GetJSON("/api/bookmarks").AssertOK().AssertJSONCount(1, "data")
}
```

## 9. Ship it

```bash
cogwheel build              # bin/bookmarks: one static binary, views and assets inside
cogwheel make:docker        # or a ~30 MB container image
docker build -t bookmarks .
```

Set `APP_ENV=production`, a fresh `APP_KEY` and your database in the server's
environment, run `./bookmarks migrate --force`, then `./bookmarks serve`.
[Deployment](deployment.md) covers systemd units, restarts without downtime and
maintenance mode; [observability](observability.md) covers health checks,
metrics and tracing.

## Where next

- [The CLI](cli.md): every generator and command
- [ORM](orm.md): relations, eager loading, scopes, pagination
- [Validation](validation.md) and [authorization](authorization.md)
- [Queues](queues.md) and [mail](mail.md): send the welcome email from a worker
- [Starter kits](starter-kits.md): the same app with htmx, React, Vue or as an API
- The [blog example](../examples/blog) is a larger app built the same way
