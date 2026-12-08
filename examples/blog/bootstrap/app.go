// Package bootstrap assembles the application.
package bootstrap

import (
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http/middleware"

	blog "github.com/isurutmv/cogwheel/examples/blog"
	"github.com/isurutmv/cogwheel/examples/blog/config"
	"github.com/isurutmv/cogwheel/examples/blog/routes"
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
