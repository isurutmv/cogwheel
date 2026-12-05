// Package controllers holds the application's HTTP controllers.
package controllers

import (
	"runtime"

	"github.com/isurutmv/torque/foundation"
	"github.com/isurutmv/torque/http"

	"github.com/isurutmv/torque/examples/blog/config"
)

// HomeController serves the welcome page.
type HomeController struct{}

// Index renders resources/views/welcome.html.
func (HomeController) Index(c *http.Context) error {
	cfg := config.App()
	return c.View("welcome", http.Map{
		"Name":          cfg.Name,
		"Env":           cfg.Env,
		"TorqueVersion": foundation.Version,
		"GoVersion":     runtime.Version(),
	})
}
