package schedule

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/cache"
	"github.com/isurutmv/cogwheel/queue"
)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.UTC)
	if err != nil {
		panic(err)
	}
	return t
}

func TestCron(t *testing.T) {
	cases := []struct {
		expr string
		yes  []string
		no   []string
	}{
		{"* * * * *", []string{"2026-12-05 10:07"}, nil},
		{"*/15 * * * *", []string{"2026-12-05 10:00", "2026-12-05 10:45"}, []string{"2026-12-05 10:07"}},
		{"30 8-17/3 * * *", []string{"2026-12-05 08:30", "2026-12-05 14:30"}, []string{"2026-12-05 09:30", "2026-12-05 20:30"}},
		{"0 9 * * MON-FRI", []string{"2026-12-07 09:00"}, []string{"2026-12-05 09:00", "2026-12-06 09:00"}}, // Dec 5 2026 is a Saturday
		{"0 0 1 JAN,JUL *", []string{"2026-01-01 00:00", "2026-07-01 00:00"}, []string{"2026-02-01 00:00"}},
		{"0 0 * * 7", []string{"2026-12-06 00:00"}, []string{"2026-12-07 00:00"}},                      // 7 is Sunday
		{"0 0 13 * 5", []string{"2026-11-13 00:00", "2026-12-04 00:00"}, []string{"2026-12-05 00:00"}}, // the 13th OR a Friday
		{"5/20 * * * *", []string{"2026-12-05 10:05", "2026-12-05 10:25", "2026-12-05 10:45"}, []string{"2026-12-05 10:00"}},
		{"0,30 * * * *", []string{"2026-12-05 10:30"}, []string{"2026-12-05 10:15"}},
	}
	for _, c := range cases {
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		for _, s := range c.yes {
			if !cr.Matches(at(s)) {
				t.Errorf("%s should match %s", c.expr, s)
			}
		}
		for _, s := range c.no {
			if cr.Matches(at(s)) {
				t.Errorf("%s should not match %s", c.expr, s)
			}
		}
	}
	for _, bad := range []string{"* * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "*/0 * * * *", "x * * * *", "5-1 * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	next := map[string][2]string{
		"0 9 * * MON-FRI": {"2026-12-05 10:00", "2026-12-07 09:00"},
		"*/15 * * * *":    {"2026-12-05 10:07", "2026-12-05 10:15"},
		"0 0 1 * *":       {"2026-12-05 10:00", "2027-01-01 00:00"},
		"0 0 29 2 *":      {"2026-03-01 00:00", "2028-02-29 00:00"},
	}
	for expr, c := range next {
		if got := MustParseCron(expr).Next(at(c[0])); !got.Equal(at(c[1])) {
			t.Errorf("%s next after %s = %s, want %s", expr, c[0], got, c[1])
		}
	}
}

func TestFrequencies(t *testing.T) {
	s := New()
	nop := func(context.Context) error { return nil }
	for expr, task := range map[string]*Task{
		"* * * * *":        s.Call("a", nop),
		"*/5 * * * *":      s.Call("b", nop).EveryFiveMinutes(),
		"0 * * * *":        s.Call("c", nop).Hourly(),
		"15,45 * * * *":    s.Call("d", nop).HourlyAt(15, 45),
		"0 */6 * * *":      s.Call("e", nop).EveryHours(6),
		"0 0 * * *":        s.Call("f", nop).Daily(),
		"30 13 * * *":      s.Call("g", nop).DailyAt("13:30"),
		"0 1,13 * * *":     s.Call("h", nop).TwiceDaily(1, 13),
		"0 8 * * 1":        s.Call("i", nop).WeeklyOn(time.Monday, "8:00"),
		"0 0 * * 0":        s.Call("j", nop).Weekly(),
		"0 15 4 * *":       s.Call("k", nop).MonthlyOn(4, "15:00"),
		"0 0 1 1,4,7,10 *": s.Call("l", nop).Quarterly(),
		"0 0 1 1 *":        s.Call("m", nop).Yearly(),
		"0 9 * * 1-5":      s.Call("n", nop).Weekdays().At("09:00"),
		"0 10 * * 0,6":     s.Call("o", nop).Weekends().At("10:00"),
		"*/10 * * * 2":     s.Call("p", nop).EveryTenMinutes().Tuesdays(),
		"1 2 3 4 5":        s.Call("q", nop).Cron("1 2 3 4 5"),
	} {
		if task.Expression() != expr {
			t.Errorf("%s: expression %q, want %q", task.Name(), task.Expression(), expr)
		}
	}
	bad := s.Call("bad", nop).DailyAt("25:00")
	if _, err := bad.Due(context.Background(), time.Now()); err == nil {
		t.Error("a bad time should be reported")
	}
}

func TestDueFilters(t *testing.T) {
	s := New(WithLocation(time.UTC))
	ctx := context.Background()
	nop := func(context.Context) error { return nil }
	office := s.Call("office", nop).EveryThirtyMinutes().Between("09:00", "17:00")
	night := s.Call("night", nop).Hourly().UnlessBetween("08:00", "22:00")
	paris := s.Call("paris", nop).DailyAt("09:00").Timezone("Europe/Paris")
	gated := s.Call("gated", nop).When(func(context.Context) bool { return false })
	skipped := s.Call("skipped", nop).Skip(func(context.Context) bool { return true })

	check := func(task *Task, when string, want bool) {
		t.Helper()
		if got, err := task.Due(ctx, at(when)); got != want || err != nil {
			t.Errorf("%s at %s: due %v (%v), want %v", task.Name(), when, got, err, want)
		}
	}
	check(office, "2026-12-07 09:30", true)
	check(office, "2026-12-07 18:00", false)
	check(night, "2026-12-07 03:00", true)
	check(night, "2026-12-07 12:00", false)
	check(paris, "2026-12-07 08:00", true) // 09:00 in Paris (UTC+1 in December)
	check(paris, "2026-12-07 09:00", false)
	check(gated, "2026-12-07 09:00", false)
	check(skipped, "2026-12-07 09:00", false)
}

func TestRunDue(t *testing.T) {
	s := New(WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	ctx := context.Background()
	var mu sync.Mutex
	var log []string
	add := func(x string) { mu.Lock(); log = append(log, x); mu.Unlock() }

	s.Call("ok", func(context.Context) error { add("ok"); return nil }).
		Before(func(context.Context) { add("before") }).
		OnSuccess(func(context.Context) { add("success") })
	s.Call("fails", func(context.Context) error { return errors.New("boom") }).
		OnFailure(func(_ context.Context, err error) { add("failure: " + err.Error()) })
	s.Call("panics", func(context.Context) error { panic("oops") })
	s.Call("not now", func(context.Context) error { add("never"); return nil }).DailyAt("03:00")
	s.Command("reports:send --force")
	var commands []string
	s.command = func(_ context.Context, args []string) error {
		mu.Lock()
		commands = append(commands, strings.Join(args, " "))
		mu.Unlock()
		return nil
	}

	results := s.RunDue(ctx, at("2026-12-07 12:00"))
	if len(results) != 4 {
		t.Fatalf("%d results", len(results))
	}
	errs := 0
	for _, r := range results {
		if r.Err != nil {
			errs++
		}
	}
	if errs != 2 {
		t.Errorf("%d failures, want 2 (an error and a panic)", errs)
	}
	slices.Sort(log)
	if strings.Join(log, "|") != "before|failure: boom|ok|success" {
		t.Errorf("log = %v", log)
	}
	if len(commands) != 1 || commands[0] != "reports:send --force" {
		t.Errorf("commands = %v", commands)
	}
}

type ping struct{}

var pings atomic.Int32

func (ping) Handle(context.Context) error { pings.Add(1); return nil }

func TestJobsAndLocks(t *testing.T) {
	queue.Register(ping{})
	q := queue.NewManager(queue.Config{}) // sync
	shared := cache.New(cache.NewMemoryStore(), "")
	quiet := WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	a := New(WithQueue(func() *queue.Manager { return q }), WithCache(func() *cache.Repository { return shared }), quiet)
	b := New(WithQueue(func() *queue.Manager { return q }), WithCache(func() *cache.Repository { return shared }), quiet)
	ctx := context.Background()
	now := at("2026-12-07 12:00")

	a.Job(ping{})
	a.RunDue(ctx, now)
	if pings.Load() != 1 {
		t.Errorf("job dispatched %d times", pings.Load())
	}

	// OnOneServer: two schedules sharing a cache run the task once per minute.
	var runs atomic.Int32
	for _, s := range []*Schedule{a, b} {
		s.Call("report", func(context.Context) error { runs.Add(1); return nil }).OnOneServer()
	}
	a.RunDue(ctx, now)
	b.RunDue(ctx, now)
	if runs.Load() != 1 {
		t.Errorf("one-server task ran %d times", runs.Load())
	}
	b.RunDue(ctx, now.Add(time.Minute))
	if runs.Load() != 2 {
		t.Error("the next minute should run again")
	}

	// WithoutOverlapping: a run is skipped while the previous one holds the lock.
	release := make(chan struct{})
	slow := New(WithCache(func() *cache.Repository { return shared }), quiet)
	var slowRuns atomic.Int32
	slow.Call("slow", func(context.Context) error { slowRuns.Add(1); <-release; return nil }).WithoutOverlapping()
	done := make(chan []Result)
	go func() { done <- slow.RunDue(ctx, now) }()
	time.Sleep(50 * time.Millisecond)
	second := slow.RunDue(ctx, now.Add(time.Minute))
	if len(second) != 1 || second[0].Skipped != "still running" {
		t.Errorf("overlapping run = %+v", second)
	}
	close(release)
	<-done
	slow.RunDue(ctx, now.Add(2*time.Minute)) // the lock was released
	if slowRuns.Load() != 2 {
		t.Errorf("slow task ran %d times", slowRuns.Load())
	}

	if r := slow.Run(ctx, slow.Tasks()[0]); r.Err != nil || r.Skipped != "" {
		t.Errorf("Run = %+v", r)
	}
}

func TestMaintenanceModeSkipsTasks(t *testing.T) {
	s := New(WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	var mu sync.Mutex
	var ran []string
	add := func(x string) { mu.Lock(); ran = append(ran, x); mu.Unlock() }
	s.Call("report", func(context.Context) error { add("report"); return nil })
	s.Call("backup", func(context.Context) error { add("backup"); return nil }).EvenInMaintenanceMode()
	down := true
	s.PauseWhen(func() bool { return down })

	results := s.RunDue(context.Background(), at("2026-12-07 12:00"))
	skipped := 0
	for _, r := range results {
		if r.Skipped == "maintenance mode" {
			skipped++
		}
	}
	if len(ran) != 1 || ran[0] != "backup" || skipped != 1 {
		t.Fatalf("down: ran %v, %d skipped", ran, skipped)
	}
	down = false
	s.RunDue(context.Background(), at("2026-12-07 12:01"))
	if len(ran) != 3 {
		t.Fatalf("up: ran %v", ran)
	}
}
