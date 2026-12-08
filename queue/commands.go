package queue

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/console"
)

// Commands returns queue:work and the failed-job commands for a project's
// console.
func Commands(m *Manager) []console.Command {
	return []console.Command{&workCmd{m}, &failedCmd{m}, &retryCmd{m}, &forgetCmd{m}, &flushCmd{m}, &clearCmd{m}}
}

func seconds(c *console.Context, name string, def int) time.Duration {
	return time.Duration(c.OptionInt(name, def)) * time.Second
}

type workCmd struct{ m *Manager }

func (*workCmd) Signature() string {
	return `queue:work
		{connection? : The connection to work (default: QUEUE_CONNECTION)}
		{--queue= : Queues in priority order, comma separated (default: the connection's queue)}
		{--concurrency=1 : How many jobs to run at once}
		{--sleep=1 : Seconds to wait when the queues are empty}
		{--tries=1 : Attempts for jobs that don't set Tries}
		{--timeout=60 : Seconds a job may run, for jobs that don't set Timeout}
		{--backoff= : Seconds before retries, comma separated (e.g. 10,60,300)}
		{--max-jobs=0 : Stop after this many jobs}
		{--max-time=0 : Stop after this many seconds}
		{--stop-when-empty : Stop once the queues are empty}
		{--force : Keep working while the application is in maintenance mode}`
}
func (*workCmd) Description() string { return "Run queued jobs" }
func (w *workCmd) Handle(c *console.Context) error {
	o := WorkerOptions{
		Connection:    c.Argument("connection"),
		Force:         c.Flag("force"),
		Concurrency:   c.OptionInt("concurrency", 1),
		Sleep:         seconds(c, "sleep", 1),
		Tries:         c.OptionInt("tries", 1),
		Timeout:       seconds(c, "timeout", 60),
		MaxJobs:       c.OptionInt("max-jobs", 0),
		MaxTime:       seconds(c, "max-time", 0),
		StopWhenEmpty: c.Flag("stop-when-empty"),
	}
	if q := c.Option("queue"); q != "" {
		o.Queues = strings.Split(q, ",")
	}
	if b := c.Option("backoff"); b != "" {
		for _, s := range strings.Split(b, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil {
				return fmt.Errorf("--backoff: %q is not a number of seconds", s)
			}
			o.Backoff = append(o.Backoff, time.Duration(n)*time.Second)
		}
	}
	conn := o.Connection
	if conn == "" {
		conn = w.m.DefaultConnection()
	}
	queues := "the default queue"
	if len(o.Queues) > 0 {
		queues = strings.Join(o.Queues, ", ")
	}
	c.Info("Processing jobs on %s (%s). Press Ctrl+C to stop.", c.Bold(conn), queues)
	if err := w.m.Work(c.Context(), o); err != nil {
		return err
	}
	c.Info("Worker stopped.")
	return nil
}

type failedCmd struct{ m *Manager }

func (*failedCmd) Signature() string   { return "queue:failed" }
func (*failedCmd) Description() string { return "List failed jobs" }
func (f *failedCmd) Handle(c *console.Context) error {
	jobs, err := f.m.Failed().All(c.Context())
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		c.Info("No failed jobs.")
		return nil
	}
	rows := make([][]string, len(jobs))
	for i, j := range jobs {
		msg := j.Exception
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		if len(msg) > 60 {
			msg = msg[:57] + "..."
		}
		rows[i] = []string{j.FailedAt.Local().Format("2006-01-02 15:04:05"), j.UUID, j.Name(), j.Connection + "/" + j.Queue, msg}
	}
	c.Table([]string{"Failed at", "UUID", "Job", "Queue", "Error"}, rows)
	return nil
}

type retryCmd struct{ m *Manager }

func (*retryCmd) Signature() string {
	return `queue:retry
		{id* : UUIDs of failed jobs, or "all"}`
}
func (*retryCmd) Description() string { return "Push failed jobs back onto their queues" }
func (r *retryCmd) Handle(c *console.Context) error {
	ids := c.Arguments("id")
	if len(ids) == 1 && ids[0] == "all" {
		jobs, err := r.m.Failed().All(c.Context())
		if err != nil {
			return err
		}
		ids = ids[:0]
		for _, j := range jobs {
			ids = append(ids, j.UUID)
		}
	}
	for _, id := range ids {
		if err := r.m.Retry(c.Context(), id); err != nil {
			return fmt.Errorf("retrying %s: %w", id, err)
		}
		c.Println("  %s %s", c.Green("retrying"), id)
	}
	if len(ids) == 0 {
		c.Info("No failed jobs.")
	}
	return nil
}

type forgetCmd struct{ m *Manager }

func (*forgetCmd) Signature() string {
	return `queue:forget
		{id : The failed job's UUID}`
}
func (*forgetCmd) Description() string { return "Delete a failed job" }
func (f *forgetCmd) Handle(c *console.Context) error {
	ok, err := f.m.Failed().Forget(c.Context(), c.Argument("id"))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no failed job %s", c.Argument("id"))
	}
	c.Success("Failed job deleted.")
	return nil
}

type flushCmd struct{ m *Manager }

func (*flushCmd) Signature() string   { return "queue:flush" }
func (*flushCmd) Description() string { return "Delete every failed job" }
func (f *flushCmd) Handle(c *console.Context) error {
	if err := f.m.Failed().Flush(c.Context()); err != nil {
		return err
	}
	c.Success("All failed jobs deleted.")
	return nil
}

type clearCmd struct{ m *Manager }

func (*clearCmd) Signature() string {
	return `queue:clear
		{connection? : The connection (default: QUEUE_CONNECTION)}
		{--queue= : The queue (default: the connection's queue)}`
}
func (*clearCmd) Description() string { return "Delete the jobs waiting on a queue" }
func (cl *clearCmd) Handle(c *console.Context) error {
	name, cc, err := cl.m.config(c.Argument("connection"))
	if err != nil {
		return err
	}
	d, err := cl.m.Driver(name)
	if err != nil {
		return err
	}
	if d == nil {
		return fmt.Errorf("connection %q is sync; it has no queue", name)
	}
	q := c.Option("queue")
	if q == "" {
		q = cc.Queue
	}
	n, err := d.Clear(c.Context(), q)
	if err != nil {
		return err
	}
	c.Success("Deleted %d jobs from %s/%s.", n, name, q)
	return nil
}
