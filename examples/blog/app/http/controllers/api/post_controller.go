// Package api holds the JSON API controllers.
package api

import (
	"context"
	"strings"

	"github.com/isurutmv/torque/database"
	"github.com/isurutmv/torque/http"
	"github.com/isurutmv/torque/orm"

	"github.com/isurutmv/torque/examples/blog/app/models"
)

// PostController is the posts API: r.APIResource("posts", &api.PostController{}).
type PostController struct{}

// PostInput is the body of store and update requests.
type PostInput struct {
	UserID    int64    `json:"user_id"`
	Title     *string  `json:"title"`
	Body      *string  `json:"body"`
	Published *bool    `json:"published"`
	Tags      []string `json:"tags"`
}

// Index lists posts, newest first: GET /api/posts?search=go&tag=web&drafts=1&page=2
func (ctl *PostController) Index(c *http.Context) error {
	posts := models.Posts
	q := posts.Query().
		With(posts.Author, posts.Tags).
		When(!c.QueryBool("drafts", false), func(q *orm.Query[models.Post]) { q.Scope(models.PublishedPosts) }).
		OrderBy(posts.CreatedAt.Desc(), posts.ID.Desc())
	if s := c.Query("search"); s != "" {
		q.Where(database.Or(posts.Title.Contains(s), posts.Body.Contains(s)))
	}
	if tag := c.Query("tag"); tag != "" {
		q.Where(posts.Tags.Has(models.Tags.Name.Eq(tag)))
	}
	if author := c.QueryInt("author", 0); author > 0 {
		q.Where(posts.UserID.Eq(int64(author)))
	}
	if cursor := c.Query("cursor"); cursor != "" || c.QueryBool("cursor_mode", false) {
		page, err := q.CursorPaginate(c, c.QueryInt("per_page", 10), cursor)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, page)
	}
	page, err := q.Paginate(c, c.QueryInt("page", 1), c.QueryInt("per_page", 10))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, page)
}

// Show returns a post with its author, tags and comments: GET /api/posts/{post}
func (ctl *PostController) Show(c *http.Context) error {
	post, err := findPost(c, models.Posts.Author, models.Posts.Tags, models.Posts.Comments)
	if err != nil {
		return err // a missing post becomes a 404
	}
	return c.JSON(http.StatusOK, http.Map{"data": post})
}

// Store creates a post: POST /api/posts
func (ctl *PostController) Store(c *http.Context) error {
	var in PostInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Title == nil || strings.TrimSpace(*in.Title) == "" || in.Body == nil {
		return http.Abort(http.StatusUnprocessableEntity, "title and body are required")
	}
	if ok, err := models.Users.Where(models.Users.ID.Eq(in.UserID)).Exists(c); err != nil || !ok {
		if err != nil {
			return err
		}
		return http.Abort(http.StatusUnprocessableEntity, "user_id doesn't match a user")
	}
	post := &models.Post{UserID: in.UserID, Title: *in.Title, Body: *in.Body, Published: in.Published != nil && *in.Published}
	err := orm.Transaction(c, func(ctx context.Context) error {
		if err := models.Posts.Insert(ctx, post); err != nil {
			return err
		}
		return syncTags(ctx, post, in.Tags)
	})
	if err != nil {
		return err
	}
	if err := models.Posts.Load(c, []*models.Post{post}, models.Posts.Author, models.Posts.Tags); err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, http.Map{"data": post})
}

// Update changes a post: PUT/PATCH /api/posts/{post}
func (ctl *PostController) Update(c *http.Context) error {
	post, err := findPost(c)
	if err != nil {
		return err
	}
	var in PostInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Title != nil {
		if strings.TrimSpace(*in.Title) == "" {
			return http.Abort(http.StatusUnprocessableEntity, "title can't be empty")
		}
		post.Title = *in.Title
	}
	if in.Body != nil {
		post.Body = *in.Body
	}
	if in.Published != nil {
		post.Published = *in.Published
	}
	if err := models.Posts.Save(c, post); err != nil {
		return err
	}
	if in.Tags != nil {
		if err := syncTags(c, post, in.Tags); err != nil {
			return err
		}
	}
	if err := models.Posts.Load(c, []*models.Post{post}, models.Posts.Author, models.Posts.Tags); err != nil {
		return err
	}
	return c.JSON(http.StatusOK, http.Map{"data": post})
}

// Destroy soft-deletes a post: DELETE /api/posts/{post}
func (ctl *PostController) Destroy(c *http.Context) error {
	post, err := findPost(c)
	if err != nil {
		return err
	}
	if err := models.Posts.Delete(c, post); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

func findPost(c *http.Context, rels ...orm.Eager[models.Post]) (*models.Post, error) {
	id, err := c.ParamInt("post")
	if err != nil {
		return nil, err
	}
	return models.Posts.With(rels...).Find(c, id)
}

// syncTags links post to the named tags, creating missing ones.
func syncTags(ctx context.Context, post *models.Post, names []string) error {
	var ids []int64
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		tag, err := models.Tags.FirstOrCreate(ctx, models.Tag{Name: name}, models.Tags.Name)
		if err != nil {
			return err
		}
		ids = append(ids, tag.ID)
	}
	return models.Posts.Tags.Sync(ctx, post, ids)
}
