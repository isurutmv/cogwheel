package foundation_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	nethttp "net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/logging"
)

type greeter struct{ greeting string }

type recordingProvider struct {
	mu     *sync.Mutex
	events *[]string
	name   string
	fail   string
}

func (p recordingProvider) record(e string) {
	p.mu.Lock()
	*p.events = append(*p.events, p.name+":"+e)
	p.mu.Unlock()
}

func (p recordingProvider) Register(app *foundation.Application) error {
	p.record("register")
	if p.fail == "register" {
		return errors.New("register failed")
	}
	return nil
}

func (p recordingProvider) Boot(app *foundation.Application) error {
	p.record("boot")
	if p.fail == "boot" {
		return errors.New("boot failed")
	}
	return nil
}

func (p recordingProvider) Shutdown(ctx context.Context) error {
	p.record("shutdown")
	return nil
}

type greeterProvider struct{}

func (greeterProvider) Register(app *foundation.Application) error {
	container.Singleton(app.Container(), func(*container.Container) (*greeter, error) {
		return &greeter{greeting: "hello from the container"}, nil
	})
	return nil
}

func (greeterProvider) Boot(app *foundation.Application) error {
	g := container.MustMake[*greeter](app.Container())
	app.Router().Get("/greet", func(c *http.Context) error { return c.String(200, g.greeting) })
	return nil
}

func quietConfig() foundation.Config {
	return foundation.Config{
		Name:  "TestApp",
		Env:   "testing",
		Debug: true,
		Log:   logging.Config{Default: "null", Channels: map[string]logging.Channel{"null": {Driver: "null"}}},
	}
}

func TestLifecycleOrder(t *testing.T) {
	var (
		mu     sync.Mutex
		events []string
	)
	a := recordingProvider{mu: &mu, events: &events, name: "a"}
	b := recordingProvider{mu: &mu, events: &events, name: "b"}
	app := foundation.New(quietConfig()).WithProviders(a, b)
	app.OnShutdown(func(context.Context) error { a.record("hook"); return nil })

	if err := app.Boot(); err != nil {
		t.Fatal(err)
	}
	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := "a:register,b:register,a:boot,b:boot,a:hook,b:shutdown,a:shutdown"
	if got := strings.Join(events, ","); got != want {
		t.Fatalf("order = %s\nwant    %s", got, want)
	}
}

func TestProviderErrorsStopBoot(t *testing.T) {
	var (
		mu     sync.Mutex
		events []string
	)
	app := foundation.New(quietConfig()).WithProviders(recordingProvider{mu: &mu, events: &events, name: "x", fail: "boot"})
	err := app.Boot()
	if err == nil || !strings.Contains(err.Error(), "boot failed") {
		t.Fatalf("err = %v", err)
	}
	if again := app.Boot(); again != err { //nolint:errorlint // must be the identical error
		t.Fatal("Boot should return the first result on later calls")
	}
}

func TestRoutingAndContainer(t *testing.T) {
	app := foundation.New(quietConfig()).
		WithProviders(greeterProvider{}).
		WithRouting(foundation.Routing{
			Web: func(r *http.Router) {
				r.Get("/", func(c *http.Context) error { return c.String(200, "home") })
			},
			API: func(r *http.Router) {
				r.Get("/users/{id}", func(c *http.Context) error { return c.JSON(200, http.Map{"id": c.Param("id")}) })
				r.Get("/secret", func(c *http.Context) error { return http.ErrForbidden })
			},
		})
	h, err := app.Handler()
	if err != nil {
		t.Fatal(err)
	}

	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec
	}
	if rec := get("/"); rec.Body.String() != "home" || rec.Header().Get("X-Request-ID") == "" {
		t.Fatalf("web route: %q, default middleware should add a request ID", rec.Body.String())
	}
	if rec := get("/greet"); rec.Body.String() != "hello from the container" {
		t.Fatalf("provider route: %q", rec.Body.String())
	}
	if rec := get("/api/users/9"); !strings.Contains(rec.Body.String(), `"id":"9"`) {
		t.Fatalf("api route: %q", rec.Body.String())
	}
	for path, status := range map[string]int{"/api/secret": 403, "/api/nope": 404} {
		rec := get(path)
		var body map[string]any
		if json.Unmarshal(rec.Body.Bytes(), &body) != nil || rec.Code != status {
			t.Fatalf("%s: API errors must be JSON even without an Accept header: %d %q", path, rec.Code, rec.Body.String())
		}
	}
	if rec := get("/apinope"); strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatal("paths that merely start with the prefix text are not API paths")
	}

	// Core services are bound in the container.
	if container.MustMake[*foundation.Application](app.Container()) != app {
		t.Fatal("application not bound")
	}
	if container.MustMake[*http.Router](app.Container()) != app.Router() {
		t.Fatal("router not bound")
	}
}

func TestPanicsAreRecoveredByDefault(t *testing.T) {
	app := foundation.New(quietConfig()).WithRouting(foundation.Routing{
		Web: func(r *http.Router) { r.Get("/", func(c *http.Context) error { panic("oops") }) },
	})
	h, _ := app.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "oops") {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestServeAndGracefulShutdown(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	app := foundation.New(quietConfig()).WithRouting(foundation.Routing{
		Web: func(r *http.Router) {
			r.Get("/slow", func(c *http.Context) error {
				close(started)
				<-release
				return c.String(200, "finished")
			})
		},
	})
	var hookRan bool
	app.OnShutdown(func(context.Context) error { hookRan = true; return nil })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.ServeListener(ctx, ln) }()

	respCh := make(chan string, 1)
	go func() {
		resp, err := nethttp.Get("http://" + ln.Addr().String() + "/slow")
		if err != nil {
			respCh <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		respCh <- string(b)
	}()

	<-started
	cancel() // begin shutdown while a request is in flight
	time.Sleep(50 * time.Millisecond)
	close(release)

	if got := <-respCh; got != "finished" {
		t.Fatalf("in-flight request should complete during shutdown, got %q", got)
	}
	if err := <-done; err != nil {
		t.Fatalf("ServeListener: %v", err)
	}
	if !hookRan {
		t.Fatal("shutdown hook did not run")
	}
}

func TestDefaults(t *testing.T) {
	app := foundation.New(foundation.Config{})
	cfg := app.Config()
	if cfg.Env != "production" || cfg.Server.Addr != ":8000" || cfg.Server.ReadHeaderTimeout == 0 || cfg.Debug {
		t.Fatalf("unsafe or missing defaults: %+v", cfg)
	}
	if !app.IsProduction() || app.IsLocal() {
		t.Fatal("environment helpers")
	}
	if app.StoragePath("logs", "x.log") != filepath.Join("storage", "logs", "x.log") {
		t.Fatalf("StoragePath = %q", app.StoragePath("logs", "x.log"))
	}
}

type webProvider struct{}

func (webProvider) Register(app *foundation.Application) error {
	app.UseWeb(func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			c.SetHeader("X-Web", "provider")
			return next(c)
		}
	})
	return nil
}

func TestUseWeb(t *testing.T) {
	app := foundation.New(foundation.Config{}).WithProviders(webProvider{}).WithRouting(foundation.Routing{
		Web: func(r *http.Router) { r.Get("/", func(c *http.Context) error { return c.String(200, "web") }) },
		API: func(r *http.Router) { r.Get("/ping", func(c *http.Context) error { return c.String(200, "api") }) },
	})
	h, err := app.Handler()
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/": "provider", "/api/ping": ""} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Header().Get("X-Web") != want {
			t.Errorf("%s: X-Web = %q, want %q", path, rec.Header().Get("X-Web"), want)
		}
	}
}

func TestPublicFiles(t *testing.T) {
	public := fstest.MapFS{
		"robots.txt":     {Data: []byte("User-agent: *")},
		"assets/app.css": {Data: []byte("body{}")},
		".env":           {Data: []byte("SECRET=1")},
	}
	app := foundation.New(foundation.Config{}).WithRouting(foundation.Routing{
		Public: public,
		Web: func(r *http.Router) {
			r.Use(func(next http.HandlerFunc) http.HandlerFunc {
				return func(c *http.Context) error {
					c.SetHeader("X-Web", "1")
					return next(c)
				}
			})
			r.Get("/", func(c *http.Context) error { return c.String(200, "home") })
		},
	})
	h, err := app.Handler()
	if err != nil {
		t.Fatal(err)
	}
	get := func(method, p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
		return rec
	}
	if rec := get("GET", "/robots.txt"); rec.Code != 200 || rec.Body.String() != "User-agent: *" || rec.Header().Get("X-Web") != "" {
		t.Errorf("robots.txt = %d %q (web middleware must not run)", rec.Code, rec.Body)
	}
	if rec := get("GET", "/assets/app.css?v=abc"); rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("versioned asset = %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	for _, p := range []string{"/.env", "/assets", "/assets/", "/missing.js", "/../.env"} {
		if rec := get("GET", p); rec.Code != 404 {
			t.Errorf("%s = %d, want 404", p, rec.Code)
		}
	}
	if rec := get("POST", "/robots.txt"); rec.Code != 404 {
		t.Errorf("POST to a public file = %d", rec.Code)
	}
	if rec := get("GET", "/"); rec.Body.String() != "home" {
		t.Errorf("routes still win: %q", rec.Body)
	}
}
