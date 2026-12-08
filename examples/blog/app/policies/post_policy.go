package policies

import (
	"context"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// PostPolicy decides what users may do with posts. Anyone may read published
// posts (no check needed); only verified users write, and only authors change
// their own posts:
//
//	authz.Authorize(c, "update", post)          // in handlers
//	{{if .auth.Can "update" .post}}...{{end}}   // in templates
type PostPolicy struct{}

// Create lets verified users write posts.
func (PostPolicy) Create(ctx context.Context, user *models.User) bool {
	return user.AuthEmailVerified()
}

// Update lets authors edit their posts.
func (PostPolicy) Update(ctx context.Context, user *models.User, post *models.Post) bool {
	return post.UserID == user.ID
}

// Delete lets authors delete their posts.
func (PostPolicy) Delete(ctx context.Context, user *models.User, post *models.Post) bool {
	return post.UserID == user.ID
}
