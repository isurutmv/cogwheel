# The dashboard

In development, `/_cogwheel/dashboard` shows what your application has been
doing, in the spirit of Laravel Telescope:

| Tab | Shows |
|---|---|
| Requests | method, path, status, time, how many queries each ran, and which user made it |
| Queries | every SQL statement with its bindings and duration; slow ones highlighted |
| Jobs | jobs that ran, on a worker or a sync connection, and why the failed ones failed |
| Mail | messages handed to a mailer (the full messages are in the [mail preview](mail.md#previewing-mail-locally)) |
| Logs | log records at every level, including those your log channel filters out |
| Cache | hits, misses, writes and deletes |

`cogwheel dev` prints its address. Click a request to see everything that
happened while it ran: its queries, log records, cache operations, mail and
jobs, its headers (cookies and tokens hidden) and its error.

## N+1 queries

When the same query runs five times or more in one request, the request is
flagged **N+1** and its page shows the query and how often it ran. That usually
means a loop loading a relation one row at a time:

```go
posts, _ := models.Posts.Query().Get(c)
for _, p := range posts {
	author, _ := models.Users.Find(c, p.UserID) // one query per post
}
```

Load the relation with the query instead: `models.Posts.Query().With(models.Posts.Author).Get(c)`.

## Where it runs

New projects install it in `InfrastructureServiceProvider.Boot` when
`APP_ENV=local`, so it never runs in production or in tests. Entries are kept in
memory and in `storage/framework/devtools/entries.jsonl`, so they survive the
restarts `cogwheel dev` makes on every change; **Clear** empties both. The newest
300 requests, jobs and messages are kept, and four times as many queries, log
records and cache operations.

```go
devtools.Install(app, devtools.Config{
	Dir:       app.StoragePath("framework", "devtools"),
	NPlusOne:  5,                      // repeats that flag a request
	SlowQuery: 100 * time.Millisecond,
	Ignore:    []string{"/healthz"},   // paths not to record
})
```

The dashboard has no login: install it only where the only visitor is you.

## How it works

It uses hooks other tools can use too: a global middleware for requests,
`database.Manager.Listen` for queries (each `QueryEvent` carries the context it
ran with, which ties it to its request or job), `queue.Manager.OnJob`,
`mail.Manager.Observe`, `logging.Manager.Tap` and `cache.Observe`.
