package controllers

import (
	"context"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/authz"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/i18n"
	"github.com/isurutmv/cogwheel/orm"
	"github.com/isurutmv/cogwheel/session"

	"github.com/isurutmv/cogwheel/examples/blog/app/http/requests"
	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// PostController is the server-rendered posts resource. Reading is public;
// writing needs a logged-in user, and PostPolicy decides who may change a post.
type PostController struct{}

// Index lists posts, newest first, with search and a tag filter: GET /posts
func (ctl *PostController) Index(c *http.Context) error {
	posts := models.Posts
	q := posts.Query().With(posts.Author, posts.Tags).OrderBy(posts.CreatedAt.Desc(), posts.ID.Desc())
	search, tag := c.Query("q"), c.Query("tag")
	if search != "" {
		q.Where(database.Or(posts.Title.Contains(search), posts.Body.Contains(search)))
	}
	if tag != "" {
		q.Where(posts.Tags.Has(models.Tags.Name.Eq(tag)))
	}
	page, err := q.Paginate(c, c.QueryInt("page", 1), 5)
	if err != nil {
		return err
	}
	tags, err := models.Tags.Query().OrderBy(models.Tags.Name.Asc()).Get(c)
	if err != nil {
		return err
	}
	return c.View("posts/index", http.Map{
		"posts": page, "tags": tags, "search": search, "tag": tag,
		"newPost": (*models.Post)(nil), // for {{.auth.Can "create" .newPost}}
	})
}

// Show displays a post with its comments: GET /posts/{post}
func (ctl *PostController) Show(c *http.Context) error {
	post, err := findPost(c, models.Posts.Author, models.Posts.Tags,
		models.Posts.Comments.Scope(func(q *orm.Query[models.Comment]) { q.Oldest() }))
	if err != nil {
		return err
	}
	return c.View("posts/show", http.Map{"post": post})
}

// Create shows the new post form: GET /posts/create
func (ctl *PostController) Create(c *http.Context) error {
	if err := authz.Authorize(c, "create", (*models.Post)(nil)); err != nil {
		return err
	}
	return ctl.form(c, "posts/create", &models.Post{Published: true})
}

// Store saves a new post: POST /posts
func (ctl *PostController) Store(c *http.Context) error {
	if err := authz.Authorize(c, "create", (*models.Post)(nil)); err != nil {
		return err
	}
	var req requests.PostRequest
	if err := c.Validate(&req); err != nil {
		return err // back to the form, with errors and input
	}
	author := auth.User[*models.User](c)
	post := &models.Post{UserID: author.ID, Title: req.Title, Body: req.Body, Published: req.Published}
	err := orm.Transaction(c, func(ctx context.Context) error {
		if err := models.Posts.Insert(ctx, post); err != nil {
			return err
		}
		return models.SyncTags(ctx, post, req.TagList())
	})
	if err != nil {
		return err
	}
	session.From(c).Flash("status", i18n.T(c, "posts.created"))
	return c.RedirectRoute("posts.show", post.ID)
}

// Edit shows the edit form: GET /posts/{post}/edit
func (ctl *PostController) Edit(c *http.Context) error {
	post, err := findPost(c, models.Posts.Tags)
	if err != nil {
		return err
	}
	if err := authz.Authorize(c, "update", post); err != nil {
		return err
	}
	return ctl.form(c, "posts/edit", post)
}

// Update saves changes: PUT /posts/{post}
func (ctl *PostController) Update(c *http.Context) error {
	post, err := findPost(c)
	if err != nil {
		return err
	}
	if err := authz.Authorize(c, "update", post); err != nil {
		return err
	}
	var req requests.PostRequest
	if err := c.Validate(&req); err != nil {
		return err
	}
	post.Title, post.Body, post.Published = req.Title, req.Body, req.Published
	err = orm.Transaction(c, func(ctx context.Context) error {
		if err := models.Posts.Save(ctx, post); err != nil {
			return err
		}
		return models.SyncTags(ctx, post, req.TagList())
	})
	if err != nil {
		return err
	}
	session.From(c).Flash("status", i18n.T(c, "posts.updated"))
	return c.RedirectRoute("posts.show", post.ID)
}

// Destroy soft-deletes a post: DELETE /posts/{post}
func (ctl *PostController) Destroy(c *http.Context) error {
	post, err := findPost(c)
	if err != nil {
		return err
	}
	if err := authz.Authorize(c, "delete", post); err != nil {
		return err
	}
	if err := models.Posts.Delete(c, post); err != nil {
		return err
	}
	session.From(c).Flash("status", i18n.T(c, "posts.deleted", "title", post.Title))
	return c.RedirectRoute("posts.index")
}

func (ctl *PostController) form(c *http.Context, view string, post *models.Post) error {
	return c.View(view, http.Map{"post": post, "tags": models.TagNames(post)})
}

func findPost(c *http.Context, rels ...orm.Eager[models.Post]) (*models.Post, error) {
	id, err := c.ParamInt("post")
	if err != nil {
		return nil, err
	}
	return models.Posts.With(rels...).Find(c, id)
}

// CommentController stores comments posted under a post.
type CommentController struct{}

// Store adds a comment: POST /posts/{post}/comments
func (ctl *CommentController) Store(c *http.Context) error {
	post, err := findPost(c)
	if err != nil {
		return err
	}
	var req requests.CommentRequest
	if err := c.Validate(&req); err != nil {
		return err
	}
	if _, err := models.Posts.Comments.Create(c, post, models.Comment{AuthorName: req.AuthorName, Body: req.Body}); err != nil {
		return err
	}
	session.From(c).Flash("status", i18n.T(c, "comments.added"))
	url, err := c.URL("posts.show", post.ID)
	if err != nil {
		return err
	}
	return c.Redirect(url+"#comments", http.StatusSeeOther)
}
