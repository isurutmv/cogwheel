package migrations

import "github.com/isurutmv/cogwheel/database/schema"

// AddIsAdminToUsersTable lets users administer the blog.
type AddIsAdminToUsersTable struct{}

// Up adds the column.
func (AddIsAdminToUsersTable) Up(s *schema.Builder) error {
	return s.Table("users", func(t *schema.Blueprint) {
		t.Boolean("is_admin").Default(false)
	})
}

// Down drops it.
func (AddIsAdminToUsersTable) Down(s *schema.Builder) error {
	return s.Table("users", func(t *schema.Blueprint) {
		t.DropColumn("is_admin")
	})
}
