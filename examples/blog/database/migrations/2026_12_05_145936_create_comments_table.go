package migrations

import "github.com/isurutmv/cogwheel/database/schema"

// CreateCommentsTable creates the comments table.
type CreateCommentsTable struct{}

// Up runs the migration.
func (CreateCommentsTable) Up(s *schema.Builder) error {
	return s.Create("comments", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("post_id").Constrained().CascadeOnDelete()
		t.String("author_name")
		t.Text("body")
		t.Timestamps()
	})
}

// Down reverses the migration.
func (CreateCommentsTable) Down(s *schema.Builder) error {
	return s.DropIfExists("comments")
}
