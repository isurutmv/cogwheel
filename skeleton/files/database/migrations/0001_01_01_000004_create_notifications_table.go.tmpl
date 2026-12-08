package migrations

import "github.com/isurutmv/cogwheel/database/schema"

// CreateNotificationsTable creates the table of the database notification channel.
type CreateNotificationsTable struct{}

// Up runs the migration.
func (CreateNotificationsTable) Up(s *schema.Builder) error {
	return s.Create("notifications", func(t *schema.Blueprint) {
		t.String("id").Primary()
		t.String("type")
		t.String("notifiable_type")
		t.String("notifiable_id")
		t.Text("data")
		t.Timestamp("read_at").Nullable()
		t.Timestamp("created_at").UseCurrent()
		t.Index("notifiable_type", "notifiable_id")
	})
}

// Down reverses the migration.
func (CreateNotificationsTable) Down(s *schema.Builder) error {
	return s.DropIfExists("notifications")
}
