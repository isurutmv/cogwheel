package schedule

import (
	"fmt"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/console"
)

// Commands returns schedule:run, schedule:work, schedule:list and
// schedule:test for a project's console.
func Commands(s *Schedule) []console.Command {
	return []console.Command{&runCmd{s}, &workCmd{s}, &listCmd{s}, &testCmd{s}}
}

type runCmd struct{ s *Schedule }

func (*runCmd) Signature() string { return "schedule:run" }
func (*runCmd) Description() string {
	return "Run the scheduled tasks that are due (call it every minute from cron)"
}
func (r *runCmd) Handle(c *console.Context) error {
	results := r.s.RunDue(c.Context(), clock.Now())
	ran, failed := 0, 0
	for _, res := range results {
		switch {
		case res.Skipped != "":
			c.Println("  %s %s (%s)", c.Yellow("skipped"), res.Task.Name(), res.Skipped)
		case res.Err != nil:
			failed++
			c.Println("  %s %s: %v", c.Red("failed"), res.Task.Name(), res.Err)
		default:
			ran++
			c.Println("  %s %s %s", c.Green("done"), res.Task.Name(), c.Dim(res.Duration.Round(time.Millisecond).String()))
		}
	}
	if len(results) == 0 {
		c.Info("No scheduled tasks are due.")
	}
	if failed > 0 {
		return fmt.Errorf("%d scheduled tasks failed", failed)
	}
	return nil
}

type workCmd struct{ s *Schedule }

func (*workCmd) Signature() string   { return "schedule:work" }
func (*workCmd) Description() string { return "Run the schedule in the foreground, every minute" }
func (w *workCmd) Handle(c *console.Context) error {
	c.Info("Running the schedule every minute. Press Ctrl+C to stop.")
	return w.s.Work(c.Context())
}

type listCmd struct{ s *Schedule }

func (*listCmd) Signature() string   { return "schedule:list" }
func (*listCmd) Description() string { return "List the scheduled tasks and when they run next" }
func (l *listCmd) Handle(c *console.Context) error {
	if len(l.s.Tasks()) == 0 {
		c.Info("No tasks are scheduled.")
		return nil
	}
	rows := make([][]string, 0, len(l.s.Tasks()))
	now := clock.Now()
	for _, t := range l.s.Tasks() {
		next := "invalid"
		if n, err := t.Next(now); err == nil && !n.IsZero() {
			next = n.Format("2006-01-02 15:04 MST") + " (in " + n.Sub(now).Round(time.Minute).String() + ")"
		} else if err != nil {
			next = err.Error()
		}
		name := t.Name()
		if d := t.Description(); d != "" {
			name += " " + c.Dim(d)
		}
		rows = append(rows, []string{t.Expression(), name, next})
	}
	c.Table([]string{"Cron", "Task", "Next run"}, rows)
	return nil
}

type testCmd struct{ s *Schedule }

func (*testCmd) Signature() string {
	return `schedule:test
		{name : The task to run now (as schedule:list shows it)}`
}
func (*testCmd) Description() string { return "Run a scheduled task now" }
func (t *testCmd) Handle(c *console.Context) error {
	for _, task := range t.s.Tasks() {
		if task.Name() == c.Argument("name") {
			res := t.s.Run(c.Context(), task)
			if res.Skipped != "" {
				c.Warn("Skipped: %s", res.Skipped)
				return nil
			}
			if res.Err != nil {
				return res.Err
			}
			c.Success("%s ran in %s.", task.Name(), res.Duration.Round(time.Millisecond))
			return nil
		}
	}
	return fmt.Errorf("no scheduled task named %q (see schedule:list)", c.Argument("name"))
}
