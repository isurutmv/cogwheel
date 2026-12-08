package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/isurutmv/cogwheel/clock"
)

// WorkerOptions configures Work.
type WorkerOptions struct {
	// Connection to work (default: the default connection).
	Connection string
	// Queues in priority order (default: the connection's queue). A worker
	// takes from the first queue that has a job.
	Queues []string
	// Concurrency is how many jobs run at once (default 1).
	Concurrency int
	// Sleep is how long to wait when every queue is empty (default 1s).
	Sleep time.Duration
	// Force keeps working while the manager is paused (maintenance mode).
	Force bool
	// Tries, Timeout and Backoff apply to jobs that don't set their own
	// (defaults 1 try, 60s).
	Tries   int
	Timeout time.Duration
	Backoff []time.Duration
	// MaxJobs and MaxTime stop the worker after that many jobs or that long,
	// so a process manager can restart it fresh. 0 means no limit.
	MaxJobs int
	MaxTime time.Duration
	// StopWhenEmpty stops the worker once the queues are empty.
	StopWhenEmpty bool
}

func (o *WorkerOptions) defaults() {
	if o.Concurrency <= 0 {
		o.Concurrency = 1
	}
	if o.Sleep <= 0 {
		o.Sleep = time.Second
	}
	if o.Tries <= 0 {
		o.Tries = 1
	}
	if o.Timeout <= 0 {
		o.Timeout = 60 * time.Second
	}
}

// Work takes jobs from a connection and runs them until ctx is cancelled (or a
// limit is reached). On cancellation it stops taking jobs and waits for the
// running ones to finish, so deploys don't cut jobs off halfway.
func (m *Manager) Work(ctx context.Context, o WorkerOptions) error {
	o.defaults()
	name, cc, err := m.config(o.Connection)
	if err != nil {
		return err
	}
	if cc.Driver == "sync" {
		return fmt.Errorf("queue: connection %q is sync; jobs run when dispatched, there is nothing to work", name)
	}
	d, err := m.Driver(name)
	if err != nil {
		return err
	}
	if len(o.Queues) == 0 {
		o.Queues = []string{cc.Queue}
	}
	if o.Timeout >= cc.RetryAfter {
		m.log().Warn("queue: the job timeout should be shorter than the connection's retry-after, or a slow job may run twice",
			"timeout", o.Timeout, "retry_after", cc.RetryAfter)
	}

	start := time.Now()
	var processed atomic.Int64
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	var wg sync.WaitGroup
	for range o.Concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for wctx.Err() == nil {
				if (o.MaxTime > 0 && time.Since(start) >= o.MaxTime) ||
					(o.MaxJobs > 0 && processed.Load() >= int64(o.MaxJobs)) {
					stop()
					return
				}
				if !o.Force && m.isPaused() {
					sleep(wctx, o.Sleep)
					continue
				}
				r, err := m.next(wctx, d, o.Queues)
				if err != nil {
					if wctx.Err() == nil {
						m.log().Error("queue: taking a job failed", "connection", name, "error", err)
						sleep(wctx, o.Sleep)
					}
					continue
				}
				if r == nil {
					if o.StopWhenEmpty {
						return
					}
					sleep(wctx, o.Sleep)
					continue
				}
				// A shutdown signal must not cut a running job off.
				m.process(context.WithoutCancel(ctx), name, d, r, o)
				processed.Add(1)
			}
		}()
	}
	wg.Wait()
	return nil
}

func (m *Manager) next(ctx context.Context, d Driver, queues []string) (*Reserved, error) {
	for _, q := range queues {
		r, err := d.Pop(ctx, q)
		if err != nil || r != nil {
			return r, err
		}
	}
	return nil, nil
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// result is the outcome of one run.
type result struct {
	job     Job
	err     error
	skipped bool // the batch was cancelled
}

// run decodes and handles a job once, with its timeout, turning panics into
// errors.
func (m *Manager) run(ctx context.Context, p *Payload, o WorkerOptions) result {
	o.defaults()
	job, err := newJob(p.Job, p.Data)
	if err != nil {
		return result{err: Fail(err)}
	}
	if p.Batch != "" {
		if b, err := m.batches.Find(ctx, p.Batch); err == nil && b.Cancelled() {
			return result{job: job, skipped: true}
		}
	}
	timeout := o.Timeout
	if p.Timeout > 0 {
		timeout = time.Duration(p.Timeout) * time.Millisecond
	}
	info := Info{UUID: p.UUID, Name: p.Job, Connection: p.Connection,
		Queue: p.Queue, Attempts: p.Attempts, BatchID: p.Batch, Meta: p.Meta}
	jctx := context.WithValue(ctx, ctxKey{}, info)
	m.mu.Lock()
	starters := m.onStart
	m.mu.Unlock()
	for _, fn := range starters {
		jctx = fn(jctx, info)
	}
	jctx, cancel := context.WithTimeout(jctx, timeout)
	defer cancel()
	started := time.Now()
	defer func() {
		m.mu.Lock()
		hooks := m.onJob
		m.mu.Unlock()
		for _, h := range hooks {
			h(jctx, JobEvent{Name: p.Job, UUID: p.UUID, Connection: p.Connection, Queue: p.Queue,
				Attempts: p.Attempts, Duration: time.Since(started), Err: err})
		}
	}()

	done := make(chan error, 1)
	go func() {
		defer func() {
			if v := recover(); v != nil {
				done <- fmt.Errorf("queue: %s panicked: %v\n%s", p.Job, v, debug.Stack())
			}
		}()
		done <- job.Handle(jctx)
	}()
	select {
	case err = <-done:
	case <-jctx.Done():
		select {
		case err = <-done: // it returned as the deadline passed
		case <-time.After(50 * time.Millisecond):
			err = fmt.Errorf("queue: %s timed out after %s (Handle should return when its context is done)", p.Job, timeout)
			m.log().Warn("queue: job timed out and is still running", "job", p.Job, "uuid", p.UUID, "timeout", timeout)
		}
	}
	if err != nil && errors.Is(err, context.DeadlineExceeded) && errors.Is(jctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		err = fmt.Errorf("queue: %s timed out after %s: %w", p.Job, timeout, err)
	}
	return result{job: job, err: err}
}

// process runs a reserved job and settles it: acknowledged, released for a
// retry, or failed for good.
func (m *Manager) process(ctx context.Context, conn string, d Driver, r *Reserved, o WorkerOptions) {
	o.defaults()
	var p Payload
	if err := json.Unmarshal(r.Payload, &p); err != nil {
		m.log().Error("queue: corrupt payload; recorded as failed", "connection", conn, "queue", r.Queue, "error", err)
		_ = m.failed.Log(ctx, FailedJob{UUID: newUUID(), Connection: conn, Queue: r.Queue, Payload: r.Payload,
			Exception: err.Error(), FailedAt: clock.Now()})
		_ = d.Ack(ctx, r)
		return
	}
	p.Attempts, p.Connection, p.Queue = r.Attempts, conn, r.Queue
	started := time.Now()
	res := m.run(ctx, &p, o)
	log := m.log().With("job", p.Job, "uuid", p.UUID, "queue", p.Queue, "attempt", p.Attempts)

	var rel releaseAfter
	var permanent failNow
	tries := o.Tries
	if p.Tries > 0 {
		tries = p.Tries
	}
	switch {
	case res.skipped:
		_ = d.Ack(ctx, r)
		m.skippedInBatch(ctx, &p)
		log.Info("queue: skipped (batch cancelled)")
	case res.err == nil:
		if err := d.Ack(ctx, r); err != nil {
			log.Error("queue: acknowledging failed; the job may run again", "error", err)
		}
		if err := m.succeeded(ctx, &p); err != nil {
			log.Error("queue: queueing the chain or batch callbacks failed", "error", err)
		}
		log.Info("queue: done", "duration", time.Since(started).Round(time.Millisecond))
	case errors.As(res.err, &rel):
		if err := d.Release(ctx, r, rel.delay); err != nil {
			log.Error("queue: releasing failed", "error", err)
		}
		log.Info("queue: released", "delay", rel.delay)
	case errors.As(res.err, &permanent) || p.Attempts >= tries:
		m.fail(ctx, &p, res)
		_ = d.Ack(ctx, r)
	default:
		delay := backoff(p.Backoff, o.Backoff, p.Attempts)
		if err := d.Release(ctx, r, delay); err != nil {
			log.Error("queue: releasing for a retry failed", "error", err)
		}
		log.Warn("queue: failed; will retry", "error", res.err, "retry_in", delay)
	}
}

func backoff(fromJob []int64, fromWorker []time.Duration, attempt int) time.Duration {
	if len(fromJob) > 0 {
		return time.Duration(fromJob[min(attempt, len(fromJob))-1]) * time.Millisecond
	}
	if len(fromWorker) > 0 {
		return fromWorker[min(attempt, len(fromWorker))-1]
	}
	return 0
}

// fail runs the job's Failed hook, records it and updates its batch.
func (m *Manager) fail(ctx context.Context, p *Payload, res result) {
	m.log().Error("queue: failed", "job", p.Job, "uuid", p.UUID, "queue", p.Queue, "attempts", p.Attempts, "error", res.err)
	if h, ok := res.job.(HasFailed); ok {
		func() {
			defer func() {
				if v := recover(); v != nil {
					m.log().Error("queue: Failed hook panicked", "job", p.Job, "panic", v)
				}
			}()
			h.Failed(ctx, res.err)
		}()
	}
	if p.Connection != "sync" {
		raw, _ := json.Marshal(p)
		if err := m.failed.Log(ctx, FailedJob{UUID: p.UUID, Connection: p.Connection, Queue: p.Queue,
			Payload: raw, Exception: res.err.Error(), FailedAt: clock.Now()}); err != nil {
			m.log().Error("queue: recording the failed job failed", "uuid", p.UUID, "error", err)
		}
	}
	if p.Batch != "" {
		m.failedInBatch(ctx, p)
	}
}
