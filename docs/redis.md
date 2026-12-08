# Redis

The `redis` package is a small Redis client. The framework's Redis drivers
(cache, queues, sessions, rate limits) use it, and so can your code. It needs
nothing outside the standard library.

## Connecting

```go
c, err := redis.New(redis.Config{URL: "redis://localhost:6379/0"})
```

| Field | Default | |
|---|---|---|
| `URL` | | `redis://user:password@host:6379/2`; `rediss://` for TLS. Fills the fields below |
| `Host`, `Port` | `127.0.0.1`, `6379` | |
| `Username`, `Password` | | `AUTH`, with an ACL user on Redis 6+ |
| `DB` | 0 | selected on connect |
| `TLS` | | a `*tls.Config`; `rediss://` sets one |
| `PoolSize` | 10 | most open connections |
| `DialTimeout`, `ReadTimeout`, `WriteTimeout` | 5s | per command, plus any blocking time |
| `IdleTimeout` | 5m | idle connections older than this are closed |
| `Prefix` | | prepended to keys by the framework's drivers, so apps can share a server |

The client connects on first use and is safe for concurrent use. Cluster and
Sentinel are not supported.

New projects read `REDIS_URL` (or `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD`,
`REDIS_DB`) in `config/redis.go` and keep named connections in a
`*redis.Manager`: `manager.Connection("")` returns the default one.

## Commands

```go
err := c.Set(ctx, "greeting", "hello", time.Minute) // 0: no expiry
v, err := c.Get(ctx, "greeting")                    // redis.ErrNil when missing
ok, err := c.SetNX(ctx, "lock", "me", 10*time.Second)
n, err := c.IncrBy(ctx, "visits", 1)
n, err = c.Del(ctx, "a", "b")
ttl, err := c.TTL(ctx, "greeting")                  // -1: no expiry
keys, err := c.Scan(ctx, "cache:*")                 // iterates with SCAN
```

Anything else goes through `Do`, with converters for the reply:

```go
n, err := redis.Int(c.Do(ctx, "HINCRBY", "stats", "views", 1))
names, err := redis.Strings(c.Do(ctx, "SMEMBERS", "online"))
s, err := redis.String(c.Do(ctx, "HGET", "user:1", "name"))
```

Replies are `string`, `int64`, `[]any` or `nil`. Error replies come back as
`redis.Error` (`WRONGTYPE ...`) and leave the connection usable.

Commands that block on the server, like `BRPOP`, take their blocking time, and
cancelling the context interrupts them:

```go
v, err := c.DoBlocking(ctx, 5*time.Second, "BRPOP", "jobs", 5)
```

## Lua scripts

```go
var incrCapped = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n > tonumber(ARGV[1]) then return -1 end
return n`)

n, err := redis.Int(incrCapped.Run(ctx, c, []string{"counter"}, 100))
```

Scripts run with `EVALSHA` and are loaded on first use (or after
`SCRIPT FLUSH`).

## Testing

The framework's Redis tests run when `COGWHEEL_TEST_REDIS` holds a URL;
`make db-up` starts a throwaway Redis on port 56379.
