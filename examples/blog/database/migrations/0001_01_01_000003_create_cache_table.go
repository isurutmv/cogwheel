package migrations

import "github.com/isurutmv/cogwheel/database/schema"

// CreateCacheTable creates the table of the database cache driver.
type CreateCacheTable struct{}

// Up runs the migration.
func (CreateCacheTable) Up(s *schema.Builder) error {
	return s.Create("cache", func(t *schema.Blueprint) {
		t.String("key").Primary()
		t.MediumText("value")
		t.BigInteger("expiration").Index()
	})
}

// Down reverses the migration.
func (CreateCacheTable) Down(s *schema.Builder) error {
	return s.DropIfExists("cache")
}
