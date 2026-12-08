// Package seeders fills the database with records for development and tests.
package seeders

import "github.com/isurutmv/cogwheel/database/seed"

// All lists the seeders `cogwheel db:seed [Name]` can run; DatabaseSeeder runs by
// default. `cogwheel make:seeder` adds new ones here.
func All() []seed.Seeder {
	return []seed.Seeder{
		DatabaseSeeder{},
		BlogSeeder{},
		// cogwheel:seeders
	}
}
