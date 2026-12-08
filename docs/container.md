# Service container

The container holds your application's services and builds them on demand. Bindings
are keyed by Go type, so lookups are type-safe and need no casting.

```go
import "github.com/isurutmv/cogwheel/container"

c := app.Container()

// Built once, on first use, then shared.
container.Singleton(c, func(c *container.Container) (*sql.DB, error) {
	return sql.Open("pgx", os.Getenv("DATABASE_URL"))
})

// Built on every Make.
container.Bind(c, func(c *container.Container) (*ReportBuilder, error) {
	db, err := container.Make[*sql.DB](c)
	if err != nil {
		return nil, err
	}
	return &ReportBuilder{db: db}, nil
})

// An existing value.
container.Instance(c, &Settings{Theme: "dark"})

db, err := container.Make[*sql.DB](c)
reports := container.MustMake[*ReportBuilder](c) // panics on error: use during boot
```

## Interfaces

Bind an interface to swap implementations, for example in tests:

```go
container.Singleton(c, func(*container.Container) (Mailer, error) {
	return smtp.New(cfg), nil
})

mailer := container.MustMake[Mailer](c)
```

## Named bindings

For several values of the same type:

```go
container.SingletonNamed(c, "primary", openDB(primaryURL))
container.SingletonNamed(c, "replica", openDB(replicaURL))

replica := container.MustMakeNamed[*sql.DB](c, "replica")
```

## Errors

- Missing binding: `errors.Is(err, container.ErrNotBound)`.
- Circular dependency (A needs B needs A): `errors.Is(err, container.ErrCircular)`.
- Errors are `*container.ResolveError` values that show the dependency path, e.g.
  `container: resolving *app.Reports -> *sql.DB: dial tcp: connection refused`.
- A singleton whose factory fails is retried on the next `Make`.

## What the application binds

During boot the application registers `*foundation.Application`, `foundation.Config`,
`*slog.Logger`, `*logging.Manager` and `*http.Router`.

## Usage guidelines

- Bind in a provider's `Register` method; resolve in `Boot` or in route files, which run
  after every provider has registered.
- Resolve once at startup and inject the result (into controllers, for example). The
  container is safe for concurrent use but isn't meant to be called on every request.

```go
func apiRoutes(app *foundation.Application) func(r *http.Router) {
	return func(r *http.Router) {
		posts := &PostController{store: container.MustMake[*PostStore](app.Container())}
		r.APIResource("posts", posts)
	}
}
```
