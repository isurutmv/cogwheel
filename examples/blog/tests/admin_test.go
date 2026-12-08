package tests

import (
	"fmt"
	"testing"

	"github.com/isurutmv/cogwheel/apptest"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
	"github.com/isurutmv/cogwheel/examples/blog/bootstrap"
	"github.com/isurutmv/cogwheel/examples/blog/database/factories"
	"github.com/isurutmv/cogwheel/examples/blog/database/migrations"
)

// newApp boots the blog with apptest on a database under test.
func newApp(t *testing.T, tg target) *apptest.App {
	t.Helper()
	opts := []apptest.Option{apptest.Env("DB_CONNECTION", tg.name)}
	if tg.url != "" {
		opts = append(opts, apptest.Env("DB_URL", tg.url))
	}
	return apptest.New(t, bootstrap.App, opts...).RefreshDatabase(migrations.All()...)
}

func TestAdminArea(t *testing.T) {
	for _, tg := range targets(t) {
		t.Run(tg.name, func(t *testing.T) {
			app := newApp(t, tg)
			admin := factories.User().State(func(u *models.User) { u.IsAdmin = true }).MustCreate(app)
			author := factories.User().MustCreate(app)
			draft := factories.PostBy(author).State(func(p *models.Post) { p.Title, p.Published = "A draft", false }).MustCreate(app)

			// Only administrators get in.
			app.Get("/admin").AssertRedirect("/login")
			app.NewClient().ActingAs(author).Get("/admin").AssertForbidden()
			app.NewClient().ActingAs(author).Get("/").AssertDontSee(">Admin<")

			app.ActingAs(admin)
			app.Get("/").AssertSee(">Admin<")
			app.Get("/admin").AssertOK().AssertSee("users", "drafts", "A draft")
			app.Get("/admin/posts?q=draft").AssertOK().AssertSee("A draft", "Publish")

			// Publishing a draft, and deleting a post.
			app.Get("/admin/posts")
			app.Post(fmt.Sprintf("/admin/posts/%d/publish", draft.ID), nil).
				AssertRedirect("/admin/posts").AssertSessionHas("status", "Saved.")
			app.AssertDatabaseHas("posts", apptest.Row{"id": draft.ID, "published": true})
			app.Delete(fmt.Sprintf("/admin/posts/%d", draft.ID)).AssertRedirect("/admin/posts")
			app.Get("/posts/" + fmt.Sprint(draft.ID)).AssertNotFound()

			// Promoting, and the admin's own account being off limits.
			app.Get("/admin/users").AssertOK().AssertSee(author.Email, "Make admin", "you")
			app.Post(fmt.Sprintf("/admin/users/%d/admin", author.ID), nil).AssertRedirect("/admin/users")
			app.AssertDatabaseHas("users", apptest.Row{"id": author.ID, "is_admin": true})
			app.Post(fmt.Sprintf("/admin/users/%d/admin", admin.ID), nil).AssertForbidden()
			app.Delete(fmt.Sprintf("/admin/users/%d", admin.ID)).AssertForbidden()

			// Deleting an account takes its posts.
			factories.PostBy(author).MustCreate(app)
			app.Delete(fmt.Sprintf("/admin/users/%d", author.ID)).AssertRedirect("/admin/users")
			app.AssertDatabaseMissing("users", apptest.Row{"id": author.ID})
		})
	}
}

func TestAdminsMayEditAnyPost(t *testing.T) {
	for _, tg := range targets(t) {
		t.Run(tg.name, func(t *testing.T) {
			app := newApp(t, tg)
			admin := factories.User().State(func(u *models.User) { u.IsAdmin = true }).MustCreate(app)
			author := factories.User().MustCreate(app)
			post := factories.PostBy(author).MustCreate(app)
			app.NewClient().ActingAs(factories.User().MustCreate(app)).Get(fmt.Sprintf("/posts/%d/edit", post.ID)).AssertForbidden()
			app.ActingAs(admin).Get(fmt.Sprintf("/posts/%d/edit", post.ID)).AssertOK()
		})
	}
}
