package controllers

import "github.com/isurutmv/cogwheel/http"

// DashboardController shows the page users land on after logging in.
type DashboardController struct{}

// Show renders the dashboard.
func (DashboardController) Show(c *http.Context) error {
	return c.View("dashboard", nil)
}
