// Package routes defines the application's HTTP routes.
package routes

import (
	"io/fs"

	"github.com/isurutmv/torque/http"

	blog "github.com/isurutmv/torque/examples/blog"
	"github.com/isurutmv/torque/examples/blog/app/http/controllers"
)

// Web registers the routes for your web interface.
func Web(r *http.Router) {
	r.Get("/", controllers.HomeController{}.Index).Name("home")

	public := blog.Public()
	if assets, err := fs.Sub(public, "assets"); err == nil {
		r.StaticFS("/assets", assets)
	}
	r.Get("/favicon.ico", func(c *http.Context) error { return c.FileFS(public, "favicon.svg") })
	r.Get("/robots.txt", func(c *http.Context) error { return c.FileFS(public, "robots.txt") })
}
