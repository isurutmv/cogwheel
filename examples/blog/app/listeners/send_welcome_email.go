package listeners

import (
	"context"

	"github.com/isurutmv/cogwheel/mail"

	"github.com/isurutmv/cogwheel/examples/blog/app/events"
	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// SendWelcomeEmail welcomes new users. It runs on a queue worker, so
// registering doesn't wait for the mail server.
type SendWelcomeEmail struct{}

// Handle sends the email.
func (l *SendWelcomeEmail) Handle(ctx context.Context, e events.UserRegistered) error {
	user, err := models.Users.Find(ctx, e.UserID)
	if err != nil {
		return err
	}
	return mail.Send(ctx, &mail.Message{
		To:      []mail.Address{mail.Addr(user.Email, user.Name)},
		Subject: "Welcome to the blog, " + user.Name,
		View:    "emails/welcome",
		Data:    map[string]any{"user": user},
	})
}

// Tries retries a failed send twice more.
func (l *SendWelcomeEmail) Tries() int { return 3 }
