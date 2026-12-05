package migrations

import "github.com/isurutmv/torque/database/schema"

// CreateUsersTable creates the users table.
type CreateUsersTable struct{}

// Up runs the migration.
func (CreateUsersTable) Up(s *schema.Builder) error {
	return s.Create("users", func(t *schema.Blueprint) {
		t.ID()
		t.String("name")
		t.String("email").Unique()
		t.Timestamp("email_verified_at").Nullable()
		t.String("password")
		t.RememberToken()
		t.Timestamps()
	})
}

// Down reverses the migration.
func (CreateUsersTable) Down(s *schema.Builder) error {
	return s.DropIfExists("users")
}
