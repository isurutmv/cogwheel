# Logging

Cogwheel logs through the standard library's `log/slog`. Channels define where records go
and how they look, in the spirit of Laravel's logging config.

```go
logging.Config{
	Default: "stack",
	Channels: map[string]logging.Channel{
		"stack":  {Driver: "stack", Channels: []string{"stderr", "daily"}},
		"stderr": {Driver: "stderr", Format: "console", Level: env.String("LOG_LEVEL", "debug")},
		"daily":  {Driver: "daily", Path: "storage/logs/cogwheel.log", Days: 14, Level: "info"},
		"audit":  {Driver: "file", Path: "storage/logs/audit.log", Format: "json"},
	},
}
```

| Driver | Writes to |
|---|---|
| `stderr`, `stdout` | the terminal or container logs |
| `file` | one file, appended |
| `daily` | one file per day (`cogwheel-2026-12-04.log`), keeping `Days` files (0 keeps all) |
| `stack` | several channels at once, each with its own level and format |
| `null` | nowhere |

| Format | Looks like |
|---|---|
| `console` (default for stderr/stdout) | `14:03:07.512 INFO  GET /users status=200 duration=1.2ms` (colored on a terminal; respects `NO_COLOR`) |
| `text` | slog's `key=value` format |
| `json` (default for files) | one JSON object per line, for log aggregation |

Levels: `debug`, `info`, `notice`, `warning`, `error`, `critical`, `alert`, `emergency`
(the last three map to slog's error level).

## Using loggers

After boot, the default channel is also `slog.Default()`, so plain `slog.Info(...)`
works everywhere.

```go
app.Logger().Info("order shipped", "order_id", order.ID)
c.Logger().Warn("slow query", "ms", elapsed.Milliseconds()) // inside a handler

audit, err := app.Logs().Channel("audit")
audit.Info("role changed", "user", u.ID, "role", "admin")
```

The application closes log files during graceful shutdown.
