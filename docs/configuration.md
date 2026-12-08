# Configuration

Cogwheel reads settings from environment variables, optionally loaded from a `.env` file,
into **typed Go structs**. Config errors are caught by the compiler, not at runtime.

## .env files

```go
import "github.com/isurutmv/cogwheel/env"

func main() {
	_ = env.Load() // reads .env if present; a missing file is not fatal
	...
}
```

Variables already set in the process environment always win, so values injected by
your hosting platform are never overwritten. Use `env.Overload()` to let the file win,
or `env.Load(".env", ".env.local")` for several files.

Syntax:

```bash
# Comments and blank lines are ignored
APP_NAME=Cogwheel
export APP_ENV=local                 # "export" is optional; inline comments need " #"
APP_URL="http://localhost:${PORT:-8000}"   # ${VAR}, $VAR and ${VAR:-default}
GREETING="line one\nline two"        # escapes in double quotes: \n \t \r \" \\ \$
RAW='no $expansion or \n escapes'    # single quotes are literal
PRIVATE_KEY="-----BEGIN KEY-----
multi-line values work in quotes
-----END KEY-----"
```

Commit a `.env.example`; never commit `.env`.

## Typed getters

| Function | Notes |
|---|---|
| `env.String(key, def)` | `def` only when unset; an empty value is returned as "" |
| `env.Bool(key, def)` | `1/true/yes/on`, `0/false/no/off`, case-insensitive |
| `env.Int`, `env.Int64`, `env.Float` | `def` when unset or invalid |
| `env.Duration(key, def)` | `"1h30m"`, `"250ms"`, or bare seconds (`"30"`) |
| `env.Strings(key, def)` | comma-separated, trimmed, empty entries dropped |
| `env.Get(key)` | value and whether it is set |
| `env.Must(key)` | panics when unset: for settings the app can't run without |

## Application config

```go
// config/app.go
func App() foundation.Config {
	return foundation.Config{
		Name:  env.String("APP_NAME", "Cogwheel"),
		Env:   env.String("APP_ENV", "production"),
		Debug: env.Bool("APP_DEBUG", false),
		URL:   env.String("APP_URL", "http://localhost:8000"),
		Key:   env.String("APP_KEY", ""),
		Server: foundation.ServerConfig{
			Addr:       env.String("APP_ADDR", ":8000"),
			TrustProxy: env.Bool("TRUST_PROXY", false),
		},
		Log: config.Logging(), // see logging.md
	}
}
```

Defaults are safe when a value is missing:

| Setting | Default |
|---|---|
| `Env` | `"production"` |
| `Debug` | `false` |
| `Server.Addr` | `":8000"` |
| `Server.ReadHeaderTimeout` | 10s (protects against slow-loris attacks) |
| `Server.ReadTimeout` | 60s |
| `Server.WriteTimeout` | none, so streaming works; use `middleware.Timeout` per route |
| `Server.IdleTimeout` | 120s |
| `Server.ShutdownTimeout` | 30s for in-flight requests to finish |
| `Server.MaxHeaderBytes` | 1 MiB |
| `Log` | stderr: colored console at debug level when `Debug`, JSON at info otherwise |

HTTPS is enabled by setting `Server.TLSCertFile` and `Server.TLSKeyFile`.

Your own settings follow the same pattern: a struct, a function that fills it from
`env`, and a container binding so other services can receive it.
