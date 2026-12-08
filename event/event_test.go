package event_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/event"
	"github.com/isurutmv/cogwheel/queue"
)

type UserRegistered struct {
	UserID int64  `json:"user_id"`
	Email  string `json:"email"`
}

type OrderShipped struct{ OrderID int64 }

var log = struct {
	sync.Mutex
	lines []string
}{}

func note(s string) { log.Lock(); log.lines = append(log.lines, s); log.Unlock() }
func notes() []string {
	log.Lock()
	defer log.Unlock()
	return slices.Clone(log.lines)
}

type SendWelcome struct {
	Greeting string `json:"greeting"` // configuration, stored with the job
}

func (l *SendWelcome) Handle(ctx context.Context, e UserRegistered) error {
	info, _ := queue.Current(ctx)
	note(l.Greeting + " " + e.Email + " on " + info.Queue)
	return nil
}
func (l *SendWelcome) Queue() string { return "emails" }
func (l *SendWelcome) Tries() int    { return 2 }

type Flaky struct{}

var flakyRuns int

func (Flaky) Handle(context.Context, UserRegistered) error {
	log.Lock()
	flakyRuns++
	n := flakyRuns
	log.Unlock()
	if n == 1 {
		return errors.New("first try fails")
	}
	note("flaky ok")
	return nil
}
func (Flaky) Tries() int { return 2 }

func TestSyncListeners(t *testing.T) {
	b := event.New(nil)
	log.lines = nil
	event.On(b, func(ctx context.Context, e UserRegistered) error { note("first " + e.Email); return nil })
	event.On(b, func(ctx context.Context, e UserRegistered) error { note("second"); return nil })
	event.On(b, func(ctx context.Context, e OrderShipped) error { note("shipped"); return nil })

	if err := b.Dispatch(context.Background(), UserRegistered{UserID: 1, Email: "ann@example.com"}); err != nil {
		t.Fatal(err)
	}
	if got := notes(); strings.Join(got, ",") != "first ann@example.com,second" {
		t.Errorf("listeners ran %v", got)
	}
	if err := b.Dispatch(context.Background(), struct{ X int }{1}); err != nil {
		t.Error("events without listeners are fine")
	}
	if !b.HasListeners(OrderShipped{}) || b.HasListeners(struct{}{}) {
		t.Error("HasListeners")
	}

	// An error stops the remaining listeners.
	log.lines = nil
	b2 := event.New(nil)
	boom := errors.New("boom")
	event.On(b2, func(context.Context, OrderShipped) error { return boom })
	event.On(b2, func(context.Context, OrderShipped) error { note("never"); return nil })
	if err := b2.Dispatch(context.Background(), OrderShipped{}); !errors.Is(err, boom) || len(notes()) != 0 {
		t.Errorf("err = %v, ran %v", err, notes())
	}
	event.Forget[OrderShipped](b2)
	if b2.HasListeners(OrderShipped{}) {
		t.Error("Forget")
	}
}

func TestQueuedListeners(t *testing.T) {
	log.lines = nil
	q := queue.NewManager(queue.Config{Default: "mem", Connections: map[string]queue.ConnectionConfig{"mem": {Driver: "memory"}}},
		queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	b := event.New(q)
	event.OnQueued[UserRegistered](b, &SendWelcome{Greeting: "Old greeting"})
	event.OnQueued[UserRegistered](b, &SendWelcome{Greeting: "Welcome,"}) // replaces the first
	event.OnQueued[UserRegistered](b, Flaky{})
	event.On(b, func(context.Context, UserRegistered) error { note("sync"); return nil })

	ctx := context.Background()
	if err := b.Dispatch(ctx, UserRegistered{UserID: 7, Email: "bob@example.com"}); err != nil {
		t.Fatal(err)
	}
	if got := notes(); strings.Join(got, ",") != "sync" {
		t.Errorf("queued listeners must not run at dispatch: %v", got)
	}
	work := func() {
		ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		_ = q.Work(ctx, queue.WorkerOptions{Queues: []string{"emails", "default"}, Sleep: 10 * time.Millisecond})
	}
	work()
	got := notes()
	if !slices.Contains(got, "Welcome, bob@example.com on emails") || !slices.Contains(got, "flaky ok") || len(got) != 3 {
		t.Errorf("queued listeners ran %v", got)
	}
	if failed, _ := q.Failed().All(ctx); len(failed) != 0 {
		t.Errorf("failed: %+v", failed)
	}

	// A listener unknown to the worker fails for good.
	_ = q.Dispatch(ctx, &event.CallQueuedListener{Listener: "nope@nope", Event: []byte("{}")})
	work()
	if failed, _ := q.Failed().All(ctx); len(failed) != 1 || !strings.Contains(failed[0].Exception, "unknown queued listener") {
		t.Errorf("failed = %+v", failed)
	}
}

func TestDefaultBus(t *testing.T) {
	event.Use(nil)
	t.Cleanup(func() { event.Use(nil) })
	log.lines = nil
	event.Listen(func(ctx context.Context, e OrderShipped) error { note("default"); return nil })
	q := queue.NewManager(queue.Config{}) // sync: queued listeners run at once
	queue.Use(q)
	t.Cleanup(func() { queue.Use(nil) })
	event.ListenQueued[OrderShipped](&shipNote{})
	if err := event.Dispatch(context.Background(), OrderShipped{OrderID: 3}); err != nil {
		t.Fatal(err)
	}
	if got := notes(); strings.Join(got, ",") != "default,shipped 3" {
		t.Errorf("default bus ran %v", got)
	}
}

type shipNote struct{}

func (*shipNote) Handle(_ context.Context, e OrderShipped) error {
	note("shipped " + string(rune('0'+e.OrderID)))
	return nil
}
