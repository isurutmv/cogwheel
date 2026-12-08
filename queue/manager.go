package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/redis"
)

// ConnectionConfig configures one named connection.
type ConnectionConfig struct {
	// Driver is "sync", "memory", "database" or "redis".
	Driver string
	// Queue is the queue jobs go to when Dispatch doesn't name one (default
	// "default").
	Queue string
	// RetryAfter is how long a reserved job may run before another worker takes
	// it, presuming its worker died (default 90s). Keep job timeouts shorter.
	RetryAfter time.Duration
	// Table is the database driver's table (default "jobs"); Connection names
	// the database or Redis connection ("" for the default).
	Table      string
	Connection string
}

// Config lists the connections and where failed jobs and batches go.
type Config struct {
	Default     string
	Connections map[string]ConnectionConfig
	// FailedTable and BatchTable are used when a database is available
	// (defaults "failed_jobs" and "job_batches"); otherwise both are kept in
	// memory.
	FailedTable string
	BatchTable  string
	// Prefix is prepended to Redis keys.
	Prefix string
}

// Manager dispatches jobs to connections and runs workers.
type Manager struct {
	cfg     Config
	db      func(name string) (*database.DB, error)
	redis   func(name string) (*redis.Client, error)
	logger  *slog.Logger
	failed  FailedStore
	batches BatchStore

	mu        sync.Mutex
	drivers   map[string]Driver
	intercept func(ctx context.Context, p Pushed) error
	onJob     []func(ctx context.Context, e JobEvent)
	onPush    []func(ctx context.Context, p *Payload)
	onStart   []func(ctx context.Context, info Info) context.Context
	paused    func() bool
}

// PauseWhen stops workers from taking jobs while fn reports true, such as
// while the app is in maintenance mode. Workers with WorkerOptions.Force
// don't pause.
func (m *Manager) PauseWhen(fn func() bool) {
	m.mu.Lock()
	m.paused = fn
	m.mu.Unlock()
}

func (m *Manager) isPaused() bool {
	m.mu.Lock()
	fn := m.paused
	m.mu.Unlock()
	return fn != nil && fn()
}

// OnJobStart calls fn before every job runs; the context it returns is the
// job's (tracing starts the job's span this way, so its queries nest in it).
func (m *Manager) OnJobStart(fn func(ctx context.Context, info Info) context.Context) {
	m.mu.Lock()
	m.onStart = append(m.onStart, fn)
	m.mu.Unlock()
}

// OnPush calls fn with every job's payload as it is dispatched, with the
// dispatching code's context, so it can add Meta (tracing records the trace
// the job belongs to this way).
func (m *Manager) OnPush(fn func(ctx context.Context, p *Payload)) {
	m.mu.Lock()
	m.onPush = append(m.onPush, fn)
	m.mu.Unlock()
}

// JobEvent describes a job that ran (on a worker or a sync connection).
type JobEvent struct {
	Name       string
	UUID       string
	Connection string
	Queue      string
	Attempts   int
	Duration   time.Duration
	Err        error // nil when it succeeded
}

// OnJob calls fn after every job runs, with the job's context (queue.Current
// tells which job it was).
func (m *Manager) OnJob(fn func(ctx context.Context, e JobEvent)) {
	m.mu.Lock()
	m.onJob = append(m.onJob, fn)
	m.mu.Unlock()
}

// Pushed is a job handed to an interceptor instead of its connection.
type Pushed struct {
	Job        Job
	Name       string // the registered job name
	Connection string
	Queue      string
	Delay      time.Duration
	Payload    *Payload
}

// Intercept hands every pushed job to fn instead of its connection (sync
// connections included), until Intercept(nil). A queue fake in tests records
// jobs this way.
func (m *Manager) Intercept(fn func(ctx context.Context, p Pushed) error) {
	m.mu.Lock()
	m.intercept = fn
	m.mu.Unlock()
}

// ManagerOption configures a Manager.
type ManagerOption func(*Manager)

// WithDatabase supplies connections for the database driver, failed jobs and
// batches.
func WithDatabase(fn func(name string) (*database.DB, error)) ManagerOption {
	return func(m *Manager) { m.db = fn }
}

// WithRedis supplies connections for the redis driver.
func WithRedis(fn func(name string) (*redis.Client, error)) ManagerOption {
	return func(m *Manager) { m.redis = fn }
}

// WithLogger sets the logger workers report to (default: slog.Default() at
// the time of logging).
func WithLogger(l *slog.Logger) ManagerOption { return func(m *Manager) { m.logger = l } }

// WithFailedStore replaces where failed jobs are recorded.
func WithFailedStore(s FailedStore) ManagerOption { return func(m *Manager) { m.failed = s } }

// WithBatchStore replaces where batch progress is kept.
func WithBatchStore(s BatchStore) ManagerOption { return func(m *Manager) { m.batches = s } }

// NewManager returns a manager for cfg.
func NewManager(cfg Config, opts ...ManagerOption) *Manager {
	if cfg.Default == "" {
		cfg.Default = "sync"
	}
	if cfg.Connections == nil {
		cfg.Connections = map[string]ConnectionConfig{}
	}
	if _, ok := cfg.Connections["sync"]; !ok {
		cfg.Connections["sync"] = ConnectionConfig{Driver: "sync"}
	}
	m := &Manager{cfg: cfg, drivers: map[string]Driver{}}
	for _, o := range opts {
		o(m)
	}
	defaultDB := func() (*database.DB, error) { return m.db("") }
	if m.failed == nil {
		if m.db != nil {
			m.failed = NewDatabaseFailedStore(defaultDB, cfg.FailedTable)
		} else {
			m.failed = &MemoryFailedStore{}
		}
	}
	if m.batches == nil {
		if m.db != nil {
			m.batches = NewDatabaseBatchStore(defaultDB, cfg.BatchTable)
		} else {
			m.batches = &MemoryBatchStore{}
		}
	}
	return m
}

func (m *Manager) log() *slog.Logger {
	if m.logger != nil {
		return m.logger
	}
	return slog.Default()
}

// Failed returns the failed-job store.
func (m *Manager) Failed() FailedStore { return m.failed }

// Batches returns the batch store.
func (m *Manager) Batches() BatchStore { return m.batches }

// DefaultConnection returns the default connection's name.
func (m *Manager) DefaultConnection() string { return m.cfg.Default }

// config returns a connection's settings with defaults filled in.
func (m *Manager) config(name string) (string, ConnectionConfig, error) {
	if name == "" {
		name = m.cfg.Default
	}
	cc, ok := m.cfg.Connections[name]
	if !ok {
		return "", cc, fmt.Errorf("queue: no connection named %q", name)
	}
	if cc.Queue == "" {
		cc.Queue = "default"
	}
	if cc.RetryAfter <= 0 {
		cc.RetryAfter = 90 * time.Second
	}
	return name, cc, nil
}

// Driver returns a connection's driver (nil for sync connections).
func (m *Manager) Driver(name string) (Driver, error) {
	name, cc, err := m.config(name)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.drivers[name]; ok {
		return d, nil
	}
	var d Driver
	switch cc.Driver {
	case "sync":
		return nil, nil
	case "memory":
		d = NewMemoryDriver(cc.RetryAfter)
	case "database":
		if m.db == nil {
			return nil, fmt.Errorf("queue: connection %q uses the database driver; pass queue.WithDatabase", name)
		}
		conn := cc.Connection
		d = NewDatabaseDriver(func() (*database.DB, error) { return m.db(conn) }, cc.Table, cc.RetryAfter)
	case "redis":
		if m.redis == nil {
			return nil, fmt.Errorf("queue: connection %q uses the redis driver; pass queue.WithRedis", name)
		}
		conn := cc.Connection
		d = NewRedisDriver(func() (*redis.Client, error) { return m.redis(conn) }, m.cfg.Prefix, cc.RetryAfter)
	default:
		return nil, fmt.Errorf("queue: connection %q has unknown driver %q (use sync, memory, database or redis)", name, cc.Driver)
	}
	m.drivers[name] = d
	return d, nil
}

// ---- dispatching -------------------------------------------------------------------------

// Dispatch queues a job. On a sync connection it runs now and returns its error.
func (m *Manager) Dispatch(ctx context.Context, job Job, opts ...Option) error {
	p, err := payloadOf(job)
	if err != nil {
		return err
	}
	return m.push(ctx, p, opts...)
}

func (m *Manager) push(ctx context.Context, p *Payload, opts ...Option) error {
	o := dispatch{connection: p.Connection, queue: p.Queue}
	for _, fn := range opts {
		fn(&o)
	}
	name, cc, err := m.config(o.connection)
	if err != nil {
		return err
	}
	if o.queue == "" {
		o.queue = cc.Queue
	}
	p.Connection, p.Queue = name, o.queue
	m.mu.Lock()
	intercept, onPush := m.intercept, m.onPush
	m.mu.Unlock()
	for _, fn := range onPush {
		fn(ctx, p)
	}
	if intercept != nil {
		job, err := newJob(p.Job, p.Data)
		if err != nil {
			return err
		}
		return intercept(ctx, Pushed{Job: job, Name: p.Job, Connection: name, Queue: o.queue, Delay: max(o.delay, 0), Payload: p})
	}
	if cc.Driver == "sync" {
		return m.runSync(ctx, p)
	}
	d, err := m.Driver(name)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return d.Push(ctx, o.queue, raw, max(o.delay, 0))
}

func (m *Manager) pushLink(ctx context.Context, l Link, rest []Link) error {
	p := &Payload{UUID: newUUID(), Job: l.Job, Data: l.Data, Chain: rest,
		Connection: l.Connection, Queue: l.Queue, PushedAt: clock.Now().UnixMilli()}
	if job, err := newJob(l.Job, l.Data); err == nil {
		if fresh, err := payloadOf(job); err == nil {
			p.Tries, p.Backoff, p.Timeout = fresh.Tries, fresh.Backoff, fresh.Timeout
			if p.Queue == "" {
				p.Queue = fresh.Queue
			}
		}
	}
	return m.push(ctx, p)
}

// runSync runs a job in this goroutine: once, with no retries.
func (m *Manager) runSync(ctx context.Context, p *Payload) error {
	p.Attempts = 1
	res := m.run(ctx, p, WorkerOptions{Tries: 1})
	if res.err != nil {
		m.fail(ctx, p, res)
		return res.err
	}
	return m.succeeded(ctx, p)
}

// ---- chains ---------------------------------------------------------------------------------

// PendingChain is a sequence of jobs, each queued when the previous succeeds.
type PendingChain struct {
	m    *Manager
	jobs []Job
	opts []Option
}

// Chain prepares jobs to run one after another; a failure stops the chain.
func (m *Manager) Chain(jobs ...Job) *PendingChain { return &PendingChain{m: m, jobs: jobs} }

// OnQueue sends every job of the chain to a queue.
func (c *PendingChain) OnQueue(name string) *PendingChain {
	c.opts = append(c.opts, OnQueue(name))
	return c
}

// OnConnection uses a connection for every job of the chain.
func (c *PendingChain) OnConnection(name string) *PendingChain {
	c.opts = append(c.opts, OnConnection(name))
	return c
}

// Dispatch queues the first job; it carries the rest.
func (c *PendingChain) Dispatch(ctx context.Context) error {
	if len(c.jobs) == 0 {
		return nil
	}
	var o dispatch
	for _, fn := range c.opts {
		fn(&o)
	}
	var rest []Link
	for _, j := range c.jobs[1:] {
		l, err := linkOf(j)
		if err != nil {
			return err
		}
		l.Connection, l.Queue = o.connection, o.queue
		if l.Queue == "" {
			if q, ok := j.(HasQueue); ok {
				l.Queue = q.Queue()
			}
		}
		rest = append(rest, l)
	}
	p, err := payloadOf(c.jobs[0])
	if err != nil {
		return err
	}
	p.Chain = rest
	return c.m.push(ctx, p, c.opts...)
}

// ---- batches -----------------------------------------------------------------------------------

// PendingBatch is a group of jobs that run in parallel, tracked together.
type PendingBatch struct {
	m    *Manager
	name string
	jobs []Job
	opts []Option
	bo   BatchOpts
	err  error
}

// Batch prepares jobs to run as a batch. Callbacks are jobs too, since they
// run on a worker:
//
//	b, err := queue.Batch(jobs...).Then(&NotifyDone{}).Catch(&AlertOps{}).Dispatch(ctx)
func (m *Manager) Batch(jobs ...Job) *PendingBatch { return &PendingBatch{m: m, jobs: jobs} }

// Name names the batch.
func (b *PendingBatch) Name(name string) *PendingBatch { b.name = name; return b }

// OnQueue sends the batch's jobs (and callbacks) to a queue.
func (b *PendingBatch) OnQueue(name string) *PendingBatch {
	b.opts = append(b.opts, OnQueue(name))
	return b
}

// OnConnection uses a connection for the batch.
func (b *PendingBatch) OnConnection(name string) *PendingBatch {
	b.opts = append(b.opts, OnConnection(name))
	return b
}

func (b *PendingBatch) callback(j Job) *Link {
	l, err := linkOf(j)
	if err != nil && b.err == nil {
		b.err = err
	}
	return &l
}

// Then queues job once every job has succeeded.
func (b *PendingBatch) Then(job Job) *PendingBatch { b.bo.Then = b.callback(job); return b }

// Catch queues job when the first job fails for good.
func (b *PendingBatch) Catch(job Job) *PendingBatch { b.bo.Catch = b.callback(job); return b }

// Finally queues job once every job has run, whatever happened.
func (b *PendingBatch) Finally(job Job) *PendingBatch { b.bo.Finally = b.callback(job); return b }

// AllowFailures keeps the batch going when jobs fail (by default the first
// failure cancels it, and its remaining jobs are skipped).
func (b *PendingBatch) AllowFailures() *PendingBatch { b.bo.AllowFailures = true; return b }

// Dispatch stores the batch and queues its jobs.
func (b *PendingBatch) Dispatch(ctx context.Context) (*BatchInfo, error) {
	if b.err != nil {
		return nil, b.err
	}
	if b.m.batches == nil {
		return nil, ErrNoBatches
	}
	var o dispatch
	for _, fn := range b.opts {
		fn(&o)
	}
	for _, l := range []*Link{b.bo.Then, b.bo.Catch, b.bo.Finally} {
		if l != nil {
			l.Connection, l.Queue = o.connection, o.queue
		}
	}
	info := &BatchInfo{ID: newUUID(), Name: b.name, TotalJobs: len(b.jobs), PendingJobs: len(b.jobs),
		Options: b.bo, CreatedAt: clock.Now()}
	if len(b.jobs) == 0 {
		now := clock.Now()
		info.FinishedAt = &now
	}
	if err := b.m.batches.Create(ctx, info); err != nil {
		return nil, err
	}
	for _, j := range b.jobs {
		p, err := payloadOf(j)
		if err != nil {
			return info, err
		}
		p.Batch = info.ID
		if err := b.m.push(ctx, p, b.opts...); err != nil {
			return info, err
		}
	}
	if len(b.jobs) == 0 && b.bo.Then != nil {
		_ = b.m.pushLink(ctx, *b.bo.Then, nil)
	}
	return b.m.batches.Find(ctx, info.ID)
}

// FindBatch returns a batch's progress.
func (m *Manager) FindBatch(ctx context.Context, id string) (*BatchInfo, error) {
	return m.batches.Find(ctx, id)
}

// CancelBatch cancels a batch: its jobs that haven't run are skipped.
func (m *Manager) CancelBatch(ctx context.Context, id string) error {
	_, err := m.batches.Update(ctx, id, func(b *BatchInfo) {
		if b.CancelledAt == nil {
			now := clock.Now()
			b.CancelledAt = &now
		}
	})
	return err
}

// ---- after a job runs --------------------------------------------------------------------------

// succeeded queues the next link of a chain and updates the batch.
func (m *Manager) succeeded(ctx context.Context, p *Payload) error {
	var errs []error
	if len(p.Chain) > 0 {
		errs = append(errs, m.pushLink(ctx, p.Chain[0], p.Chain[1:]))
	}
	if p.Batch != "" {
		b, err := m.batches.Update(ctx, p.Batch, func(b *BatchInfo) {
			b.PendingJobs = max(b.PendingJobs-1, 0)
			if b.PendingJobs == 0 && b.FinishedAt == nil {
				now := clock.Now()
				b.FinishedAt = &now
			}
		})
		if err == nil {
			if b.PendingJobs == 0 && b.FailedJobs == 0 && b.CancelledAt == nil && b.Options.Then != nil {
				errs = append(errs, m.pushLink(ctx, *b.Options.Then, nil))
			}
			if b.allRan() && b.Options.Finally != nil {
				errs = append(errs, m.pushLink(ctx, *b.Options.Finally, nil))
			}
		} else if !errors.Is(err, ErrNotFound) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// skippedInBatch counts a job skipped because its batch was cancelled.
func (m *Manager) skippedInBatch(ctx context.Context, p *Payload) {
	b, err := m.batches.Update(ctx, p.Batch, func(b *BatchInfo) { b.PendingJobs = max(b.PendingJobs-1, 0) })
	if err != nil {
		m.log().Error("queue: updating the batch failed", "batch", p.Batch, "error", err)
		return
	}
	if b.allRan() && b.Options.Finally != nil {
		_ = m.pushLink(ctx, *b.Options.Finally, nil)
	}
}

// failedInBatch records a failure and queues the batch's callbacks.
func (m *Manager) failedInBatch(ctx context.Context, p *Payload) {
	first := false
	b, err := m.batches.Update(ctx, p.Batch, func(b *BatchInfo) {
		first = b.FailedJobs == 0
		b.FailedJobs++
		b.FailedJobIDs = append(b.FailedJobIDs, p.UUID)
		if !b.Options.AllowFailures && b.CancelledAt == nil {
			now := clock.Now()
			b.CancelledAt = &now
		}
	})
	if err != nil {
		return
	}
	if first && b.Options.Catch != nil {
		_ = m.pushLink(ctx, *b.Options.Catch, nil)
	}
	if b.allRan() && b.Options.Finally != nil {
		_ = m.pushLink(ctx, *b.Options.Finally, nil)
	}
}

// Retry pushes a failed job back onto its queue and forgets the failure.
func (m *Manager) Retry(ctx context.Context, uuid string) error {
	f, err := m.failed.Find(ctx, uuid)
	if err != nil {
		return err
	}
	var p Payload
	if err := json.Unmarshal(f.Payload, &p); err != nil {
		return err
	}
	p.Attempts = 0
	p.Connection, p.Queue = f.Connection, f.Queue
	if err := m.push(ctx, &p); err != nil {
		return err
	}
	_, err = m.failed.Forget(ctx, uuid)
	return err
}

// ---- the default manager -------------------------------------------------------------------------

var (
	defMu sync.RWMutex
	def   = NewManager(Config{})
)

// Default returns the default manager (sync-only until Use).
func Default() *Manager {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Use replaces the default manager.
func Use(m *Manager) {
	if m == nil {
		m = NewManager(Config{})
	}
	defMu.Lock()
	def = m
	defMu.Unlock()
}

// Dispatch queues a job on the default manager.
func Dispatch(ctx context.Context, job Job, opts ...Option) error {
	return Default().Dispatch(ctx, job, opts...)
}

// DispatchSync runs a job now, in this goroutine, whatever the connection.
func DispatchSync(ctx context.Context, job Job) error {
	p, err := payloadOf(job)
	if err != nil {
		return err
	}
	p.Connection = "sync"
	return Default().runSync(ctx, p)
}

// Chain prepares a chain on the default manager.
func Chain(jobs ...Job) *PendingChain { return Default().Chain(jobs...) }

// Batch prepares a batch on the default manager.
func Batch(jobs ...Job) *PendingBatch { return Default().Batch(jobs...) }

// FindBatch returns a batch's progress from the default manager.
func FindBatch(ctx context.Context, id string) (*BatchInfo, error) {
	return Default().FindBatch(ctx, id)
}
