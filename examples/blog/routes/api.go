package routes

import (
	"github.com/isurutmv/torque/http"

	"github.com/isurutmv/torque/examples/blog/app/http/controllers/api"
)

// API registers routes under /api. Errors on these routes are always rendered as JSON.
func API(r *http.Router) {
	r.Get("/health", func(c *http.Context) error {
		return c.JSON(http.StatusOK, http.Map{"status": "ok"})
	}).Name("health")

	r.APIResource("posts", &api.PostController{})
	comments := &api.CommentController{}
	r.Get("/posts/{post}/comments", comments.Index).Name("posts.comments.index")
	r.Post("/posts/{post}/comments", comments.Store).Name("posts.comments.store")
}
