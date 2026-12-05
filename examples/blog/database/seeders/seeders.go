// Package seeders fills the database with records for development and tests.
package seeders

import "github.com/isurutmv/torque/database/seed"

// All lists the seeders `torque db:seed [Name]` can run; DatabaseSeeder runs by
// default. `torque make:seeder` adds new ones here.
func All() []seed.Seeder {
	return []seed.Seeder{
		DatabaseSeeder{},
		BlogSeeder{},
		// torque:seeders
	}
}
