package bootstrap

import (
	"github.com/isurutmv/torque/foundation"

	"github.com/isurutmv/torque/examples/blog/app/providers"
)

// Providers lists the application's service providers in registration order.
// `torque make:provider` adds new providers here.
func Providers() []foundation.Provider {
	return []foundation.Provider{
		&providers.DatabaseServiceProvider{},
		&providers.InfrastructureServiceProvider{},
		&providers.WebServiceProvider{},
		&providers.AuthServiceProvider{},
		&providers.EventServiceProvider{},
		&providers.AppServiceProvider{},
		// torque:providers
	}
}
