package migrations

import "github.com/isurutmv/torque/database/schema"

// CreateTagsTable creates the tags table.
type CreateTagsTable struct{}

// Up runs the migration.
func (CreateTagsTable) Up(s *schema.Builder) error {
	return s.Create("tags", func(t *schema.Blueprint) {
		t.ID()
		t.String("name", 50).Unique()
		t.Timestamps()
	})
}

// Down reverses the migration.
func (CreateTagsTable) Down(s *schema.Builder) error {
	return s.DropIfExists("tags")
}
