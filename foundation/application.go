// Package foundation ties Cogwheel together: configuration, the service container,
// logging, the router, service providers and the server lifecycle.
//
// A project's bootstrap/app.go configures the application:
//
//	func App() *foundation.Application {
//		return foundation.New(config.App()).
//			WithProviders(&providers.AppServiceProvider{}).
//			WithRouting(foundation.Routing{Web: routes.Web, API: routes.API})
//	}
//
// and cmd/app/main.go hands it the command line (`./app serve`, `./app route:list`):
//
//	func main() {
//		_ = env.Load()
//		os.Exit(bootstrap.App().Execute(os.Args[1:]))
//	}
package foundation

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	nethttp "net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/http/middleware"
	"github.com/isurutmv/cogwheel/logging"
	"github.com/isurutmv/cogwheel/schedule"
)

// Provider registers services in the container. Register runs for every provider
// before any Boot method, so it should only bind things, not use other services.
type Provider interface {
	Register(app *Application) error
}

// BootProvider is a Provider with a Boot step, which runs after all providers are
// registered. Use it for work that needs other services, such as registering routes
// or event listeners.
type BootProvider interface {
	Provider
	Boot(app *Application) error
}

// ShutdownProvider is a Provider that releases resources (connections, workers)
// when the application stops. Shutdown runs in reverse registration order.
type ShutdownProvider interface {
	Provider
	Shutdown(ctx context.Context) error
}

// CommandProvider is implemented by providers that add console commands. The
// application asks for them when it builds the console, before it boots, so
// commands should resolve services when they run rather than here.
type CommandProvider interface {
	Provider
	Commands(app *Application) []console.Command
}

// Routing declares the application's route files. Web routes are mounted at the
// root; API routes under APIPrefix (default "/api"), with names prefixed "api.",
// and always render errors as JSON.
type Routing struct {
	Web       func(r *http.Router)
	API       func(r *http.Router)
	APIPrefix string
	// WebMiddleware and APIMiddleware apply to the respective group only.
	WebMiddleware []http.Middleware
	APIMiddleware []http.Middleware
	// Public serves static files (the public/ directory) for GET and HEAD
	// requests that match no route: /robots.txt, /assets/app.css, /build/....
	// They skip the web middleware (no session work for every asset). URLs with a
	// ?v= version, as made by the view package's asset helper, are cached for a
	// year.
	Public fs.FS
}

// Application is a Cogwheel application.
type Application struct {
	webMiddleware []http.Middleware
	config        Config
	container     *container.Container
	router        *http.Router
	logs          *logging.Manager
	logger        *slog.Logger

	providers     []Provider
	commands      []console.Command
	schedule      func(s *schedule.Schedule)
	sched         *schedule.Schedule
	routing       Routing
	middleware    []http.Middleware
	noDefaultMW   bool
	errorHandler  http.ErrorHandler
	shutdownHooks []func(context.Context) error

	bootOnce     sync.Once
	bootErr      error
	shutdownOnce sync.Once
	shutdownErr  error

	maint maintenanceState
}

// New creates an application. It does no I/O; call Boot or Run to start it.
func New(cfg Config) *Application {
	cfg = cfg.withDefaults()
	return &Application{
		config:    cfg,
		container: container.New(),
		router:    http.NewRouter(),
		logger:    slog.Default(),
	}
}

// WithSchedule sets the function that schedules tasks; it adds the
// schedule:run, schedule:work, schedule:list and schedule:test commands.
func (a *Application) WithSchedule(fn func(s *schedule.Schedule)) *Application {
	a.schedule = fn
	return a
}

// WithProviders appends service providers. They register and boot in order.
func (a *Application) WithProviders(p ...Provider) *Application {
	a.providers = append(a.providers, p...)
	return a
}

// WithRouting sets the route files.
func (a *Application) WithRouting(r Routing) *Application {
	a.routing = r
	return a
}

// WithMiddleware appends global middleware. It runs after the defaults (request ID,
// request logging and panic recovery) for every request, including 404s.
func (a *Application) WithMiddleware(mw ...http.Middleware) *Application {
	a.middleware = append(a.middleware, mw...)
	return a
}

// WithoutDefaultMiddleware removes the default global middleware so you can build
// the stack yourself.
func (a *Application) WithoutDefaultMiddleware() *Application {
	a.noDefaultMW = true
	return a
}

// WithErrorHandler replaces how errors are rendered. Wrap http.DefaultErrorHandler
// to add reporting (Sentry, for example) while keeping the default pages.
func (a *Application) WithErrorHandler(h http.ErrorHandler) *Application {
	a.errorHandler = h
	return a
}

// OnShutdown registers a hook that runs during graceful shutdown, in reverse order
// of registration, after the server stops accepting requests.
func (a *Application) OnShutdown(fn func(ctx context.Context) error) {
	a.shutdownHooks = append(a.shutdownHooks, fn)
}

// Config returns the application configuration.
func (a *Application) Config() Config { return a.config }

// UseWeb adds middleware to the web route group. Providers call it from Register
// or Boot; new projects add the session, CSRF and locale middleware this way.
// It runs before Routing.WebMiddleware.
func (a *Application) UseWeb(mw ...http.Middleware) {
	a.webMiddleware = append(a.webMiddleware, mw...)
}

// Container returns the service container.
func (a *Application) Container() *container.Container { return a.container }

// Router returns the HTTP router.
func (a *Application) Router() *http.Router { return a.router }

// Logger returns the default logger (slog.Default() until the application boots).
func (a *Application) Logger() *slog.Logger { return a.logger }

// Logs returns the logging manager, for named channels. Nil until boot.
func (a *Application) Logs() *logging.Manager { return a.logs }

// Environment returns the configured environment name.
func (a *Application) Environment() string { return a.config.Env }

// IsLocal reports whether the environment is "local".
func (a *Application) IsLocal() bool { return a.config.Env == "local" }

// IsProduction reports whether the environment is "production".
func (a *Application) IsProduction() bool { return a.config.Env == "production" }

// BasePath joins parts onto the project root.
func (a *Application) BasePath(parts ...string) string {
	return filepath.Join(append([]string{a.config.BasePath}, parts...)...)
}

// StoragePath joins parts onto the storage directory.
func (a *Application) StoragePath(parts ...string) string {
	return a.BasePath(append([]string{"storage"}, parts...)...)
}

// Boot prepares the application: logging, core container bindings, middleware,
// providers (Register, then Boot) and routes. It runs once; later calls return the
// first result.
func (a *Application) Boot() error {
	a.bootOnce.Do(func() { a.bootErr = a.boot() })
	return a.bootErr
}

func (a *Application) boot() error {
	logs, err := logging.New(a.config.Log)
	if err != nil {
		return err
	}
	a.logs = logs
	a.logger = logs.Logger()
	slog.SetDefault(a.logger)

	c := a.container
	container.Instance(c, a)
	container.Instance(c, a.config)
	container.Instance(c, a.logger)
	container.Instance(c, a.logs)
	container.Instance(c, a.router)

	r := a.router
	r.SetDebug(a.config.Debug)
	r.SetLogger(a.logger)
	r.SetTrustProxy(a.config.Server.TrustProxy)
	if a.errorHandler != nil {
		r.SetErrorHandler(a.errorHandler)
	}
	apiPrefix := strings.TrimRight(a.routing.APIPrefix, "/")
	if apiPrefix == "" {
		apiPrefix = "/api"
	}
	if a.routing.API != nil {
		// Global, so 404 and 405 responses under the API prefix are JSON too.
		r.Use(expectJSONUnder(apiPrefix))
	}
	if !a.noDefaultMW {
		r.Use(middleware.RequestID(), middleware.Logger(a.logger), middleware.Recover(), a.maintenanceMiddleware)
		if n := a.config.Server.MaxBodyBytes; n > 0 {
			r.Use(middleware.BodyLimit(n))
		}
	}
	r.Use(a.middleware...)

	for _, p := range a.providers {
		if err := p.Register(a); err != nil {
			return fmt.Errorf("foundation: registering %T: %w", p, err)
		}
	}
	for _, p := range a.providers {
		if bp, ok := p.(BootProvider); ok {
			if err := bp.Boot(a); err != nil {
				return fmt.Errorf("foundation: booting %T: %w", p, err)
			}
		}
	}

	if a.routing.Public != nil {
		r.SetNotFound(publicFiles(a.routing.Public))
	}
	if a.routing.Web != nil {
		web := append(append([]http.Middleware(nil), a.webMiddleware...), a.routing.WebMiddleware...)
		a.routing.Web(r.Middleware(web...))
	}
	if a.routing.API != nil {
		// API route names get an "api." prefix, so an API resource and a web
		// resource for the same model don't collide (api.posts.index, posts.index).
		r.Middleware(a.routing.APIMiddleware...).Name("api.").Group(apiPrefix, a.routing.API)
	}
	r.Build()
	return nil
}

// expectJSONUnder marks requests under prefix as wanting JSON responses.
func expectJSONUnder(prefix string) http.Middleware {
	expect := http.ExpectJSON()
	return func(next http.HandlerFunc) http.HandlerFunc {
		json := expect(next)
		return func(c *http.Context) error {
			p := c.Path()
			if p == prefix || (strings.HasPrefix(p, prefix) && p[len(prefix)] == '/') {
				return json(c)
			}
			return next(c)
		}
	}
}

// Handler boots the application and returns its http.Handler, for tests or for
// embedding in another server.
func (a *Application) Handler() (nethttp.Handler, error) {
	if err := a.Boot(); err != nil {
		return nil, err
	}
	return a.router, nil
}

// Run boots the application and serves HTTP until SIGINT or SIGTERM, then shuts
// down gracefully.
func (a *Application) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return a.Serve(ctx)
}

// Serve boots the application and serves HTTP on the configured address until ctx
// is cancelled.
func (a *Application) Serve(ctx context.Context) error {
	if err := a.Boot(); err != nil {
		return err
	}
	// A socket handed over by the process this one replaces (a zero-downtime
	// restart), or by systemd socket activation.
	ln, err := inheritedListener()
	if err != nil {
		return err
	}
	if ln == nil {
		var lc net.ListenConfig
		if ln, err = lc.Listen(ctx, "tcp", a.config.Server.Addr); err != nil {
			return fmt.Errorf("foundation: listen on %s: %w", a.config.Server.Addr, err)
		}
	}
	return a.serve(ctx, ln, true)
}

// ServeListener serves HTTP on ln until ctx is cancelled, then stops accepting
// connections, waits for in-flight requests (up to ShutdownTimeout) and runs
// shutdown hooks.
func (a *Application) ServeListener(ctx context.Context, ln net.Listener) error {
	return a.serve(ctx, ln, false)
}

// serve serves on ln; with restarts, SIGHUP starts a new copy of the program
// on the same socket and this one shuts down once it serves.
func (a *Application) serve(ctx context.Context, ln net.Listener, restarts bool) error {
	if err := a.Boot(); err != nil {
		ln.Close()
		return err
	}
	sc := a.config.Server
	srv := &nethttp.Server{
		Handler:           a.router,
		ReadHeaderTimeout: sc.ReadHeaderTimeout,
		ReadTimeout:       sc.ReadTimeout,
		WriteTimeout:      sc.WriteTimeout,
		IdleTimeout:       sc.IdleTimeout,
		MaxHeaderBytes:    sc.MaxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(a.logger.Handler(), slog.LevelWarn),
	}

	tls := sc.TLSCertFile != "" && sc.TLSKeyFile != ""
	scheme := "http"
	if tls {
		scheme = "https"
	}
	errCh := make(chan error, 1)
	go func() {
		if tls {
			errCh <- srv.ServeTLS(ln, sc.TLSCertFile, sc.TLSKeyFile)
		} else {
			errCh <- srv.Serve(ln)
		}
	}()
	a.logger.Info(a.config.Name+" is running", "url", scheme+"://"+displayAddr(ln.Addr()), "env", a.config.Env,
		"debug", a.config.Debug, "pid", os.Getpid())
	signalReady()

	var hup <-chan os.Signal
	if restarts {
		var stop func()
		hup, stop = reloadSignals()
		defer stop()
	}
wait:
	for {
		select {
		case err := <-errCh:
			if errors.Is(err, nethttp.ErrServerClosed) {
				err = nil
			}
			return errors.Join(err, a.Shutdown(context.Background()))
		case <-ctx.Done():
			break wait
		case <-hup:
			a.logger.Info("restarting: starting the new process")
			pid, err := handOver(ln, 60*time.Second)
			if err != nil {
				a.logger.Error("restart failed; still serving", "error", err)
				continue
			}
			a.logger.Info("restarted: the new process serves; finishing requests", "pid", pid)
			break wait
		}
	}

	a.logger.Info("shutting down", "timeout", sc.ShutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), sc.ShutdownTimeout)
	defer cancel()
	serverErr := srv.Shutdown(shutdownCtx)
	if err := <-errCh; err != nil && !errors.Is(err, nethttp.ErrServerClosed) {
		serverErr = errors.Join(serverErr, err)
	}
	return errors.Join(serverErr, a.Shutdown(shutdownCtx))
}

func displayAddr(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	if host == "" || host == "::" || host == "0.0.0.0" {
		host = "localhost"
	}
	return net.JoinHostPort(host, port)
}

// Shutdown runs shutdown hooks and provider Shutdown methods in reverse order and
// closes log files. It runs once.
func (a *Application) Shutdown(ctx context.Context) error {
	a.shutdownOnce.Do(func() {
		var errs []error
		for i := len(a.shutdownHooks) - 1; i >= 0; i-- {
			errs = append(errs, a.shutdownHooks[i](ctx))
		}
		for i := len(a.providers) - 1; i >= 0; i-- {
			if sp, ok := a.providers[i].(ShutdownProvider); ok {
				if err := sp.Shutdown(ctx); err != nil {
					errs = append(errs, fmt.Errorf("foundation: shutting down %T: %w", sp, err))
				}
			}
		}
		if a.logs != nil {
			errs = append(errs, a.logs.Close())
		}
		a.shutdownErr = errors.Join(errs...)
	})
	return a.shutdownErr
}

// publicFiles serves files from fsys for requests no route matched, and answers
// 404 for everything else. Directories are never listed.
func publicFiles(fsys fs.FS) http.HandlerFunc {
	return func(c *http.Context) error {
		req := c.Request()
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			return http.ErrNotFound
		}
		name := strings.TrimPrefix(path.Clean("/"+req.URL.Path), "/")
		if name == "" || strings.HasPrefix(path.Base(name), ".") {
			return http.ErrNotFound
		}
		info, err := fs.Stat(fsys, name)
		if err != nil || info.IsDir() {
			return http.ErrNotFound
		}
		if req.URL.Query().Has("v") {
			c.SetHeader("Cache-Control", "public, max-age=31536000, immutable")
		}
		return c.FileFS(fsys, name)
	}
}
