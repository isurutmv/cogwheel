# Application lifecycle

`foundation.Application` ties configuration, the container, logging, the router and
service providers together.

```go
// bootstrap/app.go
func App() *foundation.Application {
	app := foundation.New(config.App()).
		WithProviders(&providers.AppServiceProvider{}, &providers.BillingProvider{}).
		WithMiddleware(middleware.SecureHeaders(), middleware.Gzip())
	app.WithRouting(foundation.Routing{
		Web: routes.Web,
		API: routes.API(app),
	})
	return app
}

// cmd/app/main.go
func main() {
	_ = env.Load()
	os.Exit(bootstrap.App().Execute(os.Args[1:])) // ./app serve, ./app route:list, ...
}
```

`Execute` dispatches the command line to the built-in commands (`serve`, `route:list`,
`about`, `key:generate`) and your own (`WithCommands`); see
[console commands](console.md). `Run()` is a shortcut that just serves HTTP.

## Boot sequence

`Boot()` runs once, and `Execute`, `Run`, `Serve` and `Handler` call it for you:

1. Build logging from `Config.Log` and make it `slog.Default()`.
2. Bind core services in the container (application, config, logger, log manager, router).
3. Configure the router (debug mode, logger, proxy trust, error handler) and add global
   middleware: `RequestID`, `Logger` and `Recover`, then yours.
4. Call `Register` on every provider, in order.
5. Call `Boot` on every provider that has one, in order.
6. Register web routes at `/`, with the middleware providers added with
   `app.UseWeb` and then `Routing.WebMiddleware`, and API routes under `/api`
   (`Routing.APIPrefix`). With `Routing.Public` set, files in it are served for
   requests no route matches (skipping the web middleware).
   Anything under the API prefix renders errors as JSON, including 404s, and API
   route names get an `api.` prefix (`api.posts.index`), so they don't collide
   with web routes of the same name.
7. Compile the router.

Errors stop the sequence and are returned, wrapped with the provider's type.

## Service providers

```go
type BillingProvider struct{}

// Register binds services. It runs for every provider before any Boot, so it
// shouldn't use other services.
func (BillingProvider) Register(app *foundation.Application) error {
	container.Singleton(app.Container(), func(c *container.Container) (*Billing, error) {
		return NewBilling(env.Must("STRIPE_KEY")), nil
	})
	return nil
}

// Boot runs after all providers have registered. Optional.
func (BillingProvider) Boot(app *foundation.Application) error {
	b := container.MustMake[*Billing](app.Container())
	app.Router().Post("/webhooks/stripe", b.HandleWebhook)
	return nil
}

// Shutdown releases resources when the app stops. Optional; runs in reverse order.
func (BillingProvider) Shutdown(ctx context.Context) error {
	return nil
}
```

### Providers that add middleware or commands

A provider can add middleware to the web routes and commands to the console:

```go
func (p *WebServiceProvider) Register(app *foundation.Application) error {
	app.UseWeb(sessions.Middleware(), session.CSRF())  // web routes only
	app.Router().Pre(middleware.MethodOverride())       // before routing
	return nil
}

// Commands implements foundation.CommandProvider.
func (p *DatabaseServiceProvider) Commands(app *foundation.Application) []console.Command {
	return migrate.Commands(...)
}
```

New projects have three providers: `DatabaseServiceProvider` (connections, ORM,
`migrate` and `db:*`), `WebServiceProvider` (views, translations, sessions, CSRF)
and `AppServiceProvider` (yours). They live in `app/providers`, so you can read
and change them.

## Serving and graceful shutdown

- `./app serve` (or `app.Run()`) serves until SIGINT (Ctrl+C) or SIGTERM.
- `app.Serve(ctx)` serves until `ctx` is cancelled; `app.ServeListener(ctx, ln)` uses
  your listener (for socket activation or tests).
- On shutdown the server stops accepting connections, waits up to
  `Server.ShutdownTimeout` for in-flight requests, then runs `OnShutdown` hooks and
  provider `Shutdown` methods in reverse order and closes log files.

```go
app.OnShutdown(func(ctx context.Context) error {
	return queue.Drain(ctx)
})
```

## Testing

`app.Handler()` boots the application and returns its `http.Handler`:

```go
h, err := bootstrap.App().Handler()
rec := httptest.NewRecorder()
h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/posts", nil))
```

A full testing toolkit (HTTP assertions, database refresh, fakes) comes in Phase 8.

## Helpers

`app.Config()`, `app.Container()`, `app.Router()`, `app.Logger()`, `app.Logs()`,
`app.Environment()`, `app.IsLocal()`, `app.IsProduction()`, `app.BasePath(...)`,
`app.StoragePath(...)`.
