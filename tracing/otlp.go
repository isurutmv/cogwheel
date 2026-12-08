package tracing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// OTLPConfig configures the OTLP exporter.
type OTLPConfig struct {
	// Endpoint is the collector's base URL, e.g. http://localhost:4318
	// (OTEL_EXPORTER_OTLP_ENDPOINT); /v1/traces is added unless the URL ends
	// with it.
	Endpoint string
	// Headers are sent with every export (OTEL_EXPORTER_OTLP_HEADERS), such as
	// an API key.
	Headers map[string]string
	// BatchSize and Interval bound how long spans wait to be sent (512, 2s).
	BatchSize int
	Interval  time.Duration
	// QueueSize is how many spans may wait; more are dropped (2048).
	QueueSize int
	Client    *http.Client
	Logger    *slog.Logger
	// Resource describes the service (from the tracer when empty).
	Resource []Attr
	Scope    string
}

// OTLP exports spans in batches over OTLP/HTTP, in its JSON encoding.
type OTLP struct {
	cfg      OTLPConfig
	url      string
	spans    chan *Span
	flushReq chan chan struct{}
	done     chan struct{}
	stopped  atomic.Bool
	dropped  atomic.Int64
	wg       sync.WaitGroup
}

// NewOTLP starts an exporter.
func NewOTLP(cfg OTLPConfig) *OTLP {
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 512
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 2 * time.Second
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 2048
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 10 * time.Second}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Scope == "" {
		cfg.Scope = "github.com/isurutmv/cogwheel"
	}
	url := strings.TrimRight(cfg.Endpoint, "/")
	if !strings.HasSuffix(url, "/v1/traces") {
		url += "/v1/traces"
	}
	e := &OTLP{cfg: cfg, url: url, spans: make(chan *Span, cfg.QueueSize), flushReq: make(chan chan struct{}), done: make(chan struct{})}
	e.wg.Add(1)
	go e.loop()
	return e
}

// Export queues a span; when the queue is full the span is dropped.
func (e *OTLP) Export(s *Span) {
	if e.stopped.Load() {
		return
	}
	select {
	case e.spans <- s:
	default:
		e.dropped.Add(1)
	}
}

// Dropped returns how many spans were dropped because the queue was full.
func (e *OTLP) Dropped() int64 { return e.dropped.Load() }

// Flush sends what is queued now.
func (e *OTLP) Flush(ctx context.Context) error {
	ack := make(chan struct{})
	select {
	case e.flushReq <- ack:
	case <-ctx.Done():
		return ctx.Err()
	case <-e.done:
		return nil
	}
	select {
	case <-ack:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Shutdown sends what is queued and stops.
func (e *OTLP) Shutdown(ctx context.Context) error {
	if e.stopped.Swap(true) {
		return nil
	}
	close(e.done)
	finished := make(chan struct{})
	go func() { e.wg.Wait(); close(finished) }()
	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *OTLP) loop() {
	defer e.wg.Done()
	t := time.NewTicker(e.cfg.Interval)
	defer t.Stop()
	var batch []*Span
	send := func() {
		if len(batch) > 0 {
			if err := e.send(batch); err != nil {
				e.cfg.Logger.Warn("tracing: export failed", "spans", len(batch), "error", err)
			}
			batch = nil
		}
	}
	for {
		select {
		case s := <-e.spans:
			batch = append(batch, s)
			if len(batch) >= e.cfg.BatchSize {
				send()
			}
		case <-t.C:
			send()
		case ack := <-e.flushReq:
			batch = append(batch, e.drain()...)
			send()
			close(ack)
		case <-e.done:
			batch = append(batch, e.drain()...)
			send()
			return
		}
	}
}

func (e *OTLP) drain() []*Span {
	var out []*Span
	for {
		select {
		case s := <-e.spans:
			out = append(out, s)
		default:
			return out
		}
	}
}

func (e *OTLP) send(batch []*Span) error {
	body, err := json.Marshal(encode(batch, e.cfg.Resource, e.cfg.Scope))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range e.cfg.Headers {
		req.Header.Set(k, v)
	}
	resp, err := e.cfg.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("collector answered %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	return nil
}

// ParseHeaders reads OTEL_EXPORTER_OTLP_HEADERS ("key=value,key2=value2").
func ParseHeaders(s string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(pair, "=")
		if k = strings.TrimSpace(k); ok && k != "" {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

// ---- the OTLP JSON encoding ---------------------------------------------------------------

type otlpValue map[string]any

type otlpAttr struct {
	Key   string    `json:"key"`
	Value otlpValue `json:"value"`
}

func value(v any) otlpValue {
	switch x := v.(type) {
	case string:
		return otlpValue{"stringValue": x}
	case bool:
		return otlpValue{"boolValue": x}
	case int:
		return otlpValue{"intValue": strconv.Itoa(x)}
	case int64:
		return otlpValue{"intValue": strconv.FormatInt(x, 10)}
	case int32:
		return otlpValue{"intValue": strconv.FormatInt(int64(x), 10)}
	case uint32:
		return otlpValue{"intValue": strconv.FormatUint(uint64(x), 10)}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return otlpValue{"stringValue": strconv.FormatFloat(x, 'g', -1, 64)}
		}
		return otlpValue{"doubleValue": x}
	case []string:
		vals := make([]otlpValue, len(x))
		for i, s := range x {
			vals[i] = otlpValue{"stringValue": s}
		}
		return otlpValue{"arrayValue": map[string]any{"values": vals}}
	case error:
		return otlpValue{"stringValue": x.Error()}
	}
	return otlpValue{"stringValue": fmt.Sprint(v)}
}

func attrs(list []Attr) []otlpAttr {
	out := make([]otlpAttr, len(list))
	for i, a := range list {
		out[i] = otlpAttr{a.Key, value(a.Value)}
	}
	return out
}

func nanos(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

// encode builds an ExportTraceServiceRequest, grouping spans by tracer.
func encode(spans []*Span, resource []Attr, scope string) map[string]any {
	type group struct {
		resource []Attr
		spans    []map[string]any
	}
	var groups []*group
	byTracer := map[*Tracer]*group{}
	for _, s := range spans {
		g := byTracer[s.tracer]
		if g == nil {
			res := resource
			if len(res) == 0 && s.tracer != nil {
				res = s.tracer.attrs
			}
			g = &group{resource: res}
			byTracer[s.tracer] = g
			groups = append(groups, g)
		}
		s.mu.Lock()
		span := map[string]any{
			"traceId":           s.ctx.TraceID.String(),
			"spanId":            s.ctx.SpanID.String(),
			"name":              s.name,
			"kind":              int(s.kind),
			"startTimeUnixNano": nanos(s.start),
			"endTimeUnixNano":   nanos(s.end),
			"attributes":        attrs(s.attrs),
		}
		if s.parent.IsValid() {
			span["parentSpanId"] = s.parent.String()
		}
		if s.failed {
			span["status"] = map[string]any{"code": 2, "message": s.errorMsg}
		}
		if len(s.events) > 0 {
			evs := make([]map[string]any, len(s.events))
			for i, ev := range s.events {
				evs[i] = map[string]any{"name": ev.Name, "timeUnixNano": nanos(ev.Time), "attributes": attrs(ev.Attrs)}
			}
			span["events"] = evs
		}
		s.mu.Unlock()
		g.spans = append(g.spans, span)
	}
	out := make([]map[string]any, len(groups))
	for i, g := range groups {
		out[i] = map[string]any{
			"resource":   map[string]any{"attributes": attrs(g.resource)},
			"scopeSpans": []any{map[string]any{"scope": map[string]any{"name": scope}, "spans": g.spans}},
		}
	}
	return map[string]any{"resourceSpans": out}
}

// ---- for tests -------------------------------------------------------------------------------

// Recorder keeps exported spans in memory, for tests.
type Recorder struct {
	mu    sync.Mutex
	spans []*Span
}

// Export implements Exporter.
func (r *Recorder) Export(s *Span) {
	r.mu.Lock()
	r.spans = append(r.spans, s)
	r.mu.Unlock()
}

// Shutdown implements Exporter.
func (r *Recorder) Shutdown(context.Context) error { return nil }

// Spans returns the exported spans, in the order they ended.
func (r *Recorder) Spans() []RecordedSpan {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]RecordedSpan, len(r.spans))
	for i, s := range r.spans {
		s.mu.Lock()
		out[i] = RecordedSpan{Name: s.name, Kind: s.kind, Context: s.ctx, Parent: s.parent, Start: s.start, End: s.end,
			Attrs: map[string]any{}, Failed: s.failed, Error: s.errorMsg, Events: append([]Event(nil), s.events...)}
		for _, a := range s.attrs {
			out[i].Attrs[a.Key] = a.Value
		}
		s.mu.Unlock()
	}
	return out
}

// RecordedSpan is an exported span as a Recorder keeps it.
type RecordedSpan struct {
	Name    string
	Kind    Kind
	Context SpanContext
	Parent  SpanID
	Start   time.Time
	End     time.Time
	Attrs   map[string]any
	Failed  bool
	Error   string
	Events  []Event
}
