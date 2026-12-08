// Package queue runs work in the background: sending email, processing
// uploads, calling slow APIs. A job is a struct with a Handle method; its
// exported fields are stored as JSON and the same binary's `queue:work`
// command runs it.
//
//	type SendWelcomeEmail struct {
//		UserID int64 `json:"user_id"`
//	}
//
//	func (j *SendWelcomeEmail) Handle(ctx context.Context) error { ... }
//
//	queue.Register(&SendWelcomeEmail{})                    // at startup
//	err := queue.Dispatch(ctx, &SendWelcomeEmail{UserID: 1}) // anywhere
//
// Drivers: sync (runs at once), memory (tests), database and redis.
package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/clock"
)

// Job is a unit of queued work. Its exported fields are encoded as JSON when
// dispatched, so keep them to IDs and plain values, and load models in Handle.
type Job interface {
	Handle(ctx context.Context) error
}

// Optional methods a job can have.
type (
	// HasTries sets how many times the job may run before it fails for good
	// (default: the worker's --tries, 1).
	HasTries interface{ Tries() int }
	// HasBackoff sets the delays before each retry; the last one repeats.
	HasBackoff interface{ Backoff() []time.Duration }
	// HasTimeout sets how long one run may take (default: the worker's
	// --timeout). Handle must return when its context is done.
	HasTimeout interface{ Timeout() time.Duration }
	// HasFailed is called once the job has failed for good.
	HasFailed interface {
		Failed(ctx context.Context, err error)
	}
	// HasQueue names the queue the job goes to when Dispatch doesn't say.
	HasQueue interface{ Queue() string }
	// Named overrides the name stored in payloads (default: the Go type, such
	// as "jobs.SendWelcomeEmail"). Use it to rename a type without breaking
	// queued jobs.
	Named interface{ JobName() string }
)

// ---- results --------------------------------------------------------------------------

type failNow struct{ err error }

func (f failNow) Error() string { return f.err.Error() }
func (f failNow) Unwrap() error { return f.err }

// Fail makes Handle fail for good, with no retries.
func Fail(err error) error { return failNow{err} }

type releaseAfter struct{ delay time.Duration }

func (r releaseAfter) Error() string { return fmt.Sprintf("released for %s", r.delay) }

// Release puts the job back on the queue to run again after delay (it counts as
// an attempt). Return it from Handle, for example when an API is rate limited.
func Release(delay time.Duration) error { return releaseAfter{delay} }

// ---- registry -----------------------------------------------------------------------------

var registry = struct {
	sync.RWMutex
	types map[string]reflect.Type
}{types: map[string]reflect.Type{}}

// Register makes job types known to workers. Call it at startup with a value
// of each type (new projects list them in app/jobs/jobs.go).
func Register(jobs ...Job) {
	registry.Lock()
	defer registry.Unlock()
	for _, j := range jobs {
		name, t := NameOf(j), elemType(j)
		if prev, ok := registry.types[name]; ok && prev != t {
			panic(fmt.Sprintf("queue: %s and %s are both registered as %q", prev, t, name))
		}
		registry.types[name] = t
	}
}

func elemType(j any) reflect.Type {
	t := reflect.TypeOf(j)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// NameOf returns the name a job is stored under.
func NameOf(j Job) string {
	if n, ok := j.(Named); ok {
		return n.JobName()
	}
	return elemType(j).String()
}

func newJob(name string, data []byte) (Job, error) {
	registry.RLock()
	t, ok := registry.types[name]
	registry.RUnlock()
	if !ok {
		return nil, fmt.Errorf("queue: unknown job %q; register it with queue.Register", name)
	}
	v := reflect.New(t)
	if len(data) > 0 {
		if err := json.Unmarshal(data, v.Interface()); err != nil {
			return nil, fmt.Errorf("queue: decoding %s: %w", name, err)
		}
	}
	j, ok := v.Interface().(Job)
	if !ok {
		return nil, fmt.Errorf("queue: %s has no Handle(context.Context) error method", name)
	}
	return j, nil
}

// ---- payloads --------------------------------------------------------------------------

// Payload is what drivers store. Attempts must stay the first field: the redis
// driver increments it in place.
type Payload struct {
	Attempts   int             `json:"attempts"`
	UUID       string          `json:"uuid"`
	Job        string          `json:"job"`
	Data       json.RawMessage `json:"data"`
	Tries      int             `json:"tries,omitempty"`
	Backoff    []int64         `json:"backoff,omitempty"` // milliseconds
	Timeout    int64           `json:"timeout,omitempty"` // milliseconds
	Chain      []Link          `json:"chain,omitempty"`
	Batch      string          `json:"batch,omitempty"`
	Connection string          `json:"connection,omitempty"`
	Queue      string          `json:"queue,omitempty"`
	PushedAt   int64           `json:"pushed_at"`
	// Meta carries context from the code that dispatched the job, such as the
	// trace it belongs to (see Manager.OnPush).
	Meta map[string]string `json:"meta,omitempty"`
}

// Link is a job waiting in a chain or a batch callback.
type Link struct {
	Job        string          `json:"job"`
	Data       json.RawMessage `json:"data"`
	Connection string          `json:"connection,omitempty"`
	Queue      string          `json:"queue,omitempty"`
}

func linkOf(j Job) (Link, error) {
	data, err := json.Marshal(j)
	if err != nil {
		return Link{}, fmt.Errorf("queue: encoding %s: %w", NameOf(j), err)
	}
	return Link{Job: NameOf(j), Data: data}, nil
}

func newUUID() string {
	var u [16]byte
	_, _ = rand.Read(u[:])
	u[6] = (u[6] & 0x0f) | 0x40
	u[8] = (u[8] & 0x3f) | 0x80
	h := hex.EncodeToString(u[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func payloadOf(j Job) (*Payload, error) {
	l, err := linkOf(j)
	if err != nil {
		return nil, err
	}
	p := &Payload{UUID: newUUID(), Job: l.Job, Data: l.Data, PushedAt: clock.Now().UnixMilli()}
	if t, ok := j.(HasTries); ok {
		p.Tries = t.Tries()
	}
	if b, ok := j.(HasBackoff); ok {
		for _, d := range b.Backoff() {
			p.Backoff = append(p.Backoff, d.Milliseconds())
		}
	}
	if t, ok := j.(HasTimeout); ok {
		p.Timeout = t.Timeout().Milliseconds()
	}
	if q, ok := j.(HasQueue); ok {
		p.Queue = q.Queue()
	}
	return p, nil
}

// ---- dispatch options -------------------------------------------------------------------

type dispatch struct {
	connection string
	queue      string
	delay      time.Duration
}

// Option changes where and when a job runs.
type Option func(*dispatch)

// OnQueue sends the job to a named queue.
func OnQueue(name string) Option { return func(d *dispatch) { d.queue = name } }

// OnConnection uses a named connection instead of the default.
func OnConnection(name string) Option { return func(d *dispatch) { d.connection = name } }

// Delay runs the job no sooner than d from now.
func Delay(d time.Duration) Option { return func(o *dispatch) { o.delay = d } }

// At runs the job no sooner than t.
func At(t time.Time) Option { return func(o *dispatch) { o.delay = clock.Until(t) } }

// ---- the running job ------------------------------------------------------------------------

type ctxKey struct{}

// Info describes the job being handled.
type Info struct {
	UUID       string
	Name       string
	Connection string
	Queue      string
	Attempts   int    // this run is attempt number Attempts (1 for the first)
	BatchID    string // "" outside batches
	// Meta is what Manager.OnPush hooks stored when the job was dispatched.
	Meta map[string]string
}

// Current returns the running job's details; ok is false outside a job.
func Current(ctx context.Context) (Info, bool) {
	i, ok := ctx.Value(ctxKey{}).(Info)
	return i, ok
}

// ---- errors ---------------------------------------------------------------------------------

// ErrNoBatches is returned when batches are used without a batch store.
var ErrNoBatches = errors.New("queue: batches need a batch store (a database connection)")
