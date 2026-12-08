// Package admin holds the controllers of the administration area, /admin,
// which only administrators reach (the "admin" gate, AuthServiceProvider).
package admin

import (
	"context"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/i18n"
	"github.com/isurutmv/cogwheel/orm"
	"github.com/isurutmv/cogwheel/session"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// DashboardController shows the blog's numbers.
type DashboardController struct{}

// Show renders the dashboard: GET /admin
func (DashboardController) Show(c *http.Context) error {
	counts := map[string]int64{}
	for name, count := range map[string]func(context.Context) (int64, error){
		"users": models.Users.Count,
		"posts": models.Posts.Count,
		"drafts": func(ctx context.Context) (int64, error) {
			return models.Posts.Where(models.Posts.Published.IsFalse()).Count(ctx)
		},
		"comments": models.Comments.Count,
		"admins": func(ctx context.Context) (int64, error) {
			return models.Users.Where(models.Users.IsAdmin.IsTrue()).Count(ctx)
		},
	} {
		n, err := count(c)
		if err != nil {
			return err
		}
		counts[name] = n
	}
	recent, err := models.Posts.Query().With(models.Posts.Author).OrderBy(models.Posts.CreatedAt.Desc(), models.Posts.ID.Desc()).Limit(5).Get(c)
	if err != nil {
		return err
	}
	return c.View("admin/dashboard", http.Map{"counts": counts, "recent": recent})
}

// PostController manages every post, drafts included.
type PostController struct{}

// Index lists posts, with a search: GET /admin/posts
func (PostController) Index(c *http.Context) error {
	posts := models.Posts
	q := posts.Query().With(posts.Author).OrderBy(posts.CreatedAt.Desc(), posts.ID.Desc())
	if search := c.Query("q"); search != "" {
		q.Where(database.Or(posts.Title.Contains(search), posts.Body.Contains(search)))
	}
	page, err := q.Paginate(c, c.QueryInt("page", 1), 20)
	if err != nil {
		return err
	}
	return c.View("admin/posts", http.Map{"posts": page, "search": c.Query("q")})
}

// TogglePublished publishes a draft or unpublishes a post: POST /admin/posts/{post}/publish
func (PostController) TogglePublished(c *http.Context) error {
	post, err := models.Posts.Find(c, c.Param("post"))
	if err != nil {
		return err
	}
	post.Published = !post.Published
	if err := models.Posts.Save(c, post, models.Posts.Published); err != nil {
		return err
	}
	return back(c, "posts", i18n.T(c, "Saved."))
}

// Destroy deletes a post: DELETE /admin/posts/{post}
func (PostController) Destroy(c *http.Context) error {
	post, err := models.Posts.Find(c, c.Param("post"))
	if err != nil {
		return err
	}
	if err := models.Posts.Delete(c, post); err != nil {
		return err
	}
	return back(c, "posts", i18n.T(c, "Deleted."))
}

// UserController manages accounts.
type UserController struct{}

// Index lists users, with a search: GET /admin/users
func (UserController) Index(c *http.Context) error {
	users := models.Users
	q := users.Query().OrderBy(users.CreatedAt.Desc(), users.ID.Desc())
	if search := c.Query("q"); search != "" {
		q.Where(database.Or(users.Name.Contains(search), users.Email.Contains(search)))
	}
	page, err := q.Paginate(c, c.QueryInt("page", 1), 20)
	if err != nil {
		return err
	}
	return c.View("admin/users", http.Map{"users": page, "search": c.Query("q"), "me": auth.User[*models.User](c).ID})
}

// ToggleAdmin grants or revokes administration: POST /admin/users/{user}/admin
func (UserController) ToggleAdmin(c *http.Context) error {
	user, err := otherUser(c)
	if err != nil {
		return err
	}
	user.IsAdmin = !user.IsAdmin
	if err := models.Users.Save(c, user, models.Users.IsAdmin); err != nil {
		return err
	}
	return back(c, "users", i18n.T(c, "Saved."))
}

// Destroy deletes an account and its posts: DELETE /admin/users/{user}
func (UserController) Destroy(c *http.Context) error {
	user, err := otherUser(c)
	if err != nil {
		return err
	}
	err = orm.Transaction(c, func(ctx context.Context) error {
		if _, err := models.Posts.Where(models.Posts.UserID.Eq(user.ID)).Delete(ctx); err != nil {
			return err
		}
		return models.Users.Delete(ctx, user)
	})
	if err != nil {
		return err
	}
	return back(c, "users", i18n.T(c, "Deleted."))
}

// otherUser loads the {user} of the route, refusing the administrator's own
// account so they can't lock themselves out.
func otherUser(c *http.Context) (*models.User, error) {
	user, err := models.Users.Find(c, c.Param("user"))
	if err != nil {
		return nil, err
	}
	if user.ID == auth.User[*models.User](c).ID {
		return nil, http.NewError(http.StatusForbidden, i18n.T(c, "You can't change your own account here."))
	}
	return user, nil
}

func back(c *http.Context, page, status string) error {
	session.From(c).Flash("status", status)
	return c.RedirectRoute("admin." + page + ".index")
}
