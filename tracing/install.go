package tracing

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/foundation"
	thttp "github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/queue"
)

// Config configures Install.
type Config struct {
	// Endpoint is the OTLP/HTTP collector, e.g. http://localhost:4318. Empty
	// (and no Exporter) leaves tracing off.
	Endpoint string
	// Headers are sent with exports (an API key, for hosted backends).
	Headers map[string]string
	// Service names the service (default: the app's name).
	Service string
	// SampleRatio is the share of new traces recorded, 0 to 1 (default 1).
	// Traces that arrive with a sampling decision keep it.
	SampleRatio float64
	// Exporter replaces the OTLP exporter (tests use a Recorder).
	Exporter Exporter
}

// Install traces the application's requests, with spans for their database
// queries and the jobs they queue, and exports them. It does nothing without
// an Endpoint or Exporter. Call it in a provider's Boot.
func Install(app *foundation.Application, cfg Config) *Tracer {
	if cfg.Endpoint == "" && cfg.Exporter == nil {
		return nil
	}
	if cfg.Service == "" {
		cfg.Service = app.Config().Name
	}
	if cfg.SampleRatio == 0 {
		cfg.SampleRatio = 1
	}
	exp := cfg.Exporter
	if exp == nil {
		exp = NewOTLP(OTLPConfig{Endpoint: cfg.Endpoint, Headers: cfg.Headers, Logger: app.Logger()})
	}
	t := NewTracer(cfg.Service, exp, cfg.SampleRatio,
		Attr{"deployment.environment.name", app.Environment()},
		Attr{"telemetry.sdk.name", "cogwheel"},
		Attr{"telemetry.sdk.language", "go"},
		Attr{"telemetry.sdk.version", foundation.Version})
	Use(t)
	app.OnShutdown(func(ctx context.Context) error {
		Use(nil)
		return t.Shutdown(ctx)
	})

	app.Router().Use(t.Middleware())
	if m, err := container.Make[*database.Manager](app.Container()); err == nil {
		m.Listen(t.query)
	}
	if q := queue.Default(); q != nil {
		q.OnPush(func(ctx context.Context, p *queue.Payload) {
			if s := FromContext(ctx); s != nil && s.ctx.TraceID.IsValid() {
				if p.Meta == nil {
					p.Meta = map[string]string{}
				}
				p.Meta["traceparent"] = s.ctx.Traceparent()
			}
		})
		q.OnJobStart(t.jobStart)
		q.OnJob(func(ctx context.Context, e queue.JobEvent) {
			if s := FromContext(ctx); s != nil && s.kind == KindConsumer {
				s.RecordError(e.Err)
				s.End()
			}
		})
	}
	return t
}

// Middleware traces each request, continuing the trace of a traceparent
// header. Install adds it globally.
func (t *Tracer) Middleware() thttp.Middleware {
	return func(next thttp.HandlerFunc) thttp.HandlerFunc {
		return func(c *thttp.Context) error {
			req := c.Request()
			opts := []SpanOption{WithKind(KindServer)}
			if parent, ok := Extract(req.Header); ok {
				opts = append(opts, WithParent(parent))
			}
			ctx, span := t.Start(req.Context(), req.Method, opts...)
			c.SetRequest(req.WithContext(ctx))
			span.SetAttr("http.request.method", req.Method)
			span.SetAttr("url.path", req.URL.Path)
			span.SetAttr("url.scheme", scheme(req))
			span.SetAttr("client.address", c.IP())
			if ua := req.UserAgent(); ua != "" {
				span.SetAttr("user_agent.original", ua)
			}
			err := next(c)
			if err != nil {
				c.Error(err) // render it now, to know the status
				err = nil
			}
			status := c.Response().Status()
			if rt := c.Route(); rt != nil {
				span.SetName(req.Method + " " + rt.Pattern())
				span.SetAttr("http.route", rt.Pattern())
			}
			span.SetAttr("http.response.status_code", status)
			if status >= 500 {
				span.Fail(http.StatusText(status))
			}
			span.End()
			return err
		}
	}
}

func scheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

var sqlTarget = regexp.MustCompile(`(?is)^\s*(\w+)(?:.*?\b(?:from|into|update|table)\s+["` + "`" + `]?([\w.]+))?`)

// query records a query as a span of the request or job that ran it.
func (t *Tracer) query(e database.QueryEvent) {
	parent := FromContext(e.Ctx)
	if !parent.Recording() {
		return
	}
	name := "query"
	if m := sqlTarget.FindStringSubmatch(e.SQL); m != nil {
		name = strings.ToUpper(m[1])
		if m[2] != "" {
			name += " " + m[2]
		}
	}
	end := time.Now()
	_, span := t.Start(e.Ctx, name, WithKind(KindClient), WithStart(end.Add(-e.Duration)),
		WithAttrs(Attr{"db.query.text", e.SQL}, Attr{"db.namespace", e.Connection}))
	span.RecordError(e.Err)
	span.EndAt(end)
}

// jobStart starts a job's span, continuing the trace that queued it.
func (t *Tracer) jobStart(ctx context.Context, info queue.Info) context.Context {
	opts := []SpanOption{WithKind(KindConsumer), WithAttrs(
		Attr{"messaging.system", "cogwheel"},
		Attr{"messaging.destination.name", info.Queue},
		Attr{"messaging.message.id", info.UUID},
		Attr{"cogwheel.job.attempt", info.Attempts},
	)}
	if FromContext(ctx) == nil { // on a worker: continue the dispatcher's trace
		if parent, ok := ParseTraceparent(info.Meta["traceparent"]); ok {
			opts = append(opts, WithParent(parent))
		}
	}
	ctx, _ = t.Start(ctx, "process "+info.Name, opts...)
	return ctx
}

// Transport traces outgoing HTTP requests and passes the trace on in a
// traceparent header:
//
//	client := &http.Client{Transport: tracing.Transport(nil)}
//
// Pass the request's context (NewRequestWithContext) so its spans nest.
func Transport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return roundTripper{base}
}

type roundTripper struct{ base http.RoundTripper }

func (rt roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if FromContext(req.Context()) == nil {
		return rt.base.RoundTrip(req)
	}
	ctx, span := Start(req.Context(), req.Method+" "+req.URL.Host, WithKind(KindClient), WithAttrs(
		Attr{"http.request.method", req.Method}, Attr{"url.full", req.URL.Redacted()}, Attr{"server.address", req.URL.Hostname()}))
	req = req.Clone(ctx)
	Inject(ctx, req.Header)
	resp, err := rt.base.RoundTrip(req)
	if err != nil {
		span.RecordError(err)
	} else {
		span.SetAttr("http.response.status_code", resp.StatusCode)
		if resp.StatusCode >= 500 {
			span.Fail(resp.Status)
		}
	}
	span.End()
	return resp, err
}
