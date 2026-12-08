package migrations

import "github.com/isurutmv/cogwheel/database/schema"

// CreatePostTagTable creates the post_tag table.
type CreatePostTagTable struct{}

// Up runs the migration.
func (CreatePostTagTable) Up(s *schema.Builder) error {
	return s.Create("post_tag", func(t *schema.Blueprint) {
		t.ForeignID("post_id").Constrained().CascadeOnDelete()
		t.ForeignID("tag_id").Constrained().CascadeOnDelete()
		t.Primary("post_id", "tag_id")
	})
}

// Down reverses the migration.
func (CreatePostTagTable) Down(s *schema.Builder) error {
	return s.DropIfExists("post_tag")
}
