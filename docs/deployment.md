# Deployment

A Torque app deploys as one static binary: `torque build` compiles it with
views, assets, translations and migrations embedded, so a server needs nothing
else, not even Go.

## Maintenance mode

Take the app down while you migrate or upgrade:

```bash
torque down --secret=let-me-in --retry=60
# ... deploy, migrate ...
torque up
```

While it's down, every request gets a `503` page (or JSON for API clients),
with `Retry-After` when `--retry` is given. Visiting `/let-me-in` sets a cookie
that lets you use the app as usual, to check it before bringing it up. The
state lives in `storage/framework/down`, so every process sharing the storage
directory goes down within a second, and it survives restarts.

| Option | |
|---|---|
| `--secret=` | a path that lets you in (stored hashed) |
| `--retry=` | seconds for `Retry-After` |
| `--refresh=` | seconds after which browsers reload the page |
| `--redirect=` | send browsers there instead (a status page) |
| `--status=503` | the status code |
| `--message=` | the text on the page |
| `--except=` | path prefixes that keep working (repeatable; `/health` always does) |

Meanwhile:

- `/health` keeps answering `200` and `/ready` answers `503`, so load balancers
  drain the app without restarting it.
- Queue workers stop taking jobs (`queue:work --force` keeps going) and pick up
  where they left off after `up`.
- Scheduled tasks are skipped, except those marked
  `.EvenInMaintenanceMode()`, such as backups.

Customize the page with `resources/views/errors/503.html`, like other error
pages. In code, `app.IsDownForMaintenance()`, `app.Down(...)` and `app.Up()`
do the same.
