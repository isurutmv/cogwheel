package routes

import (
	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/authz"
	"github.com/isurutmv/cogwheel/http"

	"github.com/isurutmv/cogwheel/examples/blog/app/http/controllers/admin"
)

// Admin registers the administration area, for administrators only (make one
// with ./app blog:make-admin you@example.com).
func Admin(r *http.Router) {
	posts := admin.PostController{}
	users := admin.UserController{}
	r.Middleware(auth.Authenticate(), auth.Verified(), authz.Can("admin")).Name("admin.").Group("/admin", func(r *http.Router) {
		r.Get("", admin.DashboardController{}.Show).Name("dashboard")
		r.Get("/posts", posts.Index).Name("posts.index")
		r.Post("/posts/{post}/publish", posts.TogglePublished).Name("posts.publish")
		r.Delete("/posts/{post}", posts.Destroy).Name("posts.destroy")
		r.Get("/users", users.Index).Name("users.index")
		r.Post("/users/{user}/admin", users.ToggleAdmin).Name("users.admin")
		r.Delete("/users/{user}", users.Destroy).Name("users.destroy")
	})
}
