package integration

import (
	"context"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/schema"
	"github.com/isurutmv/cogwheel/notify"
)

type inboxUser struct{ id string }

func (u inboxUser) RouteNotificationFor(ch string) any {
	if ch == "database" {
		return notify.DatabaseRoute{Type: "users", ID: u.id}
	}
	return nil
}

type commentPosted struct {
	PostID int64  `json:"post_id"`
	By     string `json:"by"`
}

func (commentPosted) Via(notify.Notifiable) []string { return []string{"database"} }
func (n commentPosted) ToDatabase(context.Context, notify.Notifiable) (map[string]any, error) {
	return map[string]any{"post_id": n.PostID, "by": n.By}, nil
}

func TestDatabaseNotifications(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		s := fresh(t, ctx, db)
		// The table cogwheel make:notifications-table creates.
		must(t, s.Create("notifications", func(t *schema.Blueprint) {
			t.String("id").Primary()
			t.String("type")
			t.String("notifiable_type")
			t.String("notifiable_id")
			t.Text("data")
			t.Timestamp("read_at").Nullable()
			t.Timestamp("created_at").UseCurrent()
			t.Index("notifiable_type", "notifiable_id")
		}))
		m := notify.NewManager(notify.WithDatabase(func() (*database.DB, error) { return db, nil }, ""))
		ann, bob := inboxUser{"1"}, inboxUser{"2"}
		must(t, m.Send(ctx, ann, commentPosted{PostID: 7, By: "Bob"}))
		time.Sleep(1100 * time.Millisecond) // created_at has second precision on some databases
		must(t, m.Send(ctx, ann, commentPosted{PostID: 8, By: "Cy"}))
		must(t, m.Send(ctx, bob, commentPosted{PostID: 9, By: "Ann"}))

		all, err := m.Notifications(ctx, ann, false)
		must(t, err)
		if len(all) != 2 || all[0].Data["by"] != "Cy" || all[0].Type != "integration.commentPosted" || all[0].Read() || all[1].Data["post_id"] != float64(7) {
			t.Fatalf("inbox = %+v", all)
		}
		if n, _ := m.UnreadCount(ctx, ann); n != 2 {
			t.Errorf("unread = %d", n)
		}
		must(t, m.MarkAsRead(ctx, ann, all[1].ID))
		unread, _ := m.Notifications(ctx, ann, true)
		if len(unread) != 1 || unread[0].ID != all[0].ID {
			t.Errorf("unread after marking one = %+v", unread)
		}
		must(t, m.MarkAsRead(ctx, ann))
		if n, _ := m.UnreadCount(ctx, ann); n != 0 {
			t.Errorf("unread after marking all = %d", n)
		}
		must(t, m.Delete(ctx, ann))
		if left, _ := m.Notifications(ctx, ann, false); len(left) != 0 {
			t.Errorf("%d left after delete", len(left))
		}
		if n, _ := m.UnreadCount(ctx, bob); n != 1 {
			t.Errorf("bob's inbox was touched: %d", n)
		}
	})
}
