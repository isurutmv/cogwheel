package events

// UserRegistered is announced when someone creates an account. The queued
// SendWelcomeEmail listener reacts to it.
type UserRegistered struct {
	UserID int64 `json:"user_id"`
}
