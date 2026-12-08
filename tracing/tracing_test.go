package tracing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/apptest"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/queue"
)

func TestTraceparent(t *testing.T) {
	sc, ok := ParseTraceparent("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	if !ok || sc.TraceID.String() != "4bf92f3577b34da6a3ce929d0e0e4736" || sc.SpanID.String() != "00f067aa0ba902b7" || !sc.Sampled || !sc.Remote {
		t.Fatalf("parsed %+v %v", sc, ok)
	}
	if got := sc.Traceparent(); got != "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01" {
		t.Errorf("formatted %q", got)
	}
	for _, bad := range []string{"", "00-xyz-00f067aa0ba902b7-01", "ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01", "00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01"} {
		if _, ok := ParseTraceparent(bad); ok {
			t.Errorf("%q should be rejected", bad)
		}
	}
	if sc, _ := ParseTraceparent("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00"); sc.Sampled {
		t.Error("flags 00 isn't sampled")
	}
}

func TestSpansAndSampling(t *testing.T) {
	rec := &Recorder{}
	tr := NewTracer("svc", rec, 1)
	ctx, root := tr.Start(context.Background(), "root")
	_, child := tr.Start(ctx, "child", WithAttrs(Attr{"k", "v"}))
	child.RecordError(errors.New("nope"))
	child.End()
	root.End()
	root.End() // twice is fine
	spans := rec.Spans()
	if len(spans) != 2 || spans[0].Name != "child" || spans[0].Context.TraceID != spans[1].Context.TraceID ||
		spans[0].Parent != spans[1].Context.SpanID || !spans[0].Failed || spans[0].Events[0].Name != "exception" {
		t.Fatalf("spans = %+v", spans)
	}

	none := NewTracer("svc", rec, 0)
	_, s := none.Start(context.Background(), "unsampled")
	s.SetAttr("x", 1)
	s.End()
	if len(rec.Spans()) != 2 {
		t.Error("an unsampled span shouldn't be exported")
	}
	var nilSpan *Span
	nilSpan.SetAttr("x", 1)
	nilSpan.RecordError(errors.New("x"))
	nilSpan.End() // nil spans (tracing off) are safe

	half := NewTracer("svc", nil, 0.5)
	sampled := 0
	for range 2000 {
		if _, s := half.Start(context.Background(), "x"); s.Context().Sampled {
			sampled++
		}
	}
	if sampled < 850 || sampled > 1150 {
		t.Errorf("ratio 0.5 sampled %d of 2000", sampled)
	}
}

func TestOTLPExport(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var auth string
	srv := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		if r.URL.Path != "/v1/traces" || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(400)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		auth = r.Header.Get("X-Api-Key")
		mu.Unlock()
	}))
	defer srv.Close()

	exp := NewOTLP(OTLPConfig{Endpoint: srv.URL, Headers: ParseHeaders("X-Api-Key=abc, other=1"), Interval: time.Hour})
	tr := NewTracer("blog", exp, 1, Attr{"deployment.environment.name", "test"})
	ctx, root := tr.Start(context.Background(), "GET /posts", WithKind(KindServer))
	root.SetAttr("http.response.status_code", 500)
	root.SetAttr("ok", true)
	root.SetAttr("ratio", 0.5)
	_, q := tr.Start(ctx, "SELECT posts", WithKind(KindClient))
	q.End()
	root.Fail("Internal Server Error")
	root.End()
	if err := exp.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = exp.Shutdown(context.Background())

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 || auth != "abc" {
		t.Fatalf("exports = %d, api key %q", len(bodies), auth)
	}
	rs := bodies[0]["resourceSpans"].([]any)[0].(map[string]any)
	resAttrs := rs["resource"].(map[string]any)["attributes"].([]any)
	if a := resAttrs[0].(map[string]any); a["key"] != "service.name" || a["value"].(map[string]any)["stringValue"] != "blog" {
		t.Errorf("resource = %v", resAttrs)
	}
	spans := rs["scopeSpans"].([]any)[0].(map[string]any)["spans"].([]any)
	query, server := spans[0].(map[string]any), spans[1].(map[string]any)
	if server["kind"] != 2.0 || query["kind"] != 3.0 || len(server["traceId"].(string)) != 32 || len(server["spanId"].(string)) != 16 ||
		query["parentSpanId"] != server["spanId"] || server["parentSpanId"] != nil {
		t.Errorf("ids and kinds: server %v, query %v", server, query)
	}
	if _, ok := server["startTimeUnixNano"].(string); !ok {
		t.Error("times are strings in OTLP JSON")
	}
	if st := server["status"].(map[string]any); st["code"] != 2.0 || st["message"] != "Internal Server Error" {
		t.Errorf("status = %v", st)
	}
	values := map[string]any{}
	for _, a := range server["attributes"].([]any) {
		m := a.(map[string]any)
		values[m["key"].(string)] = m["value"]
	}
	if v := values["http.response.status_code"].(map[string]any); v["intValue"] != "500" {
		t.Errorf("int attribute = %v", v)
	}
	if v := values["ok"].(map[string]any); v["boolValue"] != true {
		t.Errorf("bool attribute = %v", v)
	}
	if v := values["ratio"].(map[string]any); v["doubleValue"] != 0.5 {
		t.Errorf("double attribute = %v", v)
	}
}

// ---- in an application ----------------------------------------------------------------------

type Report struct{}

func (Report) Handle(context.Context) error { return nil }

func init() { queue.Register(Report{}) }

type provider struct {
	rec *Recorder
	tr  **Tracer
}

func (p *provider) Register(app *foundation.Application) error {
	queue.Use(queue.NewManager(queue.Config{Default: "sync", Connections: map[string]queue.ConnectionConfig{
		"sync": {Driver: "sync"}, "later": {Driver: "memory"}}}))
	return nil
}

func (p *provider) Boot(app *foundation.Application) error {
	*p.tr = Install(app, Config{Exporter: p.rec})
	return nil
}

func newApp(t *testing.T, downstream string) (*apptest.App, *Recorder, *Tracer) {
	t.Cleanup(func() { Use(nil) })
	rec := &Recorder{}
	var tr *Tracer
	app := apptest.New(t, func() *foundation.Application {
		return foundation.New(foundation.Config{Name: "blog"}).
			WithProviders(&provider{rec: rec, tr: &tr}).
			WithRouting(foundation.Routing{Web: func(r *http.Router) {
				r.Get("/posts/{id}", func(c *http.Context) error {
					tr.query(database.QueryEvent{Ctx: c, SQL: `SELECT * FROM "posts" WHERE id = ?`, Connection: "main", Duration: time.Millisecond})
					_ = queue.Dispatch(c, Report{})
					_ = queue.Dispatch(c, Report{}, queue.OnConnection("later"))
					req, _ := nethttp.NewRequestWithContext(c, "GET", downstream, nil)
					if resp, err := (&nethttp.Client{Transport: Transport(nil)}).Do(req); err == nil {
						_ = resp.Body.Close()
					}
					return c.String(200, "ok")
				})
				r.Get("/boom", func(c *http.Context) error { return errors.New("boom") })
			}})
	})
	return app, rec, tr
}

func TestRequestTraces(t *testing.T) {
	var gotParent string
	down := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		gotParent = r.Header.Get("traceparent")
	}))
	defer down.Close()
	app, rec, _ := newApp(t, down.URL)

	incoming := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	app.NewClient().WithHeader("traceparent", incoming).Get("/posts/7").AssertOK()

	byName := map[string]RecordedSpan{}
	for _, s := range rec.Spans() {
		byName[s.Name] = s
	}
	req := byName["GET /posts/{id}"]
	if req.Kind != KindServer || req.Context.TraceID.String() != "4bf92f3577b34da6a3ce929d0e0e4736" || req.Parent.String() != "00f067aa0ba902b7" ||
		req.Attrs["http.route"] != "/posts/{id}" || req.Attrs["http.response.status_code"] != 200 {
		t.Fatalf("request span = %+v", req)
	}
	q := byName["SELECT posts"]
	if q.Kind != KindClient || q.Parent != req.Context.SpanID || q.Attrs["db.namespace"] != "main" {
		t.Errorf("query span = %+v (spans: %v)", q, names(rec))
	}
	job := byName["process tracing.Report"]
	if job.Kind != KindConsumer || job.Parent != req.Context.SpanID {
		t.Errorf("sync job span = %+v", job)
	}
	client := byName["GET "+strings.TrimPrefix(down.URL, "http://")]
	if client.Kind != KindClient || client.Parent != req.Context.SpanID || client.Attrs["http.response.status_code"] != 200 {
		t.Errorf("client span = %+v", client)
	}
	if sc, ok := ParseTraceparent(gotParent); !ok || sc.TraceID != req.Context.TraceID || sc.SpanID != client.Context.SpanID {
		t.Errorf("downstream got traceparent %q", gotParent)
	}

	// The job queued on "later" continues the trace when a worker runs it.
	m := queue.Default()
	if err := m.Work(context.Background(), queue.WorkerOptions{Connection: "later", StopWhenEmpty: true}); err != nil {
		t.Fatal(err)
	}
	var jobs []RecordedSpan
	for _, s := range rec.Spans() {
		if s.Name == "process tracing.Report" {
			jobs = append(jobs, s)
		}
	}
	if len(jobs) != 2 {
		t.Fatalf("job spans = %d, want the sync one and the worker's", len(jobs))
	}
	worker := jobs[1]
	if worker.Context.TraceID != req.Context.TraceID || worker.Parent != req.Context.SpanID || worker.Attrs["messaging.destination.name"] != "default" {
		t.Errorf("worker span = %+v, want it under the request span", worker)
	}
}

func TestFailedRequests(t *testing.T) {
	app, rec, _ := newApp(t, "http://127.0.0.1:1")
	app.Get("/boom").AssertStatus(500)
	s := rec.Spans()[0]
	if s.Name != "GET /boom" || !s.Failed || s.Attrs["http.response.status_code"] != 500 {
		t.Errorf("span = %+v", s)
	}
}

func names(r *Recorder) []string {
	var out []string
	for _, s := range r.Spans() {
		out = append(out, s.Name)
	}
	return out
}
