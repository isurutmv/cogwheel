// Package controllers holds the application's HTTP controllers.
package controllers

import (
	"runtime"

	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"

	"github.com/isurutmv/cogwheel/examples/blog/config"
)

// HomeController serves the welcome page.
type HomeController struct{}

// Index renders resources/views/welcome.html.
func (HomeController) Index(c *http.Context) error {
	cfg := config.App()
	return c.View("welcome", http.Map{
		"Name":            cfg.Name,
		"Env":             cfg.Env,
		"CogwheelVersion": foundation.Version,
		"GoVersion":       runtime.Version(),
	})
}
