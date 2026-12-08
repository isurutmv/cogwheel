package metrics_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/apptest"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/metrics"
	"github.com/isurutmv/cogwheel/queue"
)

func TestTextFormat(t *testing.T) {
	r := metrics.NewRegistry()
	c := r.Counter("app_signups_total", "Accounts created.", "plan")
	c.Inc("pro")
	c.Add(2, "free")
	c.Inc("pro")
	g := r.Gauge("app_queue_depth", "Jobs waiting.")
	g.Set(7)
	g.Dec()
	h := r.Histogram("app_payment_seconds", "Time to charge.", []float64{0.1, 1}, "provider")
	h.Observe(0.05, "stripe")
	h.Observe(0.5, "stripe")
	h.Observe(3, "stripe")
	r.GaugeFunc("app_answer", "The answer.", func() float64 { return 42 })
	l := r.Counter("app_weird_total", "Escaping.", "v")
	l.Inc("a\"b\\c\nd")

	want := `# HELP app_answer The answer.
# TYPE app_answer gauge
app_answer 42
# HELP app_payment_seconds Time to charge.
# TYPE app_payment_seconds histogram
app_payment_seconds_bucket{provider="stripe",le="0.1"} 1
app_payment_seconds_bucket{provider="stripe",le="1"} 2
app_payment_seconds_bucket{provider="stripe",le="+Inf"} 3
app_payment_seconds_sum{provider="stripe"} 3.55
app_payment_seconds_count{provider="stripe"} 3
# HELP app_queue_depth Jobs waiting.
# TYPE app_queue_depth gauge
app_queue_depth 6
# HELP app_signups_total Accounts created.
# TYPE app_signups_total counter
app_signups_total{plan="free"} 2
app_signups_total{plan="pro"} 2
# HELP app_weird_total Escaping.
# TYPE app_weird_total counter
app_weird_total{v="a\"b\\c\nd"} 1
`
	if got := r.Text(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if c.Value("pro") != 2 || g.Value() != 6 || h.Count("stripe") != 3 {
		t.Error("values")
	}
	// Registering again returns the existing metric.
	if r.Counter("app_signups_total", "x", "plan") != c {
		t.Error("re-registering should return the first counter")
	}
}

func TestWrongLabelCountPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("expected a panic")
		}
	}()
	metrics.NewRegistry().Counter("x_total", "x", "a").Inc()
}

type Work struct{ Fail bool }

func (w Work) Handle(context.Context) error {
	if w.Fail {
		return errors.New("no")
	}
	return nil
}

func init() { queue.Register(Work{}) }

type provider struct {
	reg   *metrics.Registry
	token string
}

func (p *provider) Register(app *foundation.Application) error {
	queue.Use(queue.NewManager(queue.Config{Default: "sync", Connections: map[string]queue.ConnectionConfig{"sync": {Driver: "sync"}}}))
	return nil
}

func (p *provider) Boot(app *foundation.Application) error {
	return metrics.Install(app, metrics.Config{Registry: p.reg, Token: p.token})
}

func newApp(t *testing.T, token string) (*apptest.App, *metrics.Registry) {
	reg := metrics.NewRegistry()
	app := apptest.New(t, func() *foundation.Application {
		return foundation.New(foundation.Config{Name: "M"}).
			WithProviders(&provider{reg: reg, token: token}).
			WithRouting(foundation.Routing{Web: func(r *http.Router) {
				r.Get("/posts/{id}", func(c *http.Context) error {
					time.Sleep(time.Millisecond)
					return c.String(200, "ok")
				})
				r.Get("/boom", func(c *http.Context) error { return errors.New("boom") })
				r.Get("/jobs", func(c *http.Context) error {
					_ = queue.Dispatch(c, Work{})
					_ = queue.Dispatch(c, Work{Fail: true})
					return c.NoContent(204)
				})
			}})
	})
	return app, reg
}

func TestInstallRecordsAndServes(t *testing.T) {
	app, _ := newApp(t, "")
	app.Get("/posts/1").AssertOK()
	app.Get("/posts/2").AssertOK()
	app.Get("/boom").AssertStatus(500)
	app.Get("/nope").AssertNotFound()
	app.Get("/jobs").AssertNoContent()

	body := app.Get("/metrics").AssertOK().AssertHeader("Content-Type", "text/plain; version=0.0.4; charset=utf-8").Body()
	for _, want := range []string{
		`cogwheel_http_requests_total{method="GET",route="/posts/{id}",status="200"} 2`,
		`cogwheel_http_requests_total{method="GET",route="/boom",status="500"} 1`,
		`cogwheel_http_requests_total{method="GET",route="unmatched",status="404"} 1`,
		`cogwheel_http_request_duration_seconds_count{method="GET",route="/posts/{id}"} 2`,
		`cogwheel_queue_jobs_total{queue="default",job="metrics_test.Work",status="done"} 1`,
		`cogwheel_queue_jobs_total{queue="default",job="metrics_test.Work",status="failed"} 1`,
		"cogwheel_http_requests_in_flight 0",
		"go_goroutines ",
		`cogwheel_build_info{version="`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s in:\n%s", want, body)
		}
	}
	if strings.Contains(body, `route="/metrics"`) {
		t.Error("scrapes shouldn't count themselves")
	}
}

func TestToken(t *testing.T) {
	app, _ := newApp(t, "s3cret")
	app.Get("/metrics").AssertUnauthorized()
	app.NewClient().WithToken("s3cret").Get("/metrics").AssertOK()
}
