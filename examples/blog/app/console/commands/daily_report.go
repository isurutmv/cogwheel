package commands

import (
	"time"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/notify"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
	"github.com/isurutmv/cogwheel/examples/blog/app/notifications"
)

// DailyReport emails the last day's numbers to REPORT_EMAIL: ./app blog:report.
// routes/console.go schedules it every morning.
type DailyReport struct{}

// Signature declares the command.
func (cmd *DailyReport) Signature() string {
	return `blog:report
		{--to= : Who gets the report (default: REPORT_EMAIL)}`
}

// Description is shown in `./app list`.
func (cmd *DailyReport) Description() string { return "Email the last day's users, posts and comments" }

// Handle counts and sends.
func (cmd *DailyReport) Handle(c *console.Context) error {
	ctx := c.Context()
	since := time.Now().Add(-24 * time.Hour)
	users, err := models.Users.Where(models.Users.CreatedAt.Gte(since)).Count(ctx)
	if err != nil {
		return err
	}
	posts, err := models.Posts.Where(models.Posts.CreatedAt.Gte(since)).Count(ctx)
	if err != nil {
		return err
	}
	comments, err := models.Comments.Where(models.Comments.CreatedAt.Gte(since)).Count(ctx)
	if err != nil {
		return err
	}
	report := &notifications.DailyReport{Date: since.Format("January 2, 2006"), Users: users, Posts: posts, Comments: comments}
	// The newest post that got comments in the last day.
	recent, err := models.Posts.Query().Where(models.Posts.Comments.Has(models.Comments.CreatedAt.Gte(since))).
		OrderBy(models.Posts.CreatedAt.Desc()).First(ctx)
	if err == nil {
		report.TopPost = recent.Title
	}

	to := c.Option("to")
	if to == "" {
		to = env.String("REPORT_EMAIL", "admin@example.com")
	}
	if err := notify.SendNow(ctx, notify.Route("mail", to), report); err != nil {
		return err
	}
	c.Success("Report sent to %s: %d users, %d posts, %d comments.", to, users, posts, comments)
	return nil
}
