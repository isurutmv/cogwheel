# Notifications

Notifications tell people that something happened, over one or more channels:
an email, an entry in an in-app inbox, a Slack message.

```go
err := notify.Send(ctx, user, &notifications.InvoicePaid{InvoiceID: inv.ID})
```

## Writing notifications

`cogwheel make:notification InvoicePaid` creates one in `app/notifications` and
registers it in `app/notifications/notifications.go`:

```go
type InvoicePaid struct {
	InvoiceID int64  `json:"invoice_id"`
	Amount    string `json:"amount"`
}

func (n *InvoicePaid) Via(to notify.Notifiable) []string { return []string{"mail", "database"} }

func (n *InvoicePaid) ToMail(ctx context.Context, to notify.Notifiable) (*mail.Message, error) {
	return &mail.Message{
		Subject: "Invoice paid",
		View:    "emails/notification",
		Data: map[string]any{
			"title":  "Thanks for your payment",
			"lines":  []string{"We received " + n.Amount + "."},
			"action": map[string]string{"text": "View invoice", "url": "https://acme.test/invoices/7"},
		},
	}, nil
}

func (n *InvoicePaid) ToDatabase(ctx context.Context, to notify.Notifiable) (map[string]any, error) {
	return map[string]any{"invoice_id": n.InvoiceID, "amount": n.Amount}, nil
}
```

`emails/notification` is a generic template in new projects: a title, lines of
text and an optional button.

## Notifiables

Whoever receives notifications implements `RouteNotificationFor`. The user
model in new projects does:

```go
func (u *User) RouteNotificationFor(channel string) any {
	switch channel {
	case "mail":
		return mail.Addr(u.Email, u.Name)
	case "database":
		return notify.DatabaseRoute{Type: "users", ID: strconv.FormatInt(u.ID, 10)}
	}
	return nil // no route: the channel is skipped
}
```

For someone who isn't a user, pass routes directly:

```go
notify.Send(ctx, notify.Route("slack", os.Getenv("SLACK_OPS_WEBHOOK")), &notifications.DeployFinished{})
notify.SendAll(ctx, admins, n) // a slice of notifiables
```

## Channels

| Channel | Method | Route |
|---|---|---|
| `mail` | `ToMail` returning a `*mail.Message`; `To` defaults to the route | an address (`mail.Address` or a string) |
| `database` | `ToDatabase` returning data stored as JSON | `notify.DatabaseRoute{Type, ID}` |
| `slack` | `ToSlack` returning a `*notify.SlackMessage` (text, Block Kit blocks) | an incoming webhook URL |

Add your own with `notify.Default().Extend("sms", notify.ChannelFunc(...))`.

## Queued notifications

A notification with `ShouldQueue() bool` returning true is delivered by a
[queue](queues.md) worker, one job per channel, with 3 tries. The worker gets the
notifiable's routes rather than the notifiable itself, so keep everything the
message needs in the notification's fields. `notify.SendNow` delivers at once
regardless.

## The in-app inbox

Database notifications are stored in the `notifications` table (new projects
create it; `cogwheel make:notifications-table` for older ones):

```go
m := notify.Default()
items, err := m.Notifications(ctx, user, false) // newest first; true: unread only
n, err := m.UnreadCount(ctx, user)
err = m.MarkAsRead(ctx, user, items[0].ID)      // no IDs: all of them
err = m.Delete(ctx, user)
```

Each `notify.Record` has `ID`, `Type` (the notification's name), `Data`,
`ReadAt` and `CreatedAt`.
