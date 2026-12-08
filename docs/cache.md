# Cache

The `cache` package keeps values for a while so you don't recompute them: query
results, rendered fragments, API responses.

```go
posts, err := cache.Remember(ctx, "posts:popular", time.Hour, func(ctx context.Context) ([]models.Post, error) {
	return models.Posts.Query().Where(models.Posts.Published.IsTrue()).Latest().Limit(10).Get(ctx)
})
```

`Remember` returns the cached value, or runs the function, stores its result and
returns it. When many requests miss at once, the function runs once and they
share its result. Errors aren't cached.

## Configuration

`config/cache.go` lists the stores; `CACHE_STORE` picks the default:

| Driver | Keeps values in |
|---|---|
| `file` (default) | `storage/framework/cache/data`, one file per key |
| `memory` | this process's memory: tests, or a single server |
| `database` | a `cache` table; create it with `cogwheel make:cache-table && cogwheel migrate` |
| `redis` | [Redis](redis.md); servers share the cache |
| `null` | nowhere: every read misses (switches caching off) |

`CACHE_PREFIX` is prepended to every key, so several apps can share a store.

## Reading and writing

Values are stored as JSON, so anything `encoding/json` handles works.

```go
err := cache.Put(ctx, "user:1", user, 10*time.Minute) // 0: until deleted
u, found, err := cache.Get[models.User](ctx, "user:1")
found, err = cache.Has(ctx, "user:1")
added, err := cache.Add(ctx, "welcome-sent:1", true, 24*time.Hour) // only if missing
n, err := cache.Increment(ctx, "visits")                           // or Increment(ctx, key, 10)
err = cache.Forget(ctx, "user:1")
err = cache.Flush(ctx)                                             // everything in the store
v, err := cache.RememberForever(ctx, "settings", loadSettings)
```

Other stores: `manager.Store("redis")` returns a `*cache.Repository` with the
same methods (`Put`, `Get(ctx, key, &dst)`, `Has`, `Add`, `Pull`, `Increment`,
`Decrement`, `Forget`, `Flush`), and the generic helpers have `In` forms:

```go
redisCache := manager.MustStore("redis")
posts, err := cache.RememberIn(redisCache, ctx, "posts:popular", time.Hour, loadPopular)
u, found, err := cache.GetIn[models.User](redisCache, ctx, "user:1")
```

## Tags

Tags group values so you can forget them together:

```go
cache.Tags("posts").Put(ctx, "post:1", post, time.Hour)
cache.Tags("posts", "user:7").Put(ctx, "user:7:posts", list, time.Hour)

cache.Tags("posts").Flush(ctx) // both are gone; untagged values stay
```

Read tagged values with the same tags. Tags work on every store: each tag has a
version, values live under a namespace made from their tags' versions, and
flushing a tag changes its version, so the old values are never read again and
expire on their own (give tagged values a ttl).

## Atomic locks

A lock is shared by every process using the store, so only one of them runs a
piece of work at a time:

```go
lock := cache.NewLock("reports:daily", 5*time.Minute)
ok, err := lock.Get(ctx)
if ok {
	defer lock.Release(ctx)
	// ...
}

err = lock.Block(ctx, 10*time.Second)   // wait up to 10s; cache.ErrLockTimeout after
ran, err := lock.Run(ctx, buildReport)  // take, run, release
```

Only the owner can release a lock, and it expires after its ttl in case the
owner crashes. To release it somewhere else, such as in a queued job, pass
`lock.Owner()` along and call `repo.RestoreLock(name, owner).Release(ctx)`.

## Commands

```bash
cogwheel cache:clear                 # the default store
cogwheel cache:clear redis --tags=posts
cogwheel cache:forget user:1
```

## Custom stores

A store implements `cache.Store` (`Get`, `Put`, `Add`, `Increment`, `Forget`,
`ForgetIf`, `Flush`). Check it with the same suite the built-in stores pass:

```go
func TestMyStore(t *testing.T) { cachetest.Run(t, NewMyStore()) }
```
