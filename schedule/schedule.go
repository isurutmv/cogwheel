// Package schedule runs tasks on a timetable, so one cron entry (or one
// `schedule:work` process) replaces a crontab full of commands:
//
//	func Schedule(s *schedule.Schedule) {
//		s.Command("reports:send").DailyAt("08:00")
//		s.Job(&jobs.PruneUploads{}).Hourly()
//		s.Call("refresh rates", rates.Refresh).EveryFifteenMinutes().WithoutOverlapping()
//	}
//
// Run `./app schedule:run` from cron every minute, or keep `./app
// schedule:work` running.
package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/cache"
	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/queue"
)

// Task is one scheduled piece of work. Its methods set when it runs and
// return it, so calls chain.
type Task struct {
	s           *Schedule
	name        string
	description string
	run         func(ctx context.Context) error
	expr        [5]string
	loc         *time.Location
	filters     []func(ctx context.Context) bool
	rejects     []func(ctx context.Context) bool
	overlap     time.Duration // > 0: don't start while the previous run is going
	oneServer   bool
	inDowntime  bool
	before      []func(ctx context.Context)
	after       []func(ctx context.Context, err error)
	err         error // a bad frequency, reported when the schedule runs
}

// Schedule holds the tasks.
type Schedule struct {
	tasks   []*Task
	command func(ctx context.Context, args []string) error
	cache   func() *cache.Repository
	queue   func() *queue.Manager
	logger  *slog.Logger
	loc     *time.Location
	paused  func() bool
}

// PauseWhen skips tasks while fn reports true, such as while the app is in
// maintenance mode; tasks marked EvenInMaintenanceMode still run.
func (s *Schedule) PauseWhen(fn func() bool) { s.paused = fn }

// Option configures a Schedule.
type Option func(*Schedule)

// WithCommandRunner runs console commands for Command tasks (the foundation
// passes the app's console).
func WithCommandRunner(fn func(ctx context.Context, args []string) error) Option {
	return func(s *Schedule) { s.command = fn }
}

// WithCache sets the cache whose locks WithoutOverlapping and OnOneServer use
// (default: the cache package's default repository). Use a shared store, such
// as Redis or the database, when several servers run the schedule.
func WithCache(fn func() *cache.Repository) Option { return func(s *Schedule) { s.cache = fn } }

// WithQueue sets the queue Job tasks are dispatched on (default: the queue
// package's default manager).
func WithQueue(fn func() *queue.Manager) Option { return func(s *Schedule) { s.queue = fn } }

// WithLogger sets the logger (default: slog.Default() at the time of logging).
func WithLogger(l *slog.Logger) Option { return func(s *Schedule) { s.logger = l } }

// WithLocation sets the default time zone of tasks (default time.Local).
func WithLocation(loc *time.Location) Option { return func(s *Schedule) { s.loc = loc } }

// New returns an empty schedule.
func New(opts ...Option) *Schedule {
	s := &Schedule{cache: cache.Default, queue: queue.Default, loc: time.Local}
	for _, o := range opts {
		o(s)
	}
	return s
}

func (s *Schedule) log() *slog.Logger {
	if s.logger != nil {
		return s.logger
	}
	return slog.Default()
}

func (s *Schedule) add(name string, fn func(ctx context.Context) error) *Task {
	t := &Task{s: s, name: name, run: fn, expr: [5]string{"*", "*", "*", "*", "*"}}
	s.tasks = append(s.tasks, t)
	return t
}

// Call schedules a function; name identifies it in logs, locks and
// schedule:list.
func (s *Schedule) Call(name string, fn func(ctx context.Context) error) *Task {
	return s.add(name, fn)
}

// Command schedules one of the app's console commands, such as
// "reports:send --force".
func (s *Schedule) Command(line string) *Task {
	args := strings.Fields(line)
	return s.add(line, func(ctx context.Context) error {
		if s.command == nil {
			return errors.New("schedule: no command runner; use schedule.WithCommandRunner")
		}
		return s.command(ctx, args)
	})
}

// Job schedules dispatching a queued job.
func (s *Schedule) Job(job queue.Job, opts ...queue.Option) *Task {
	return s.add(queue.NameOf(job), func(ctx context.Context) error {
		return s.queue().Dispatch(ctx, job, opts...)
	})
}

// Tasks returns the scheduled tasks.
func (s *Schedule) Tasks() []*Task { return s.tasks }

// ---- frequency ---------------------------------------------------------------------

// Name returns the task's name.
func (t *Task) Name() string { return t.name }

// Describe sets a description, shown by schedule:list.
func (t *Task) Describe(text string) *Task { t.description = text; return t }

// Description returns the description.
func (t *Task) Description() string { return t.description }

// Expression returns the task's cron expression.
func (t *Task) Expression() string { return strings.Join(t.expr[:], " ") }

// Cron sets the timetable from a cron expression.
func (t *Task) Cron(expr string) *Task {
	f := strings.Fields(expr)
	if len(f) != 5 {
		t.err = fmt.Errorf("schedule: %s: cron expression %q needs 5 fields", t.name, expr)
		return t
	}
	copy(t.expr[:], f)
	return t
}

func (t *Task) set(pos int, v string) *Task { t.expr[pos] = v; return t }

// EveryMinute runs the task every minute (the default).
func (t *Task) EveryMinute() *Task { return t.set(0, "*") }

// EveryTwoMinutes runs the task every 2 minutes.
func (t *Task) EveryTwoMinutes() *Task { return t.set(0, "*/2") }

// EveryFiveMinutes runs the task every 5 minutes.
func (t *Task) EveryFiveMinutes() *Task { return t.set(0, "*/5") }

// EveryTenMinutes runs the task every 10 minutes.
func (t *Task) EveryTenMinutes() *Task { return t.set(0, "*/10") }

// EveryFifteenMinutes runs the task every 15 minutes.
func (t *Task) EveryFifteenMinutes() *Task { return t.set(0, "*/15") }

// EveryThirtyMinutes runs the task every 30 minutes.
func (t *Task) EveryThirtyMinutes() *Task { return t.set(0, "*/30") }

// EveryMinutes runs the task every n minutes (n divides 60).
func (t *Task) EveryMinutes(n int) *Task { return t.set(0, "*/"+strconv.Itoa(n)) }

// Hourly runs the task at the start of every hour.
func (t *Task) Hourly() *Task { return t.set(0, "0") }

// HourlyAt runs the task every hour at these minutes past.
func (t *Task) HourlyAt(minutes ...int) *Task { return t.set(0, joinInts(minutes)) }

// EveryHours runs the task every n hours, on the hour.
func (t *Task) EveryHours(n int) *Task { return t.set(0, "0").set(1, "*/"+strconv.Itoa(n)) }

// Daily runs the task at midnight.
func (t *Task) Daily() *Task { return t.set(0, "0").set(1, "0") }

// At sets the time of day, "13:00" or "9:30", keeping the days.
func (t *Task) At(clock string) *Task {
	h, m, err := parseClock(clock)
	if err != nil {
		t.err = fmt.Errorf("schedule: %s: %w", t.name, err)
		return t
	}
	return t.set(0, strconv.Itoa(m)).set(1, strconv.Itoa(h))
}

// DailyAt runs the task every day at a time, "13:00".
func (t *Task) DailyAt(clock string) *Task { return t.Daily().At(clock) }

// TwiceDaily runs the task at two hours of the day, on the hour.
func (t *Task) TwiceDaily(first, second int) *Task {
	return t.set(0, "0").set(1, joinInts([]int{first, second}))
}

// Weekly runs the task on Sundays at midnight.
func (t *Task) Weekly() *Task { return t.Daily().set(4, "0") }

// WeeklyOn runs the task on a weekday at a time.
func (t *Task) WeeklyOn(day time.Weekday, clock string) *Task {
	return t.Daily().At(clock).set(4, strconv.Itoa(int(day)))
}

// Monthly runs the task on the first of the month at midnight.
func (t *Task) Monthly() *Task { return t.Daily().set(2, "1") }

// MonthlyOn runs the task on a day of the month at a time.
func (t *Task) MonthlyOn(day int, clock string) *Task {
	return t.Daily().At(clock).set(2, strconv.Itoa(day))
}

// Quarterly runs the task on the first day of each quarter at midnight.
func (t *Task) Quarterly() *Task { return t.Monthly().set(3, "1,4,7,10") }

// Yearly runs the task on January 1st at midnight.
func (t *Task) Yearly() *Task { return t.Monthly().set(3, "1") }

// Days limits the task to weekdays.
func (t *Task) Days(days ...time.Weekday) *Task {
	n := make([]int, len(days))
	for i, d := range days {
		n[i] = int(d)
	}
	return t.set(4, joinInts(n))
}

// Weekdays limits the task to Monday to Friday.
func (t *Task) Weekdays() *Task { return t.set(4, "1-5") }

// Weekends limits the task to Saturday and Sunday.
func (t *Task) Weekends() *Task { return t.set(4, "0,6") }

// Mondays limits the task to Mondays (and so on for the other days).
func (t *Task) Mondays() *Task { return t.Days(time.Monday) }

// Tuesdays limits the task to Tuesdays.
func (t *Task) Tuesdays() *Task { return t.Days(time.Tuesday) }

// Wednesdays limits the task to Wednesdays.
func (t *Task) Wednesdays() *Task { return t.Days(time.Wednesday) }

// Thursdays limits the task to Thursdays.
func (t *Task) Thursdays() *Task { return t.Days(time.Thursday) }

// Fridays limits the task to Fridays.
func (t *Task) Fridays() *Task { return t.Days(time.Friday) }

// Saturdays limits the task to Saturdays.
func (t *Task) Saturdays() *Task { return t.Days(time.Saturday) }

// Sundays limits the task to Sundays.
func (t *Task) Sundays() *Task { return t.Days(time.Sunday) }

// Between runs the task only between two times of day ("08:00", "17:00").
func (t *Task) Between(start, end string) *Task { return t.window(start, end, true) }

// UnlessBetween skips the task between two times of day.
func (t *Task) UnlessBetween(start, end string) *Task { return t.window(start, end, false) }

func (t *Task) window(start, end string, inside bool) *Task {
	sh, sm, err1 := parseClock(start)
	eh, em, err2 := parseClock(end)
	if err := errors.Join(err1, err2); err != nil {
		t.err = fmt.Errorf("schedule: %s: %w", t.name, err)
		return t
	}
	from, to := sh*60+sm, eh*60+em
	t.filters = append(t.filters, func(ctx context.Context) bool {
		now := nowFrom(ctx).In(t.location())
		m := now.Hour()*60 + now.Minute()
		in := from <= m && m <= to
		if from > to { // across midnight: 22:00-06:00
			in = m >= from || m <= to
		}
		return in == inside
	})
	return t
}

// Timezone evaluates the timetable in a time zone, such as "Europe/Paris".
func (t *Task) Timezone(name string) *Task {
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.err = fmt.Errorf("schedule: %s: %w", t.name, err)
		return t
	}
	t.loc = loc
	return t
}

// When runs the task only if fn reports true at the due time.
func (t *Task) When(fn func(ctx context.Context) bool) *Task {
	t.filters = append(t.filters, fn)
	return t
}

// Skip skips the task when fn reports true.
func (t *Task) Skip(fn func(ctx context.Context) bool) *Task {
	t.rejects = append(t.rejects, fn)
	return t
}

// WithoutOverlapping skips a run while the previous one is still going. The
// lock expires after ttl (default 24h) in case a run dies without releasing it.
func (t *Task) WithoutOverlapping(ttl ...time.Duration) *Task {
	t.overlap = 24 * time.Hour
	if len(ttl) > 0 && ttl[0] > 0 {
		t.overlap = ttl[0]
	}
	return t
}

// OnOneServer runs the task on one server only when several run the schedule.
// It needs a cache store the servers share.
func (t *Task) OnOneServer() *Task { t.oneServer = true; return t }

// EvenInMaintenanceMode runs the task while the schedule is paused for
// maintenance (backups, for example).
func (t *Task) EvenInMaintenanceMode() *Task { t.inDowntime = true; return t }

// Before runs fn before the task.
func (t *Task) Before(fn func(ctx context.Context)) *Task { t.before = append(t.before, fn); return t }

// After runs fn after the task, with its error.
func (t *Task) After(fn func(ctx context.Context, err error)) *Task {
	t.after = append(t.after, fn)
	return t
}

// OnSuccess runs fn after a successful run.
func (t *Task) OnSuccess(fn func(ctx context.Context)) *Task {
	return t.After(func(ctx context.Context, err error) {
		if err == nil {
			fn(ctx)
		}
	})
}

// OnFailure runs fn after a failed run.
func (t *Task) OnFailure(fn func(ctx context.Context, err error)) *Task {
	return t.After(func(ctx context.Context, err error) {
		if err != nil {
			fn(ctx, err)
		}
	})
}

func (t *Task) location() *time.Location {
	if t.loc != nil {
		return t.loc
	}
	return t.s.loc
}

// Next returns the task's next due time after now.
func (t *Task) Next(now time.Time) (time.Time, error) {
	if t.err != nil {
		return time.Time{}, t.err
	}
	c, err := ParseCron(t.Expression())
	if err != nil {
		return time.Time{}, err
	}
	return c.Next(now.In(t.location())), nil
}

// Due reports whether the task runs at now (its minute), filters included.
func (t *Task) Due(ctx context.Context, now time.Time) (bool, error) {
	if t.err != nil {
		return false, t.err
	}
	c, err := ParseCron(t.Expression())
	if err != nil {
		return false, fmt.Errorf("schedule: %s: %w", t.name, err)
	}
	if !c.Matches(now.In(t.location())) {
		return false, nil
	}
	ctx = context.WithValue(ctx, nowKey{}, now)
	for _, f := range t.filters {
		if !f(ctx) {
			return false, nil
		}
	}
	for _, r := range t.rejects {
		if r(ctx) {
			return false, nil
		}
	}
	return true, nil
}

type nowKey struct{}

func nowFrom(ctx context.Context) time.Time {
	if t, ok := ctx.Value(nowKey{}).(time.Time); ok {
		return t
	}
	return clock.Now()
}

func parseClock(s string) (int, int, error) {
	h, m, ok := strings.Cut(s, ":")
	hour, err1 := strconv.Atoi(h)
	minute, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("%q is not a time of day like 13:00", s)
	}
	return hour, minute, nil
}

func joinInts(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ",")
}

// ---- running -----------------------------------------------------------------------------

// Result is the outcome of one task run.
type Result struct {
	Task     *Task
	Err      error
	Skipped  string // why it didn't run ("" if it ran)
	Duration time.Duration
}

// RunDue runs the tasks due at now, concurrently, and waits for them.
func (s *Schedule) RunDue(ctx context.Context, now time.Time) []Result {
	now = now.Truncate(time.Minute)
	var due []*Task
	var results []Result
	for _, t := range s.tasks {
		ok, err := t.Due(ctx, now)
		if err != nil {
			s.log().Error("schedule: bad task", "task", t.name, "error", err)
			results = append(results, Result{Task: t, Err: err, Skipped: "invalid"})
			continue
		}
		if ok {
			due = append(due, t)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, t := range due {
		if s.paused != nil && !t.inDowntime && s.paused() {
			results = append(results, Result{Task: t, Skipped: "maintenance mode"})
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := s.runTask(ctx, t, now)
			mu.Lock()
			results = append(results, r)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results
}

// Run runs one task now (schedule:test), ignoring its timetable and
// OnOneServer, but not WithoutOverlapping.
func (s *Schedule) Run(ctx context.Context, t *Task) Result {
	return s.runTask(ctx, t, clock.Now().Truncate(time.Minute), true)
}

func (s *Schedule) runTask(ctx context.Context, t *Task, now time.Time, manual ...bool) Result {
	log := s.log().With("task", t.name)
	if t.oneServer && len(manual) == 0 {
		key := "schedule:once:" + t.name + ":" + now.UTC().Format("200601021504")
		ok, err := s.cache().Add(ctx, key, true, time.Hour)
		if err != nil {
			log.Error("schedule: taking the one-server lock failed", "error", err)
			return Result{Task: t, Err: err, Skipped: "lock error"}
		}
		if !ok {
			return Result{Task: t, Skipped: "running on another server"}
		}
	}
	if t.overlap > 0 {
		lock := s.cache().Lock("schedule:overlap:"+t.name, t.overlap)
		ok, err := lock.Get(ctx)
		if err != nil {
			log.Error("schedule: taking the overlap lock failed", "error", err)
			return Result{Task: t, Err: err, Skipped: "lock error"}
		}
		if !ok {
			log.Info("schedule: still running from before; skipped")
			return Result{Task: t, Skipped: "still running"}
		}
		defer func() { _, _ = lock.Release(context.WithoutCancel(ctx)) }()
	}
	for _, fn := range t.before {
		fn(ctx)
	}
	start := time.Now()
	err := func() (err error) {
		defer func() {
			if v := recover(); v != nil {
				err = fmt.Errorf("schedule: %s panicked: %v", t.name, v)
			}
		}()
		return t.run(ctx)
	}()
	d := time.Since(start)
	for _, fn := range t.after {
		fn(ctx, err)
	}
	if err != nil {
		log.Error("schedule: task failed", "error", err, "duration", d.Round(time.Millisecond))
	} else {
		log.Info("schedule: task done", "duration", d.Round(time.Millisecond))
	}
	return Result{Task: t, Err: err, Duration: d}
}

// Work runs the schedule until ctx is cancelled: at the start of every minute
// it runs the due tasks, without waiting for slow ones before the next
// minute. On cancellation it waits for running tasks.
func (s *Schedule) Work(ctx context.Context) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		t := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.RunDue(context.WithoutCancel(ctx), next)
		}()
	}
}
