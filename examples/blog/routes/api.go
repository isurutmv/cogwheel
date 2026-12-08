package routes

import (
	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/http"

	"github.com/isurutmv/cogwheel/examples/blog/app/http/controllers/api"
)

// API registers routes under /api. Errors on these routes are always rendered as JSON.
func API(r *http.Router) {
	r.Get("/health", func(c *http.Context) error {
		return c.JSON(http.StatusOK, http.Map{"status": "ok"})
	}).Name("health")

	// Reading is public; writing needs an API token that can write posts:
	// Authorization: Bearer <token>.
	posts := &api.PostController{}
	r.APIResource("posts", posts, http.Only("index", "show"))
	r.Middleware(auth.Authenticate("api"), auth.Abilities("posts:write")).
		APIResource("posts", posts, http.Except("index", "show"))
	comments := &api.CommentController{}
	r.Get("/posts/{post}/comments", comments.Index).Name("posts.comments.index")
	r.Post("/posts/{post}/comments", comments.Store).Name("posts.comments.store")
}
