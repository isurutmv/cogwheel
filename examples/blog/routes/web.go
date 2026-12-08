// Package routes defines the application's HTTP routes.
package routes

import (
	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/http"

	"github.com/isurutmv/cogwheel/examples/blog/app/http/controllers"
)

// Web registers the routes for your web interface. Files in public/ are served
// automatically (see bootstrap/app.go).
func Web(r *http.Router) {
	r.Get("/", controllers.HomeController{}.Index).Name("home")

	// Reading is public; writing needs a verified user (PostPolicy has the rest).
	posts := &controllers.PostController{}
	r.Resource("posts", posts, http.Only("index", "show"))
	r.Middleware(auth.Authenticate(), auth.Verified()).Resource("posts", posts, http.Except("index", "show"))
	r.Post("/posts/{post}/comments", (&controllers.CommentController{}).Store).Name("posts.comments.store")
	Auth(r)
	Admin(r)
	// cogwheel:routes
}
