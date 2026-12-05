package providers

import (
	"context"

	"github.com/isurutmv/torque/console"
	"github.com/isurutmv/torque/container"
	"github.com/isurutmv/torque/database"
	"github.com/isurutmv/torque/database/migrate"
	"github.com/isurutmv/torque/foundation"
	"github.com/isurutmv/torque/orm"
	"github.com/isurutmv/torque/validation"

	"github.com/isurutmv/torque/examples/blog/config"
	"github.com/isurutmv/torque/examples/blog/database/migrations"
	"github.com/isurutmv/torque/examples/blog/database/seeders"
)

// DatabaseServiceProvider connects the database and the ORM, and adds the
// migrate and db:* console commands. Connections open on first use.
type DatabaseServiceProvider struct{}

// Register binds the connection manager. Resolve it with
// container.MustMake[*database.Manager](app.Container()).
func (p *DatabaseServiceProvider) Register(app *foundation.Application) error {
	manager := database.NewManager(config.Database(),
		database.WithLogger(app.Logger()),
		database.WithBasePath(app.BasePath()),
	)
	container.Instance(app.Container(), manager)
	orm.Use(manager)
	validation.UsePresenceVerifier(manager) // the unique and exists rules
	app.OnShutdown(func(context.Context) error { return manager.Close() })
	return nil
}

// Commands adds migrate, migrate:rollback, migrate:fresh, migrate:status,
// db:seed, db:wipe and db:show.
func (p *DatabaseServiceProvider) Commands(app *foundation.Application) []console.Command {
	return migrate.Commands(migrate.CommandOptions{
		DB: func() (*database.DB, error) {
			return container.MustMake[*database.Manager](app.Container()).Connection("")
		},
		Migrations: migrations.All(),
		Seeders:    seeders.All(),
		Production: app.IsProduction,
	})
}
