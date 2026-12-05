package seeders

import (
	"context"

	"github.com/isurutmv/torque/database"
	"github.com/isurutmv/torque/database/seed"
)

// DatabaseSeeder runs on `torque db:seed` and `torque migrate --seed`.
type DatabaseSeeder struct{}

// Run seeds the database.
func (DatabaseSeeder) Run(ctx context.Context, db *database.DB) error {
	return seed.Call(ctx, db, BlogSeeder{})
}
