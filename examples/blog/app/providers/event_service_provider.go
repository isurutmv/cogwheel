package providers

import (
	"github.com/isurutmv/cogwheel/event"
	"github.com/isurutmv/cogwheel/examples/blog/app/events"
	"github.com/isurutmv/cogwheel/examples/blog/app/listeners"
	"github.com/isurutmv/cogwheel/foundation"
)

// EventServiceProvider registers event listeners. `cogwheel make:listener`
// adds them here:
//
//	event.Listen((&listeners.LogLogin{}).Handle)                                 // runs at once
//	event.ListenQueued[events.UserRegistered](&listeners.SendWelcomeEmail{}) // runs on a worker
type EventServiceProvider struct{}

// Register starts a fresh event bus, so booting the app again (as tests do)
// doesn't register listeners twice.
func (p *EventServiceProvider) Register(app *foundation.Application) error {
	event.Use(nil)
	return nil
}

// Boot registers the listeners. It runs in every process (web and worker), as
// queued listeners need.
func (p *EventServiceProvider) Boot(app *foundation.Application) error {
	event.ListenQueued[events.UserRegistered](&listeners.SendWelcomeEmail{})
	// cogwheel:listeners
	return nil
}
