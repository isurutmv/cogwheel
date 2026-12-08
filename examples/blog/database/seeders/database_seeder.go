package seeders

import (
	"context"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/seed"
)

// DatabaseSeeder runs on `cogwheel db:seed` and `cogwheel migrate --seed`.
type DatabaseSeeder struct{}

// Run seeds the database.
func (DatabaseSeeder) Run(ctx context.Context, db *database.DB) error {
	return seed.Call(ctx, db, BlogSeeder{})
}
