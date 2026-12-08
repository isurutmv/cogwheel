// Package event decouples code that announces something from code that reacts
// to it. Events are plain structs; listeners are functions or structs, run in
// the dispatching goroutine or on a queue worker.
//
//	type UserRegistered struct{ UserID int64 }
//
//	event.Listen(func(ctx context.Context, e events.UserRegistered) error {
//		return audit.Log(ctx, "registered", e.UserID)
//	})
//	event.ListenQueued[events.UserRegistered](&listeners.SendWelcomeEmail{})
//
//	err := event.Dispatch(ctx, events.UserRegistered{UserID: user.ID})
package event

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/queue"
)

// Listener is a struct that handles events of type E. Queued listeners are
// stored as JSON with the event, like jobs, and can have the same optional
// methods: Tries, Backoff, Timeout, Queue and Failed.
type Listener[E any] interface {
	Handle(ctx context.Context, e E) error
}

type entry struct {
	name   string // for queued listeners: the registry name
	sync   func(ctx context.Context, e any) error
	queued func(ctx context.Context, e any) error
}

// Bus holds listeners. Most apps use the package functions, which act on the
// default bus.
type Bus struct {
	mu        sync.RWMutex
	listeners map[reflect.Type][]entry
	queue     *queue.Manager
	intercept func(ctx context.Context, e any) bool
}

// Intercept hands every dispatched event to fn first; when fn returns true the
// event's listeners don't run. An event fake in tests records events this way.
// Intercept(nil) restores normal dispatching.
func (b *Bus) Intercept(fn func(ctx context.Context, e any) bool) {
	b.mu.Lock()
	b.intercept = fn
	b.mu.Unlock()
}

// queuedListeners maps queued listener names to the code that runs them, for
// every bus, so workers find them whichever bus queued them.
var queuedListeners = struct {
	sync.RWMutex
	m map[string]func(ctx context.Context, listener, event json.RawMessage) error
}{m: map[string]func(context.Context, json.RawMessage, json.RawMessage) error{}}

// New returns an empty bus that queues listeners on q (nil: the queue
// package's default manager).
func New(q *queue.Manager) *Bus {
	return &Bus{listeners: map[reflect.Type][]entry{}, queue: q}
}

func (b *Bus) queueManager() *queue.Manager {
	if b.queue != nil {
		return b.queue
	}
	return queue.Default()
}

// On registers a function listener for events of type E on b.
func On[E any](b *Bus, fn func(ctx context.Context, e E) error) {
	t := reflect.TypeFor[E]()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.listeners[t] = append(b.listeners[t], entry{sync: func(ctx context.Context, e any) error { return fn(ctx, e.(E)) }})
}

// OnQueued registers a listener struct whose Handle runs on a queue worker.
// Register it in every process (web and worker) at startup.
func OnQueued[E any](b *Bus, l Listener[E]) {
	lt := reflect.TypeOf(l)
	for lt.Kind() == reflect.Pointer {
		lt = lt.Elem()
	}
	name := lt.String() + "@" + reflect.TypeFor[E]().String()
	queuedListeners.Lock()
	queuedListeners.m[name] = func(ctx context.Context, rawListener, rawEvent json.RawMessage) error {
		var e E
		if err := json.Unmarshal(rawEvent, &e); err != nil {
			return queue.Fail(fmt.Errorf("event: decoding %T: %w", e, err))
		}
		lv := reflect.New(lt)
		if len(rawListener) > 0 {
			if err := json.Unmarshal(rawListener, lv.Interface()); err != nil {
				return queue.Fail(fmt.Errorf("event: decoding %s: %w", lt, err))
			}
		}
		h, ok := lv.Interface().(Listener[E])
		if !ok {
			return queue.Fail(fmt.Errorf("event: %s doesn't handle %T", lt, e))
		}
		return h.Handle(ctx, e)
	}
	queuedListeners.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	t := reflect.TypeFor[E]()
	// Registering the same queued listener again (an app booted twice in one
	// process) replaces it rather than queueing it twice.
	list := b.listeners[t][:0:0]
	for _, en := range b.listeners[t] {
		if en.name != name {
			list = append(list, en)
		}
	}
	b.listeners[t] = append(list, entry{name: name, queued: func(ctx context.Context, e any) error {
		rawEvent, err := json.Marshal(e)
		if err != nil {
			return fmt.Errorf("event: encoding %T: %w", e, err)
		}
		rawListener, err := json.Marshal(l)
		if err != nil {
			return fmt.Errorf("event: encoding %T: %w", l, err)
		}
		job := &CallQueuedListener{Listener: name, ListenerData: rawListener, Event: rawEvent}
		if t, ok := any(l).(queue.HasTries); ok {
			job.MaxTries = t.Tries()
		}
		if bo, ok := any(l).(queue.HasBackoff); ok {
			for _, d := range bo.Backoff() {
				job.BackoffMS = append(job.BackoffMS, d.Milliseconds())
			}
		}
		if t, ok := any(l).(queue.HasTimeout); ok {
			job.TimeoutMS = t.Timeout().Milliseconds()
		}
		if q, ok := any(l).(queue.HasQueue); ok {
			job.QueueName = q.Queue()
		}
		return b.queueManager().Dispatch(ctx, job)
	}})
}

// Dispatch announces an event: function listeners run now, in order, and
// queued listeners are queued. The first error stops the remaining listeners
// and is returned.
func (b *Bus) Dispatch(ctx context.Context, e any) error {
	b.mu.RLock()
	list := b.listeners[reflect.TypeOf(e)]
	intercept := b.intercept
	b.mu.RUnlock()
	if intercept != nil && intercept(ctx, e) {
		return nil
	}
	for _, l := range list {
		var err error
		if l.sync != nil {
			err = l.sync(ctx, e)
		} else {
			err = l.queued(ctx, e)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// HasListeners reports whether events of e's type have listeners.
func (b *Bus) HasListeners(e any) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.listeners[reflect.TypeOf(e)]) > 0
}

// Forget removes every listener of events of type E.
func Forget[E any](b *Bus) {
	b.mu.Lock()
	delete(b.listeners, reflect.TypeFor[E]())
	b.mu.Unlock()
}

// ---- the queued listener job ----------------------------------------------------------------

// CallQueuedListener is the queue job that runs a queued listener.
type CallQueuedListener struct {
	Listener     string          `json:"listener"`
	ListenerData json.RawMessage `json:"listener_data"`
	Event        json.RawMessage `json:"event"`
	MaxTries     int             `json:"tries,omitempty"`
	BackoffMS    []int64         `json:"backoff,omitempty"`
	TimeoutMS    int64           `json:"timeout,omitempty"`
	QueueName    string          `json:"queue,omitempty"`
}

// JobName implements queue.Named.
func (*CallQueuedListener) JobName() string { return "event.CallQueuedListener" }

// Handle implements queue.Job.
func (j *CallQueuedListener) Handle(ctx context.Context) error {
	queuedListeners.RLock()
	fn := queuedListeners.m[j.Listener]
	queuedListeners.RUnlock()
	if fn == nil {
		return queue.Fail(fmt.Errorf("event: unknown queued listener %q; register it with event.ListenQueued in every process", j.Listener))
	}
	return fn(ctx, j.ListenerData, j.Event)
}

// Tries implements queue.HasTries.
func (j *CallQueuedListener) Tries() int { return j.MaxTries }

// Backoff implements queue.HasBackoff.
func (j *CallQueuedListener) Backoff() []time.Duration {
	out := make([]time.Duration, len(j.BackoffMS))
	for i, ms := range j.BackoffMS {
		out[i] = time.Duration(ms) * time.Millisecond
	}
	return out
}

// Timeout implements queue.HasTimeout.
func (j *CallQueuedListener) Timeout() time.Duration {
	return time.Duration(j.TimeoutMS) * time.Millisecond
}

// Queue implements queue.HasQueue.
func (j *CallQueuedListener) Queue() string { return j.QueueName }

func init() { queue.Register(&CallQueuedListener{}) }

// ---- the default bus -----------------------------------------------------------------------------

var (
	defMu sync.RWMutex
	def   = New(nil)
)

// Default returns the default bus.
func Default() *Bus {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Use replaces the default bus.
func Use(b *Bus) {
	if b == nil {
		b = New(nil)
	}
	defMu.Lock()
	def = b
	defMu.Unlock()
}

// Listen registers a function listener on the default bus.
func Listen[E any](fn func(ctx context.Context, e E) error) { On(Default(), fn) }

// ListenQueued registers a queued listener on the default bus.
func ListenQueued[E any](l Listener[E]) { OnQueued(Default(), l) }

// Dispatch announces an event on the default bus.
func Dispatch(ctx context.Context, e any) error { return Default().Dispatch(ctx, e) }
