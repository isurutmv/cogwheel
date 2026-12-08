// Package notifications holds the notifications. `cogwheel make:notification`
// creates new ones and lists them below.
package notifications

import "github.com/isurutmv/cogwheel/notify"

// All lists the notification types, so queue workers can deliver queued ones.
func All() []notify.Notification {
	return []notify.Notification{
		&DailyReport{},
		// cogwheel:notifications
	}
}
