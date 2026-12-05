// Package requests holds the input structs of the web forms, with their rules.
package requests

import "strings"

// PostRequest is the create and edit post form.
type PostRequest struct {
	UserID    int64  `form:"user_id" validate:"required|exists:users,id"`
	Title     string `form:"title" validate:"required|max:120"`
	Body      string `form:"body" validate:"required|min:10"`
	Published bool   `form:"published"`
	Tags      string `form:"tags" validate:"max:200"`
}

// TagList splits the comma-separated tags field.
func (r *PostRequest) TagList() []string { return strings.Split(r.Tags, ",") }

// CommentRequest is the comment form under a post.
type CommentRequest struct {
	AuthorName string `form:"author_name" validate:"required|max:80"`
	Body       string `form:"body" validate:"required|max:1000"`
}
