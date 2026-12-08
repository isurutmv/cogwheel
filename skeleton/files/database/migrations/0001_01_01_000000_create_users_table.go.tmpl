package migrations

import "github.com/isurutmv/cogwheel/database/schema"

// CreateUsersTable creates the users table and the table for password reset
// tokens.
type CreateUsersTable struct{}

// Up runs the migration.
func (CreateUsersTable) Up(s *schema.Builder) error {
	if err := s.Create("users", func(t *schema.Blueprint) {
		t.ID()
		t.String("name")
		t.String("email").Unique()
		t.Timestamp("email_verified_at").Nullable()
		t.String("password")
		t.RememberToken()
		t.Timestamps()
	}); err != nil {
		return err
	}
	return s.Create("password_reset_tokens", func(t *schema.Blueprint) {
		t.String("email").Primary()
		t.String("token")
		t.Timestamp("created_at").Nullable()
	})
}

// Down reverses the migration.
func (CreateUsersTable) Down(s *schema.Builder) error {
	if err := s.DropIfExists("password_reset_tokens"); err != nil {
		return err
	}
	return s.DropIfExists("users")
}
