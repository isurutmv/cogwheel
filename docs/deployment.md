# Deployment

A Cogwheel app deploys as one static binary: `cogwheel build` compiles it with
views, assets, translations and migrations embedded, so a server needs nothing
else, not even Go.

## The binary

```bash
cogwheel build                 # bin/<name>: static, stripped, everything embedded
cogwheel build -o dist/app     # elsewhere
```

It needs only its `.env` (or environment variables), a writable `storage/`
directory and, with SQLite, a writable `database/` directory. Before the first
start, and after each deploy with new migrations:

```bash
./app migrate --force
```

A production checklist:

- `APP_ENV=production`, `APP_DEBUG=false` and a secret `APP_KEY` (`cogwheel key:generate --show`)
- `APP_URL` set to the public address (it makes links in emails absolute)
- `TRUST_PROXY=true` only behind a proxy you control, so client IPs come from `X-Forwarded-For`
- a queue worker (`queue:work`) unless `QUEUE_CONNECTION=sync`, and one scheduler (`schedule:work`)
- `LOG_CHANNEL=stderr` where a supervisor collects output (systemd, Docker)
- metrics and tracing if you use them ([observability](observability.md))

## Docker

```bash
cogwheel make:docker
docker build -t blog .
docker run -p 8000:8000 --env-file .env -v blog-storage:/srv/storage blog
```

`make:docker` writes a multi-stage `Dockerfile` and a `.dockerignore`:

1. with Vite, a Node stage builds the frontend assets
2. a Go stage generates templ components (when the project has them) and
   builds a static binary
3. the final image is distroless: the binary, empty `storage/` and `database/`
   directories, no shell, running as an unprivileged user; about 30 MB

The image serves on port 8000 in production mode. Run other commands through
it: `docker run --env-file .env blog migrate --force`, `... queue:work`,
`... schedule:work`. Mount volumes for `/srv/storage` (uploads, the
maintenance flag) and, with SQLite, `/srv/database`. Point the container's
health check, or your orchestrator's probes, at `/health` and `/ready`.

## systemd

```bash
cogwheel make:systemd --user=www-data --dir=/srv/blog
```

writes three units in `deploy/systemd/`: the web server, queue workers and the
scheduler, with the usual hardening (no new privileges, a read-only system
apart from `storage/` and `database/`). Copy them to `/etc/systemd/system/`,
then `systemctl enable --now blog blog-worker blog-scheduler`.

## Restarting without downtime

Send the server `SIGHUP` (`systemctl reload blog` does) and it restarts without
refusing a single connection:

1. it starts the binary again (the new build, if you replaced it), handing it
   the listening socket
2. once the new process is serving, the old one stops accepting connections and
   finishes the requests it has (up to `ShutdownTimeout`)
3. under systemd (`Type=notify`) it reports the new main PID

If the new process fails to start, the old one keeps serving and logs why. So a
deploy is:

```bash
scp bin/blog server:/srv/blog/app.new
ssh server 'cd /srv/blog && mv app.new app && ./app migrate --force && sudo systemctl reload blog && sudo systemctl restart blog-worker'
```

Replace the binary with `mv`, not by copying over it, so the running process
keeps its file. Workers restart rather than reload: on `SIGTERM` they stop
taking jobs and finish the ones they are running. The server also accepts a
socket from systemd socket activation (`LISTEN_FDS`). Restarts need Unix; on
Windows, restart the service.

## Maintenance mode

Take the app down while you migrate or upgrade:

```bash
cogwheel down --secret=let-me-in --retry=60
# ... deploy, migrate ...
cogwheel up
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
