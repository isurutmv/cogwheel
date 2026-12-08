package api

import (
	"strings"

	"github.com/isurutmv/cogwheel/http"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// CommentController handles a post's comments.
type CommentController struct{}

// Index lists a post's comments, oldest first: GET /api/posts/{post}/comments
func (ctl *CommentController) Index(c *http.Context) error {
	post, err := findPost(c)
	if err != nil {
		return err
	}
	comments, err := models.Posts.Comments.Of(post).Oldest().Get(c)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, http.Map{"data": comments})
}

// Store adds a comment: POST /api/posts/{post}/comments
func (ctl *CommentController) Store(c *http.Context) error {
	post, err := findPost(c)
	if err != nil {
		return err
	}
	var in struct {
		AuthorName string `json:"author_name"`
		Body       string `json:"body"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if strings.TrimSpace(in.AuthorName) == "" || strings.TrimSpace(in.Body) == "" {
		return http.Abort(http.StatusUnprocessableEntity, "author_name and body are required")
	}
	comment, err := models.Posts.Comments.Create(c, post, models.Comment{AuthorName: in.AuthorName, Body: in.Body})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, http.Map{"data": comment})
}
