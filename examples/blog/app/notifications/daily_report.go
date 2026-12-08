package notifications

import (
	"context"
	"fmt"

	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/notify"
)

// DailyReport sums up the last day: new users, posts and comments. The
// scheduler sends it every morning through `blog:report`.
type DailyReport struct {
	Date     string `json:"date"`
	Users    int64  `json:"users"`
	Posts    int64  `json:"posts"`
	Comments int64  `json:"comments"`
	TopPost  string `json:"top_post"` // the newest post with new comments
}

// Via sends the report by email.
func (n *DailyReport) Via(notify.Notifiable) []string { return []string{"mail"} }

// ToMail builds the email.
func (n *DailyReport) ToMail(context.Context, notify.Notifiable) (*mail.Message, error) {
	lines := []string{
		fmt.Sprintf("New users: %d", n.Users),
		fmt.Sprintf("New posts: %d", n.Posts),
		fmt.Sprintf("New comments: %d", n.Comments),
	}
	if n.TopPost != "" {
		lines = append(lines, "Newest post with new comments: "+n.TopPost)
	}
	return &mail.Message{
		Subject: "Blog report for " + n.Date,
		View:    "emails/notification",
		Data:    map[string]any{"title": "Blog report for " + n.Date, "lines": lines},
		Tags:    []string{"daily-report"},
	}, nil
}
