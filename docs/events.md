# Events

Events let one part of the app announce that something happened, and other
parts react, without knowing about each other. Registering a user can announce
`UserRegistered`; sending the welcome email and notifying the sales team listen
for it.

## Events and listeners

An event is a plain struct. `cogwheel make:event UserRegistered` creates one in
`app/events`:

```go
type UserRegistered struct {
	UserID int64 `json:"user_id"`
}
```

A listener is a function, or a struct with a `Handle` method.
`cogwheel make:listener SendWelcomeEmail --event=UserRegistered` creates one in
`app/listeners` and registers it in `EventServiceProvider`:

```go
type SendWelcomeEmail struct{}

func (l *SendWelcomeEmail) Handle(ctx context.Context, e events.UserRegistered) error {
	user, err := models.Users.Find(ctx, e.UserID)
	if err != nil {
		return err
	}
	return mail.Send(ctx, mailables.Welcome(user))
}
```

```go
// EventServiceProvider.Boot
event.Listen((&listeners.SendWelcomeEmail{}).Handle)
event.Listen(func(ctx context.Context, e events.UserRegistered) error {
	slog.InfoContext(ctx, "user registered", "id", e.UserID)
	return nil
})
```

Announce the event:

```go
err := event.Dispatch(ctx, events.UserRegistered{UserID: user.ID})
```

Listeners run in the order they were registered, in the dispatching goroutine.
The first error stops the remaining listeners and is returned.

## Queued listeners

A listener that's slow, or calls other services, can run on a
[queue](queues.md) worker instead: `cogwheel make:listener SendWelcomeEmail
--event=UserRegistered --queued`, registered with `ListenQueued`:

```go
event.ListenQueued[events.UserRegistered](&listeners.SendWelcomeEmail{})
```

`Dispatch` then queues it and returns; the event and the listener's exported
fields are stored as JSON. A queued listener can set `Tries`, `Backoff`,
`Timeout`, `Queue` and `Failed` like a job:

```go
func (l *SendWelcomeEmail) Queue() string { return "emails" }
func (l *SendWelcomeEmail) Tries() int    { return 3 }
```

Register queued listeners at startup in every process, web and worker:
`EventServiceProvider` does.

## Separate buses

The package functions use a default bus. `event.New(queueManager)` makes
another; `event.On(bus, fn)`, `event.OnQueued(bus, listener)` and
`bus.Dispatch(ctx, e)` work on it.
