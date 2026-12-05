# Task scheduling

The scheduler runs tasks on a timetable you write in Go, so one cron entry
replaces a crontab full of commands. New projects schedule tasks in
`routes/console.go`:

```go
func Schedule(s *schedule.Schedule) {
	s.Command("reports:send --format=pdf").Weekdays().At("08:00")
	s.Job(&jobs.PruneExpiredUploads{}).Hourly()
	s.Call("refresh exchange rates", rates.Refresh).EveryFifteenMinutes().WithoutOverlapping()
}
```

| Task | Runs |
|---|---|
| `s.Command("reports:send --force")` | one of the app's console commands |
| `s.Job(&jobs.X{}, queue.OnQueue("low"))` | dispatches a queued job |
| `s.Call("name", func(ctx context.Context) error {...})` | a function; the name shows in logs and `schedule:list` |

## Running the scheduler

On a server, call `schedule:run` every minute from cron; it runs the tasks due
that minute and exits:

```cron
* * * * * cd /srv/app && ./app schedule:run >> /dev/null 2>&1
```

Or keep `./app schedule:work` running, for example in a container: it runs the
due tasks at the start of every minute and stops cleanly on SIGTERM, waiting
for running tasks. Due tasks run at the same time, each in its own goroutine.

```bash
./app schedule:list                  # tasks, cron expressions, next runs
./app schedule:test "reports:send --format=pdf"   # run one now
```

## Frequencies

```go
.EveryMinute()                  // the default
.EveryFiveMinutes()             // also Two, Ten, Fifteen, Thirty; EveryMinutes(n)
.Hourly()   .HourlyAt(15, 45)   .EveryHours(6)
.Daily()    .DailyAt("13:30")   .TwiceDaily(1, 13)
.Weekly()   .WeeklyOn(time.Monday, "8:00")
.Monthly()  .MonthlyOn(4, "15:00")
.Quarterly() .Yearly()
.Cron("*/10 9-17 * * MON-FRI")  // any cron expression
```

Narrow them down:

```go
.Weekdays() .Weekends() .Mondays() ... .Sundays() .Days(time.Monday, time.Thursday)
.At("09:30")                    // time of day, keeping the days
.Between("09:00", "17:00")      .UnlessBetween("23:00", "04:00")
.Timezone("America/New_York")   // default: the server's time zone
.When(func(ctx context.Context) bool { return featureEnabled(ctx) })
.Skip(func(ctx context.Context) bool { return maintenance.On() })
```

For example, `s.Command("reports:send").Weekdays().At("08:00")`.

## Overlaps and several servers

```go
.WithoutOverlapping()   // skip a run while the previous one is still going
.OnOneServer()          // when several servers run the schedule, only one runs the task
```

Both use [cache](cache.md) locks. With more than one server, use a store they
share (Redis or the database) as the default cache.

## Hooks

```go
s.Command("backup:run").Daily().
	Before(func(ctx context.Context) { ... }).
	OnSuccess(func(ctx context.Context) { ... }).
	OnFailure(func(ctx context.Context, err error) { alert(err) })
```

Every run is logged with its duration; failures and panics are logged as
errors and make `schedule:run` exit with a non-zero status.
