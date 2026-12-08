package queue_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/queue"
	"github.com/isurutmv/cogwheel/queue/queuetest"
	"github.com/isurutmv/cogwheel/redis"
)

// ---- test jobs --------------------------------------------------------------------

var sink = struct {
	sync.Mutex
	ran    []string
	failed []string
}{}

func record(s string) { sink.Lock(); sink.ran = append(sink.ran, s); sink.Unlock() }

func ran() []string { sink.Lock(); defer sink.Unlock(); return slices.Clone(sink.ran) }

func reset() { sink.Lock(); sink.ran, sink.failed = nil, nil; sink.Unlock() }

type Say struct {
	Word string `json:"word"`
}

func (j *Say) Handle(ctx context.Context) error {
	info, _ := queue.Current(ctx)
	record(j.Word + "@" + info.Queue)
	return nil
}

type Flaky struct {
	Key       string `json:"key"`
	FailTimes int    `json:"fail_times"`
}

var flakyRuns sync.Map

func (j *Flaky) Handle(ctx context.Context) error {
	info, _ := queue.Current(ctx)
	v, _ := flakyRuns.LoadOrStore(j.Key, new(int))
	*v.(*int) = info.Attempts
	if info.Attempts <= j.FailTimes {
		return fmt.Errorf("flaky failure %d", info.Attempts)
	}
	record("flaky ok after " + fmt.Sprint(info.Attempts))
	return nil
}
func (j *Flaky) Tries() int               { return 3 }
func (j *Flaky) Backoff() []time.Duration { return []time.Duration{10 * time.Millisecond} }
func (j *Flaky) Failed(_ context.Context, err error) {
	sink.Lock()
	sink.failed = append(sink.failed, j.Key+": "+err.Error())
	sink.Unlock()
}

type Broken struct{}

func (Broken) Handle(context.Context) error { return queue.Fail(errors.New("bad input")) }
func (Broken) Tries() int                   { return 5 }
func (Broken) Failed(_ context.Context, err error) {
	sink.Lock()
	sink.failed = append(sink.failed, "broken: "+err.Error())
	sink.Unlock()
}

type Slow struct {
	MS int `json:"ms"`
}

func (j *Slow) Handle(ctx context.Context) error {
	select {
	case <-time.After(time.Duration(j.MS) * time.Millisecond):
		record("slow done")
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (j *Slow) Timeout() time.Duration { return 200 * time.Millisecond }

type Panics struct{}

func (Panics) Handle(context.Context) error { panic("kaboom") }

type Later struct{}

var laterRuns int

func (Later) Handle(context.Context) error {
	sink.Lock()
	laterRuns++
	n := laterRuns
	sink.Unlock()
	if n == 1 {
		return queue.Release(50 * time.Millisecond)
	}
	record("later")
	return nil
}

type Emails struct{}

func (Emails) Handle(context.Context) error { record("emails"); return nil }
func (Emails) Queue() string                { return "emails" }

func init() {
	queue.Register(&Say{}, &Flaky{}, Broken{}, &Slow{}, Panics{}, Later{}, Emails{})
}

func newManager(t *testing.T) *queue.Manager {
	t.Helper()
	reset()
	return queue.NewManager(queue.Config{
		Default:     "mem",
		Connections: map[string]queue.ConnectionConfig{"mem": {Driver: "memory", RetryAfter: time.Minute}},
	}, queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
}

func drain(t *testing.T, m *queue.Manager, queues ...string) {
	t.Helper()
	err := m.Work(context.Background(), queue.WorkerOptions{Queues: queues, Sleep: 10 * time.Millisecond, StopWhenEmpty: true, Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
}

// drainUntil works until the queue stays empty (for retries with backoff).
func drainUntil(t *testing.T, m *queue.Manager, wait time.Duration, queues ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	_ = m.Work(ctx, queue.WorkerOptions{Queues: queues, Sleep: 10 * time.Millisecond})
}

// ---- tests ------------------------------------------------------------------------

func TestMemoryDriver(t *testing.T) { queuetest.Run(t, queue.NewMemoryDriver(queuetest.RetryAfter)) }

func TestRedisDriver(t *testing.T) {
	url := os.Getenv("COGWHEEL_TEST_REDIS")
	if url == "" {
		t.Skip("set COGWHEEL_TEST_REDIS to run against Redis")
	}
	c := redis.MustNew(redis.Config{URL: url})
	defer c.Close()
	d := queue.NewRedisDriver(func() (*redis.Client, error) { return c, nil }, "qtest:", queuetest.RetryAfter)
	for _, q := range []string{"qt-a", "qt-b", "qt-c", "qt-d"} {
		_, _ = d.Clear(context.Background(), q)
	}
	queuetest.Run(t, d)
}

func TestDispatchAndWork(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	for _, w := range []string{"one", "two"} {
		if err := m.Dispatch(ctx, &Say{Word: w}); err != nil {
			t.Fatal(err)
		}
	}
	_ = m.Dispatch(ctx, &Say{Word: "high"}, queue.OnQueue("high"))
	_ = m.Dispatch(ctx, Emails{}) // its own queue
	drain(t, m, "high", "default", "emails")
	got := ran()
	slices.Sort(got)
	if strings.Join(got, ",") != "emails,high@high,one@default,two@default" {
		t.Errorf("ran = %v", got)
	}
}

func TestPriorityAndDelay(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	_ = m.Dispatch(ctx, &Say{Word: "low"})
	_ = m.Dispatch(ctx, &Say{Word: "high"}, queue.OnQueue("high"))
	_ = m.Dispatch(ctx, &Say{Word: "delayed"}, queue.Delay(300*time.Millisecond))
	_ = m.Work(ctx, queue.WorkerOptions{Queues: []string{"high", "default"}, StopWhenEmpty: true})
	if got := ran(); strings.Join(got, ",") != "high@high,low@default" {
		t.Errorf("priority order = %v (the delayed job must wait)", got)
	}
	time.Sleep(350 * time.Millisecond)
	drain(t, m)
	if got := ran(); len(got) != 3 || got[2] != "delayed@default" {
		t.Errorf("after the delay = %v", got)
	}
}

func TestRetriesAndFailures(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	_ = m.Dispatch(ctx, &Flaky{Key: "a", FailTimes: 2}) // succeeds on attempt 3
	_ = m.Dispatch(ctx, &Flaky{Key: "b", FailTimes: 5}) // runs out of tries
	_ = m.Dispatch(ctx, Broken{})                       // fails at once despite Tries 5
	_ = m.Dispatch(ctx, Panics{})                       // a panic is a failure
	_ = m.Dispatch(ctx, &Slow{MS: 2000})                // times out after 200ms
	drainUntil(t, m, 1500*time.Millisecond)

	if got := ran(); !slices.Contains(got, "flaky ok after 3") {
		t.Errorf("ran = %v", got)
	}
	if v, _ := flakyRuns.Load("b"); *v.(*int) != 3 {
		t.Errorf("b ran %d times, want 3", *v.(*int))
	}
	sink.Lock()
	failedHooks := slices.Clone(sink.failed)
	sink.Unlock()
	slices.Sort(failedHooks)
	if len(failedHooks) != 2 || failedHooks[0] != "b: flaky failure 3" || failedHooks[1] != "broken: bad input" {
		t.Errorf("Failed hooks = %v", failedHooks)
	}
	failed, _ := m.Failed().All(ctx)
	names := map[string]string{}
	for _, f := range failed {
		names[f.Name()] = f.Exception
	}
	if len(failed) != 4 || !strings.Contains(names["queue_test.Panics"], "kaboom") || !strings.Contains(names["queue_test.Slow"], "timed out") {
		t.Errorf("failed jobs = %v", names)
	}

	// Retrying a failed job puts it back with fresh attempts.
	flakyRuns.Delete("b")
	var bID string
	for _, f := range failed {
		if f.Name() == "queue_test.Flaky" {
			bID = f.UUID
		}
	}
	if err := m.Retry(ctx, bID); err != nil {
		t.Fatal(err)
	}
	drainUntil(t, m, 300*time.Millisecond)
	if v, _ := flakyRuns.Load("b"); v == nil || *v.(*int) != 3 {
		t.Error("retried job didn't run again with fresh attempts")
	}
	// It failed again: recorded once more, under the same UUID.
	failed, _ = m.Failed().All(ctx)
	n := 0
	for _, f := range failed {
		if f.UUID == bID {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the retried job is recorded %d times", n)
	}
}

func TestReleaseAndUnknownJobs(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	_ = m.Dispatch(ctx, Later{})
	drainUntil(t, m, 300*time.Millisecond)
	if got := ran(); !slices.Contains(got, "later") {
		t.Errorf("released job never ran again: %v", got)
	}
	d, _ := m.Driver("")
	_ = d.Push(ctx, "default", []byte(`{"attempts":0,"uuid":"x","job":"nope.Missing","data":{}}`), 0)
	_ = d.Push(ctx, "default", []byte(`not json`), 0)
	drain(t, m)
	failed, _ := m.Failed().All(ctx)
	if len(failed) != 2 {
		t.Errorf("unknown and corrupt jobs should be recorded as failed, got %d", len(failed))
	}
}

func TestChains(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	if err := m.Chain(&Say{Word: "a"}, &Say{Word: "b"}, &Say{Word: "c"}).OnQueue("chain").Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	drain(t, m, "chain")
	if got := ran(); strings.Join(got, ",") != "a@chain,b@chain,c@chain" {
		t.Errorf("chain = %v", got)
	}
	reset()
	_ = m.Chain(&Say{Word: "first"}, Broken{}, &Say{Word: "never"}).Dispatch(ctx)
	drain(t, m)
	if got := ran(); strings.Join(got, ",") != "first@default" {
		t.Errorf("a failure must stop the chain: %v", got)
	}
}

func TestBatches(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	b, err := m.Batch(&Say{Word: "1"}, &Say{Word: "2"}, &Say{Word: "3"}).Name("greetings").
		Then(&Say{Word: "then"}).Finally(&Say{Word: "finally"}).Catch(&Say{Word: "catch"}).Dispatch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if b.TotalJobs != 3 || b.PendingJobs != 3 || b.Progress() != 0 || b.Name != "greetings" {
		t.Errorf("new batch = %+v", b)
	}
	drain(t, m)
	drain(t, m) // the callbacks were queued by the last job
	got := ran()
	if !slices.Contains(got, "then@default") || !slices.Contains(got, "finally@default") || slices.Contains(got, "catch@default") {
		t.Errorf("callbacks = %v", got)
	}
	b, _ = m.FindBatch(ctx, b.ID)
	if !b.Finished() || b.Progress() != 100 || b.PendingJobs != 0 {
		t.Errorf("finished batch = %+v", b)
	}

	// A failure cancels the batch: later jobs are skipped, catch and finally run.
	reset()
	b, _ = m.Batch(Broken{}, &Say{Word: "skipped"}).Catch(&Say{Word: "catch"}).Finally(&Say{Word: "finally"}).
		Then(&Say{Word: "then"}).Dispatch(ctx)
	_ = m.Work(ctx, queue.WorkerOptions{StopWhenEmpty: true}) // one at a time, in order
	_ = m.Work(ctx, queue.WorkerOptions{StopWhenEmpty: true})
	got = ran()
	if slices.Contains(got, "skipped@default") || slices.Contains(got, "then@default") || !slices.Contains(got, "catch@default") || !slices.Contains(got, "finally@default") {
		t.Errorf("failed batch ran %v", got)
	}
	b, _ = m.FindBatch(ctx, b.ID)
	if !b.Cancelled() || b.FailedJobs != 1 || len(b.FailedJobIDs) != 1 {
		t.Errorf("failed batch = %+v", b)
	}

	// AllowFailures keeps going.
	reset()
	_, _ = m.Batch(Broken{}, &Say{Word: "still runs"}).AllowFailures().Finally(&Say{Word: "finally"}).Dispatch(ctx)
	drain(t, m)
	drain(t, m)
	if got := ran(); !slices.Contains(got, "still runs@default") || !slices.Contains(got, "finally@default") {
		t.Errorf("allow failures = %v", got)
	}
}

func TestSyncConnection(t *testing.T) {
	reset()
	m := queue.NewManager(queue.Config{}, queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	ctx := context.Background()
	if err := m.Dispatch(ctx, &Say{Word: "now"}); err != nil {
		t.Fatal(err)
	}
	if got := ran(); len(got) != 1 || got[0] != "now@default" {
		t.Errorf("sync dispatch = %v", got)
	}
	if err := m.Dispatch(ctx, Broken{}); err == nil || !strings.Contains(err.Error(), "bad input") {
		t.Errorf("sync failure = %v", err)
	}
	if err := m.Chain(&Say{Word: "x"}, &Say{Word: "y"}).Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := ran(); strings.Join(got, ",") != "now@default,x@default,y@default" {
		t.Errorf("sync chain = %v", got)
	}
	if err := m.Work(ctx, queue.WorkerOptions{}); err == nil {
		t.Error("working a sync connection should fail")
	}
	queue.Use(m)
	t.Cleanup(func() { queue.Use(nil) })
	if err := queue.DispatchSync(ctx, &Say{Word: "direct"}); err != nil {
		t.Fatal(err)
	}
	if err := queue.Dispatch(ctx, &Say{Word: "default"}); err != nil {
		t.Fatal(err)
	}
	if got := ran(); got[len(got)-1] != "default@default" {
		t.Errorf("package dispatch = %v", got)
	}
}

func TestGracefulShutdown(t *testing.T) {
	m := newManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	_ = m.Dispatch(ctx, &Slow{MS: 150})
	done := make(chan struct{})
	go func() {
		_ = m.Work(ctx, queue.WorkerOptions{Sleep: 10 * time.Millisecond})
		close(done)
	}()
	time.Sleep(50 * time.Millisecond) // the job is running
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker didn't stop")
	}
	if got := ran(); len(got) != 1 || got[0] != "slow done" {
		t.Errorf("the running job was cut off: %v", got)
	}
}

func TestLimits(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	for i := range 5 {
		_ = m.Dispatch(ctx, &Say{Word: fmt.Sprint(i)})
	}
	_ = m.Work(ctx, queue.WorkerOptions{MaxJobs: 2, Sleep: 10 * time.Millisecond})
	if n := len(ran()); n != 2 {
		t.Errorf("max jobs ran %d", n)
	}
	start := time.Now()
	_ = m.Work(ctx, queue.WorkerOptions{MaxTime: 100 * time.Millisecond, Sleep: 10 * time.Millisecond})
	if time.Since(start) > time.Second || len(ran()) != 5 {
		t.Errorf("max time: ran %d in %v", len(ran()), time.Since(start))
	}
}

func TestRegistry(t *testing.T) {
	if queue.NameOf(&Say{}) != "queue_test.Say" || queue.NameOf(Broken{}) != "queue_test.Broken" {
		t.Error("NameOf")
	}
	defer func() {
		if recover() == nil {
			t.Error("two types under one name should panic")
		}
	}()
	queue.Register(&renamed{})
}

type renamed struct{}

func (*renamed) Handle(context.Context) error { return nil }
func (*renamed) JobName() string              { return "queue_test.Say" }

func TestDelaysFollowTheClock(t *testing.T) {
	t.Cleanup(clock.Reset)
	clock.Freeze()
	m := newManager(t)
	ctx := context.Background()
	_ = m.Dispatch(ctx, &Say{Word: "later"}, queue.Delay(10*time.Minute))
	drain(t, m)
	if got := ran(); len(got) != 0 {
		t.Fatalf("a delayed job ran early: %v", got)
	}
	clock.Travel(11 * time.Minute)
	drain(t, m)
	if got := ran(); len(got) != 1 || got[0] != "later@default" {
		t.Fatalf("after the delay = %v", got)
	}
}

func TestWorkersPauseWhenAsked(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	paused := true
	m.PauseWhen(func() bool { return paused })
	_ = m.Dispatch(ctx, &Say{Word: "later"})
	wctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	_ = m.Work(wctx, queue.WorkerOptions{Sleep: 20 * time.Millisecond})
	cancel()
	if got := ran(); len(got) != 0 {
		t.Fatalf("a paused worker ran %v", got)
	}
	_ = m.Work(ctx, queue.WorkerOptions{Force: true, StopWhenEmpty: true})
	if got := ran(); len(got) != 1 {
		t.Fatalf("--force should work while paused: %v", got)
	}
}
