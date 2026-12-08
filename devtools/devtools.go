// Package devtools is a dashboard for development, in the spirit of Laravel
// Telescope: it records the requests your app serves, with the queries each
// ran (flagging N+1 patterns and slow queries), and the jobs, mail, log
// records and cache operations around them, and shows them at
// /_cogwheel/dashboard.
//
// New projects install it in development only; it never runs in production
// unless you install it yourself:
//
//	if app.IsLocal() {
//		devtools.Install(app, devtools.Config{Dir: app.StoragePath("framework", "devtools")})
//	}
package devtools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/cache"
	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/queue"
)

// Config configures the dashboard.
type Config struct {
	// Dir keeps entries across restarts ("" keeps them in memory only).
	Dir string
	// Prefix is where the dashboard is served (default "/_cogwheel/dashboard").
	Prefix string
	// Ignore lists path prefixes whose requests aren't recorded, besides the
	// dashboard's own and static assets.
	Ignore []string
	// NPlusOne is how many times one query may run in a request before it is
	// flagged as a likely N+1 (default 5).
	NPlusOne int
	// SlowQuery flags queries that take longer (default 100ms).
	SlowQuery time.Duration
	// Capacity is how many requests, jobs and messages are kept (default 300;
	// four times as many queries, log records and cache operations).
	Capacity int
}

// Recorder records what the application does.
type Recorder struct {
	cfg   Config
	store *store

	mu       sync.Mutex
	requests map[string]string // request ID -> batch, for log records without a context
	order    []string
}

func (r *Recorder) remember(requestID, batch string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests[requestID] = batch
	r.order = append(r.order, requestID)
	if len(r.order) > 1000 {
		delete(r.requests, r.order[0])
		r.order = r.order[1:]
	}
}

func (r *Recorder) batchOfRequestID(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests[id]
}

const batchKey = "cogwheel.devtools.batch"

var defaultIgnore = []string{"/_cogwheel/", "/build/", "/assets/", "/favicon", "/robots.txt",
	"/broadcasting/", "/app/", "/storage/", "/@vite", "/node_modules/", "/__cogwheel"}

// New returns a recorder; Install wires one into an application.
func New(cfg Config) *Recorder {
	if cfg.Prefix == "" {
		cfg.Prefix = "/_cogwheel/dashboard"
	}
	cfg.Prefix = strings.TrimRight(cfg.Prefix, "/")
	if cfg.NPlusOne <= 0 {
		cfg.NPlusOne = 5
	}
	if cfg.SlowQuery <= 0 {
		cfg.SlowQuery = 100 * time.Millisecond
	}
	if cfg.Capacity <= 0 {
		cfg.Capacity = 300
	}
	return &Recorder{cfg: cfg, store: newStore(cfg.Dir, cfg.Capacity), requests: map[string]string{}}
}

// Install records the application's requests, queries, jobs, mail, logs and
// cache operations, and serves the dashboard. Call it once the services exist
// (in a provider's Boot).
func Install(app *foundation.Application, cfg Config) *Recorder {
	rec := New(cfg)
	app.Router().Use(rec.Middleware())
	rec.Routes(app.Router())
	if m, err := container.Make[*database.Manager](app.Container()); err == nil {
		m.Listen(rec.Query)
	}
	if q := queue.Default(); q != nil {
		q.OnJob(rec.Job)
	}
	mail.Default().Observe(rec.Mail)
	if logs := app.Logs(); logs != nil {
		remove := logs.Tap(rec.Log)
		app.OnShutdown(func(context.Context) error { remove(); return nil })
	}
	remove := cache.Observe(rec.Cache)
	app.OnShutdown(func(context.Context) error { remove(); return nil })
	return rec
}

// Entries returns the recorded entries of a type, newest first.
func (r *Recorder) Entries(typ string) []Entry { return r.store.list(typ) }

// Batch returns the entries recorded during one request or job.
func (r *Recorder) Batch(batch string) []Entry { return r.store.batch(batch) }

func newBatch(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// batchOf finds the request or job a context belongs to.
func batchOf(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if c := http.FromContext(ctx); c != nil {
		if st, ok := c.Get(batchKey); ok {
			return st.(*requestState).batch
		}
	}
	if info, ok := queue.Current(ctx); ok {
		return "job:" + info.UUID
	}
	return ""
}

func stateOf(ctx context.Context) *requestState {
	if c := http.FromContext(ctx); c != nil {
		if st, ok := c.Get(batchKey); ok {
			return st.(*requestState)
		}
	}
	return nil
}

// requestState collects a request's queries for the N+1 check.
type requestState struct {
	batch     string
	mu        sync.Mutex
	queries   int
	queryTime time.Duration
	counts    map[string]int
}

func (r *Recorder) ignored(path string) bool {
	if strings.HasPrefix(path, r.cfg.Prefix) {
		return true
	}
	for _, p := range append(defaultIgnore, r.cfg.Ignore...) {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// Middleware records each request. Install adds it globally.
func (r *Recorder) Middleware() http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) (err error) {
			req := c.Request()
			if r.ignored(req.URL.Path) {
				return next(c)
			}
			st := &requestState{batch: newBatch("req:"), counts: map[string]int{}}
			c.Set(batchKey, st)
			if id, ok := c.Get(http.KeyRequestID); ok {
				r.remember(fmt.Sprint(id), st.batch)
			}
			start := time.Now()
			var failure string
			defer func() {
				if v := recover(); v != nil {
					failure = fmt.Sprintf("panic: %v", v)
					r.request(c, st, start, failure, 500)
					panic(v)
				}
			}()
			err = next(c)
			if err != nil {
				failure = err.Error()
				c.Error(err) // render it now, to know the status
				err = nil
			}
			r.request(c, st, start, failure, c.Response().Status())
			return err
		}
	}
}

func (r *Recorder) request(c *http.Context, st *requestState, start time.Time, failure string, status int) {
	req := c.Request()
	route := c.RouteName()
	data := map[string]any{
		"method": req.Method, "path": req.URL.RequestURI(), "status": status, "ip": c.IP(),
		"route": route, "user_agent": req.UserAgent(),
	}
	if id := auth.ID(c); id != nil {
		data["user"] = fmt.Sprint(id)
	}
	headers := map[string]string{}
	for k, v := range req.Header {
		switch strings.ToLower(k) {
		case "cookie", "authorization", "x-csrf-token", "x-xsrf-token":
			headers[k] = "(hidden)"
		default:
			headers[k] = strings.Join(v, ", ")
		}
	}
	data["headers"] = headers
	st.mu.Lock()
	data["queries"] = st.queries
	data["query_time"] = st.queryTime.String()
	var repeats []map[string]any
	for sql, n := range st.counts {
		if n >= r.cfg.NPlusOne {
			repeats = append(repeats, map[string]any{"sql": sql, "count": n})
		}
	}
	st.mu.Unlock()
	sort.Slice(repeats, func(i, j int) bool { return repeats[i]["count"].(int) > repeats[j]["count"].(int) })
	if len(repeats) > 0 {
		data["n_plus_one"] = repeats
	}
	if failure != "" && status >= 500 {
		data["error"] = failure
	} else if failure != "" {
		data["message"] = failure
	}
	r.store.add(Entry{
		Type: TypeRequest, Batch: st.batch, Time: start, Duration: time.Since(start),
		Summary: req.Method + " " + req.URL.Path, Status: fmt.Sprint(status),
		Warn: status >= 500 || len(repeats) > 0, Data: data,
	})
}

// Query records a query (a database.Manager listener).
func (r *Recorder) Query(e database.QueryEvent) {
	if st := stateOf(e.Ctx); st != nil {
		st.mu.Lock()
		st.queries++
		st.queryTime += e.Duration
		st.counts[e.SQL]++
		st.mu.Unlock()
	}
	data := map[string]any{"connection": e.Connection, "bindings": fmt.Sprint(e.Args)}
	status := ""
	if e.Err != nil {
		data["error"] = e.Err.Error()
		status = "error"
	}
	slow := e.Duration >= r.cfg.SlowQuery
	if slow {
		status = "slow"
	}
	r.store.add(Entry{Type: TypeQuery, Batch: batchOf(e.Ctx), Time: time.Now().Add(-e.Duration),
		Duration: e.Duration, Summary: e.SQL, Status: status, Warn: slow || e.Err != nil, Data: data})
}

// Job records a job that ran (a queue.Manager hook).
func (r *Recorder) Job(ctx context.Context, e queue.JobEvent) {
	status := "done"
	data := map[string]any{"queue": e.Queue, "connection": e.Connection, "attempt": e.Attempts, "uuid": e.UUID}
	if e.Err != nil {
		status = "failed"
		data["error"] = e.Err.Error()
	}
	batch := "job:" + e.UUID
	if outer := batchOf(context.WithoutCancel(ctx)); strings.HasPrefix(outer, "req:") {
		data["request"] = outer // run by a sync connection, inside a request
	}
	r.store.add(Entry{Type: TypeJob, Batch: batch, Time: time.Now().Add(-e.Duration), Duration: e.Duration,
		Summary: e.Name, Status: status, Warn: e.Err != nil, Data: data})
}

// Mail records a message handed to a transport (a mail.Manager observer).
func (r *Recorder) Mail(ctx context.Context, msg *mail.Message, err error) {
	var to []string
	for _, a := range msg.Recipients() {
		to = append(to, a.Email)
	}
	data := map[string]any{"to": strings.Join(to, ", "), "from": msg.From.Email, "mailer": msg.Mailer}
	status := "sent"
	if err != nil {
		data["error"] = err.Error()
		status = "failed"
	}
	r.store.add(Entry{Type: TypeMail, Batch: batchOf(ctx), Time: time.Now(), Summary: msg.Subject,
		Status: status, Warn: err != nil, Data: data})
}

// Log records a log record (a logging.Manager tap).
func (r *Recorder) Log(ctx context.Context, rec slog.Record, attrs []slog.Attr) {
	all := map[string]any{}
	for _, a := range attrs {
		all[a.Key] = a.Value.String()
	}
	rec.Attrs(func(a slog.Attr) bool {
		all[a.Key] = a.Value.String()
		return true
	})
	// The access log line of every request is already a request entry.
	_, status := all["status"]
	_, duration := all["duration"]
	if status && duration && all["request_id"] != nil {
		return
	}
	batch := batchOf(ctx)
	if id, ok := all["request_id"].(string); ok && batch == "" {
		batch = r.batchOfRequestID(id)
	}
	r.store.add(Entry{Type: TypeLog, Batch: batch, Time: rec.Time, Summary: rec.Message,
		Status: strings.ToLower(rec.Level.String()), Warn: rec.Level >= slog.LevelWarn, Data: all})
}

// Cache records a cache operation (a cache observer).
func (r *Recorder) Cache(ctx context.Context, e cache.Event) {
	r.store.add(Entry{Type: TypeCache, Batch: batchOf(ctx), Time: time.Now(), Summary: e.Key, Status: e.Op})
}
