# Queues

Queues run slow work in the background, so requests stay fast: sending email,
resizing images, calling other services, generating reports.

## Jobs

A job is a struct with a `Handle` method. `cogwheel make:job SendWelcomeEmail`
creates one in `app/jobs` and registers it in `app/jobs/jobs.go`:

```go
type SendWelcomeEmail struct {
	UserID int64 `json:"user_id"`
}

func (j *SendWelcomeEmail) Handle(ctx context.Context) error {
	user, err := models.Users.Find(ctx, j.UserID)
	if err != nil {
		return err
	}
	return mail.Send(ctx, mailables.Welcome(user))
}
```

The job's exported fields are stored as JSON, so keep them to IDs and plain
values and load models in `Handle`. Workers find job types by name, so every job
type must be registered (`queue.Register`); new projects register the types
listed in `app/jobs/jobs.go` at startup.

## Dispatching

```go
err := queue.Dispatch(ctx, &jobs.SendWelcomeEmail{UserID: user.ID})

queue.Dispatch(ctx, job, queue.OnQueue("emails"))
queue.Dispatch(ctx, job, queue.Delay(10*time.Minute))
queue.Dispatch(ctx, job, queue.At(tomorrowAt9))
queue.Dispatch(ctx, job, queue.OnConnection("redis"))

queue.DispatchSync(ctx, job) // run now, in this goroutine
```

## Running workers

```bash
cogwheel queue:work
cogwheel queue:work --queue=high,default --concurrency=4
cogwheel queue:work redis --tries=3 --backoff=10,60,300 --timeout=120
```

| Option | Default | |
|---|---|---|
| `connection` | `QUEUE_CONNECTION` | which connection to work |
| `--queue` | the connection's queue | queues in priority order: a worker takes from the first one with a job |
| `--concurrency` | 1 | jobs run at once by this process |
| `--sleep` | 1 | seconds to wait when the queues are empty |
| `--tries`, `--timeout`, `--backoff` | 1, 60, none | for jobs that don't set their own |
| `--max-jobs`, `--max-time` | no limit | stop after that many jobs or seconds, for a process manager to restart |
| `--stop-when-empty` | | stop once the queues are empty |

On Ctrl+C or SIGTERM the worker stops taking jobs and waits for the running
ones to finish, so deploys don't cut jobs off. Run workers under a process
manager (systemd, Supervisor, a container platform) so they restart after a
crash or a deploy. `cogwheel dev` starts one for you.

## Connections

`config/queue.go` lists the connections; `QUEUE_CONNECTION` picks the default:

| Driver | |
|---|---|
| `database` (default) | a `jobs` table; new projects create it (`cogwheel make:queue-table` for older ones). Workers take jobs with `SELECT ... FOR UPDATE SKIP LOCKED` on PostgreSQL and MySQL |
| `redis` | [Redis](redis.md) lists, with sorted sets for delayed and reserved jobs |
| `sync` | runs jobs as they are dispatched; `Dispatch` returns the job's error. For tests and local scripts |
| `memory` | this process only; jobs are lost on restart |

`RetryAfter` (default 90 seconds) is how long a job may stay reserved before
another worker takes it, assuming its worker died. Keep job timeouts shorter.

## Retries and failures

```go
func (j *SendWelcomeEmail) Tries() int                 { return 3 }
func (j *SendWelcomeEmail) Backoff() []time.Duration   { return []time.Duration{10 * time.Second, time.Minute} }
func (j *SendWelcomeEmail) Timeout() time.Duration     { return 30 * time.Second }
func (j *SendWelcomeEmail) Failed(ctx context.Context, err error) { /* alert someone */ }
```

- Returning an error retries the job after the backoff delay, until it has run
  `Tries` times.
- `return queue.Fail(err)` fails at once, with no retries (bad input won't get
  better).
- `return queue.Release(30*time.Second)` puts the job back to run later, for
  example when an API rate-limits you. It counts as an attempt.
- A panic is a failure, with its stack trace kept.
- A job that runs past its timeout fails. Its context is cancelled at the
  timeout, so `Handle` must pass it to whatever it waits on and return when it
  is done.
- `queue.Current(ctx)` tells a job its attempt number, queue and batch.

Jobs that fail for good go to the `failed_jobs` table:

```bash
cogwheel queue:failed            # list them
cogwheel queue:retry 5f3c...     # push one back (or: all)
cogwheel queue:forget 5f3c...    # delete one
cogwheel queue:flush             # delete them all
cogwheel queue:clear --queue=emails   # delete the jobs waiting on a queue
```

## Chains

A chain runs jobs one after another; a failure stops it:

```go
err := queue.Chain(
	&jobs.ProcessUpload{ID: id},
	&jobs.GenerateThumbnails{ID: id},
	&jobs.NotifyUploader{ID: id},
).OnQueue("uploads").Dispatch(ctx)
```

## Batches

A batch runs jobs in parallel and tracks them together. Its callbacks are jobs
too, since they run on a worker:

```go
batch, err := queue.Batch(importJobs...).
	Name("import customers").
	Then(&jobs.ImportFinished{ImportID: id}).  // every job succeeded
	Catch(&jobs.ImportFailed{ImportID: id}).   // the first job failed
	Finally(&jobs.CleanUpImport{ImportID: id}).// every job has run
	Dispatch(ctx)

b, err := queue.FindBatch(ctx, batch.ID)
b.Progress()   // percent
b.Finished()   // every job succeeded
b.Cancelled()
```

By default the first failure cancels the batch and its remaining jobs are
skipped; `AllowFailures()` keeps it going. Batches are stored in the
`job_batches` table.

## Custom drivers

A driver implements `queue.Driver` (`Push`, `Pop`, `Ack`, `Release`, `Size`,
`Clear`). Check it with the suite the built-in drivers pass:

```go
func TestMyDriver(t *testing.T) { queuetest.Run(t, NewMyDriver(queuetest.RetryAfter)) }
```
