// Package bootstrap assembles the application.
package bootstrap

import (
	"github.com/isurutmv/torque/foundation"
	"github.com/isurutmv/torque/http/middleware"

	blog "github.com/isurutmv/torque/examples/blog"
	"github.com/isurutmv/torque/examples/blog/config"
	"github.com/isurutmv/torque/examples/blog/routes"
)

// App configures the application: providers, commands, global middleware and routes.
func App() *foundation.Application {
	return foundation.New(config.App()).
		WithProviders(Providers()...).
		WithCommands(Commands()...).
		WithSchedule(routes.Schedule).
		WithMiddleware(
			middleware.SecureHeaders(),
			middleware.Gzip(),
		).
		WithRouting(foundation.Routing{
			Web:    routes.Web,
			API:    routes.API,
			Public: blog.Public(), // public/ files, served when no route matches
		})
}
