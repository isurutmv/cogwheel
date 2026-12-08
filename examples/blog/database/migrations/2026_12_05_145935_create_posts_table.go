package migrations

import "github.com/isurutmv/cogwheel/database/schema"

// CreatePostsTable creates the posts table.
type CreatePostsTable struct{}

// Up runs the migration.
func (CreatePostsTable) Up(s *schema.Builder) error {
	return s.Create("posts", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("user_id").Constrained().CascadeOnDelete()
		t.String("title")
		t.Text("body")
		t.Boolean("published").Default(false).Index()
		t.Timestamps()
		t.SoftDeletes()
	})
}

// Down reverses the migration.
func (CreatePostsTable) Down(s *schema.Builder) error {
	return s.DropIfExists("posts")
}
