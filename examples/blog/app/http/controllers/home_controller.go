// Package controllers holds the application's HTTP controllers.
package controllers

import (
	"bytes"
	"html/template"
	"runtime"

	"github.com/isurutmv/torque/foundation"
	"github.com/isurutmv/torque/http"

	blog "github.com/isurutmv/torque/examples/blog"
	"github.com/isurutmv/torque/examples/blog/config"
)

// HomeController serves the welcome page.
type HomeController struct{}

// Index renders resources/views/welcome.html.
func (HomeController) Index(c *http.Context) error {
	tmpl, err := template.ParseFS(blog.Views(), "welcome.html")
	if err != nil {
		return err
	}
	cfg := config.App()
	var page bytes.Buffer
	err = tmpl.Execute(&page, map[string]any{
		"Name":          cfg.Name,
		"Env":           cfg.Env,
		"TorqueVersion": foundation.Version,
		"GoVersion":     runtime.Version(),
	})
	if err != nil {
		return err
	}
	return c.HTML(http.StatusOK, page.String())
}
