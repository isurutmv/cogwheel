package metrics

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	nethttp "net/http"
	"runtime"
	"strconv"
	"time"

	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/queue"
)

// Config configures Install.
type Config struct {
	// Path serves the metrics (default "/metrics").
	Path string
	// Addr serves them on a separate listener (e.g. ":9090") instead of the
	// app's, so they aren't public. Empty serves them on the app.
	Addr string
	// Token, when set, must be sent as "Authorization: Bearer <token>".
	Token string
	// Registry defaults to Default.
	Registry *Registry
}

// Standard metrics, recorded by Install.
type standard struct {
	requests  *Counter
	duration  *Histogram
	inFlight  *Gauge
	queries   *Counter
	queryTime *Histogram
	jobs      *Counter
	jobTime   *Histogram
}

func newStandard(r *Registry) *standard {
	return &standard{
		requests:  r.Counter("cogwheel_http_requests_total", "HTTP requests served.", "method", "route", "status"),
		duration:  r.Histogram("cogwheel_http_request_duration_seconds", "Time to serve HTTP requests.", nil, "method", "route"),
		inFlight:  r.Gauge("cogwheel_http_requests_in_flight", "HTTP requests being served."),
		queries:   r.Counter("cogwheel_db_queries_total", "Database queries run.", "connection", "status"),
		queryTime: r.Histogram("cogwheel_db_query_duration_seconds", "Time database queries took.", []float64{.0005, .001, .005, .01, .025, .05, .1, .25, .5, 1, 2.5}, "connection"),
		jobs:      r.Counter("cogwheel_queue_jobs_total", "Queued jobs run.", "queue", "job", "status"),
		jobTime:   r.Histogram("cogwheel_queue_job_duration_seconds", "Time queued jobs took.", []float64{.01, .05, .1, .5, 1, 5, 10, 30, 60, 300}, "queue", "job"),
	}
}

// Install records HTTP, database, queue and Go runtime metrics for the
// application and serves them. Call it once the services exist (a provider's
// Boot).
func Install(app *foundation.Application, cfg Config) error {
	if cfg.Path == "" {
		cfg.Path = "/metrics"
	}
	reg := cfg.Registry
	if reg == nil {
		reg = Default
	}
	std := newStandard(reg)
	runtimeMetrics(reg)

	app.Router().Use(std.middleware(cfg.Path))
	if m, err := container.Make[*database.Manager](app.Container()); err == nil {
		m.Listen(func(e database.QueryEvent) {
			status := "ok"
			if e.Err != nil && !errors.Is(e.Err, database.ErrNotFound) {
				status = "error"
			}
			std.queries.Inc(e.Connection, status)
			std.queryTime.Observe(e.Duration.Seconds(), e.Connection)
		})
	}
	if q := queue.Default(); q != nil {
		q.OnJob(func(_ context.Context, e queue.JobEvent) {
			status := "done"
			if e.Err != nil {
				status = "failed"
			}
			std.jobs.Inc(e.Queue, e.Name, status)
			std.jobTime.Observe(e.Duration.Seconds(), e.Queue, e.Name)
		})
	}

	handler := Handler(reg, cfg.Token)
	if cfg.Addr == "" {
		app.Router().Get(cfg.Path, handler).Undocumented()
		return nil
	}
	ln, err := new(net.ListenConfig).Listen(context.Background(), "tcp", cfg.Addr)
	if err != nil {
		return err
	}
	r := http.NewRouter()
	r.Get(cfg.Path, handler)
	srv := &nethttp.Server{Handler: r, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, nethttp.ErrServerClosed) {
			app.Logger().Error("metrics: server stopped", "error", err)
		}
	}()
	app.Logger().Debug("metrics: serving", slog.String("addr", ln.Addr().String()), slog.String("path", cfg.Path))
	app.OnShutdown(srv.Shutdown)
	return nil
}

// Handler serves a registry's metrics, requiring token as a bearer token when
// it isn't empty.
func Handler(reg *Registry, token string) http.HandlerFunc {
	return func(c *http.Context) error {
		if token != "" {
			got := c.Header("Authorization")
			if subtle.ConstantTimeCompare([]byte(got), []byte("Bearer "+token)) != 1 {
				return http.NewError(http.StatusUnauthorized, "Unauthorized.")
			}
		}
		c.SetHeader("Cache-Control", "no-store")
		return c.Blob(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(reg.Text()))
	}
}

func (s *standard) middleware(path string) http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if c.Request().URL.Path == path {
				return next(c)
			}
			start := time.Now()
			s.inFlight.Inc()
			defer s.inFlight.Dec()
			err := next(c)
			if err != nil {
				c.Error(err) // render it now, to know the status
				err = nil
			}
			route := "unmatched"
			if rt := c.Route(); rt != nil {
				route = rt.Pattern()
			}
			method := c.Request().Method
			s.requests.Inc(method, route, strconv.Itoa(c.Response().Status()))
			s.duration.Since(start, method, route)
			return err
		}
	}
}

var start = time.Now()

func runtimeMetrics(r *Registry) {
	r.GaugeFunc("go_goroutines", "Goroutines that currently exist.", func() float64 { return float64(runtime.NumGoroutine()) })
	mem := func(read func(m *runtime.MemStats) uint64) func() float64 {
		return func() float64 {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			return float64(read(&m))
		}
	}
	r.GaugeFunc("go_memstats_heap_alloc_bytes", "Bytes of allocated heap objects.", mem(func(m *runtime.MemStats) uint64 { return m.HeapAlloc }))
	r.GaugeFunc("go_memstats_sys_bytes", "Bytes of memory obtained from the OS.", mem(func(m *runtime.MemStats) uint64 { return m.Sys }))
	r.GaugeFunc("go_gc_cycles_total", "Completed GC cycles.", mem(func(m *runtime.MemStats) uint64 { return uint64(m.NumGC) }))
	r.GaugeFunc("process_start_time_seconds", "When the process started, in seconds since the Unix epoch.", func() float64 { return float64(start.Unix()) })
	info := r.Gauge("cogwheel_build_info", "The Cogwheel and Go versions, as labels.", "version", "goversion")
	info.Set(1, foundation.Version, runtime.Version())
}
