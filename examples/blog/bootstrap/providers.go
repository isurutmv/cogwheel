package bootstrap

import (
	"github.com/isurutmv/cogwheel/foundation"

	"github.com/isurutmv/cogwheel/examples/blog/app/providers"
)

// Providers lists the application's service providers in registration order.
// `cogwheel make:provider` adds new providers here.
func Providers() []foundation.Provider {
	return []foundation.Provider{
		&providers.DatabaseServiceProvider{},
		&providers.InfrastructureServiceProvider{},
		&providers.WebServiceProvider{},
		&providers.AuthServiceProvider{},
		&providers.EventServiceProvider{},
		&providers.AppServiceProvider{},
		// cogwheel:providers
	}
}
