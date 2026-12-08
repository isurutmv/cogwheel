// Package providers holds the application's service providers.
package providers

import "github.com/isurutmv/cogwheel/foundation"

// AppServiceProvider is the place to register and boot your own services.
type AppServiceProvider struct{}

// Register binds services into the container. It runs for every provider before
// any provider boots, so don't resolve other services here.
//
//	container.Singleton(app.Container(), func(c *container.Container) (*billing.Client, error) {
//		return billing.New(env.Must("BILLING_KEY")), nil
//	})
func (p *AppServiceProvider) Register(app *foundation.Application) error {
	return nil
}

// Boot runs after all providers are registered; other services are available here.
func (p *AppServiceProvider) Boot(app *foundation.Application) error {
	return nil
}
