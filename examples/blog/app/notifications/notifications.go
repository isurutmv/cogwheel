// Package notifications holds the notifications. `torque make:notification`
// creates new ones and lists them below.
package notifications

import "github.com/isurutmv/torque/notify"

// All lists the notification types, so queue workers can deliver queued ones.
func All() []notify.Notification {
	return []notify.Notification{
		&DailyReport{},
		// torque:notifications
	}
}
