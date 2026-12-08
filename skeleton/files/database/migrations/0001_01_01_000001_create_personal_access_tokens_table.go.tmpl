package migrations

import "github.com/isurutmv/cogwheel/database/schema"

// CreatePersonalAccessTokensTable creates the table for API tokens (the "api"
// auth guard).
type CreatePersonalAccessTokensTable struct{}

// Up runs the migration.
func (CreatePersonalAccessTokensTable) Up(s *schema.Builder) error {
	return s.Create("personal_access_tokens", func(t *schema.Blueprint) {
		t.ID()
		t.String("user_id", 64).Index()
		t.String("name")
		t.String("token", 64).Unique()
		t.Text("abilities").Nullable()
		t.Timestamp("last_used_at").Nullable()
		t.Timestamp("expires_at").Nullable()
		t.Timestamps()
	})
}

// Down reverses the migration.
func (CreatePersonalAccessTokensTable) Down(s *schema.Builder) error {
	return s.DropIfExists("personal_access_tokens")
}
