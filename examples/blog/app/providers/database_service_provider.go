package providers

import (
	"context"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/migrate"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/orm"
	"github.com/isurutmv/cogwheel/validation"

	"github.com/isurutmv/cogwheel/examples/blog/config"
	"github.com/isurutmv/cogwheel/examples/blog/database/migrations"
	"github.com/isurutmv/cogwheel/examples/blog/database/seeders"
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
