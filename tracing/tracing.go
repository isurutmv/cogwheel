// Package tracing records where requests spend their time as OpenTelemetry
// traces: a span for each request, with child spans for its database queries,
// the jobs it queues and the HTTP calls it makes, exported over OTLP to any
// OpenTelemetry collector or backend (Jaeger, Tempo, Honeycomb, Datadog...).
// Trace context travels in W3C traceparent headers, so a trace continues
// across services.
//
// It has no dependencies; Install wires it into an application:
//
//	tracing.Install(app, tracing.Config{Endpoint: "http://localhost:4318", Service: "blog"})
//
// Your own spans:
//
//	ctx, span := tracing.Start(ctx, "charge card")
//	defer span.End()
//	span.SetAttr("payment.provider", "stripe")
package tracing

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// TraceID and SpanID identify traces and spans.
type (
	TraceID [16]byte
	SpanID  [8]byte
)

func (t TraceID) String() string { return hex.EncodeToString(t[:]) }
func (s SpanID) String() string  { return hex.EncodeToString(s[:]) }

// IsValid reports whether the ID isn't all zeros.
func (t TraceID) IsValid() bool { return t != TraceID{} }

// IsValid reports whether the ID isn't all zeros.
func (s SpanID) IsValid() bool { return s != SpanID{} }

// Kind is what a span represents.
type Kind int

// Span kinds, as OpenTelemetry numbers them.
const (
	KindInternal Kind = 1
	KindServer   Kind = 2
	KindClient   Kind = 3
	KindProducer Kind = 4
	KindConsumer Kind = 5
)

// SpanContext is what propagates: the trace and span IDs and whether the trace
// is sampled.
type SpanContext struct {
	TraceID TraceID
	SpanID  SpanID
	Sampled bool
	Remote  bool
}

// Attr is a span attribute.
type Attr struct {
	Key   string
	Value any // string, bool, int, int64, float64 (others are formatted)
}

// Event is something that happened during a span, such as an exception.
type Event struct {
	Name  string
	Time  time.Time
	Attrs []Attr
}

// Span is a timed operation. Spans that aren't sampled record nothing.
type Span struct {
	tracer   *Tracer
	ctx      SpanContext
	parent   SpanID
	name     string
	kind     Kind
	start    time.Time
	end      time.Time
	mu       sync.Mutex
	attrs    []Attr
	events   []Event
	errorMsg string
	failed   bool
	ended    atomic.Bool
}

// Context returns the span's IDs.
func (s *Span) Context() SpanContext {
	if s == nil {
		return SpanContext{}
	}
	return s.ctx
}

// Recording reports whether the span is sampled (and so worth decorating).
func (s *Span) Recording() bool { return s != nil && s.ctx.Sampled && !s.ended.Load() }

// SetAttr sets an attribute.
func (s *Span) SetAttr(key string, value any) {
	if !s.Recording() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.attrs {
		if s.attrs[i].Key == key {
			s.attrs[i].Value = value
			return
		}
	}
	s.attrs = append(s.attrs, Attr{key, value})
}

// SetName renames the span (a request's span is named after its route once
// it is known).
func (s *Span) SetName(name string) {
	if s.Recording() {
		s.mu.Lock()
		s.name = name
		s.mu.Unlock()
	}
}

// AddEvent records an event.
func (s *Span) AddEvent(name string, attrs ...Attr) {
	if !s.Recording() {
		return
	}
	s.mu.Lock()
	s.events = append(s.events, Event{Name: name, Time: time.Now(), Attrs: attrs})
	s.mu.Unlock()
}

// RecordError marks the span failed and records err as an exception event.
func (s *Span) RecordError(err error) {
	if err == nil || !s.Recording() {
		return
	}
	s.AddEvent("exception", Attr{"exception.type", fmt.Sprintf("%T", err)}, Attr{"exception.message", err.Error()})
	s.Fail(err.Error())
}

// Fail marks the span failed with a message.
func (s *Span) Fail(message string) {
	if !s.Recording() {
		return
	}
	s.mu.Lock()
	s.failed, s.errorMsg = true, message
	s.mu.Unlock()
}

// End finishes the span and hands it to the exporter.
func (s *Span) End() { s.EndAt(time.Now()) }

// EndAt finishes the span at a given time.
func (s *Span) EndAt(t time.Time) {
	if s == nil || s.ended.Swap(true) {
		return
	}
	s.end = t
	if s.ctx.Sampled && s.tracer != nil && s.tracer.exporter != nil {
		s.tracer.exporter.Export(s)
	}
}

// ---- the tracer ---------------------------------------------------------------------------

// Tracer starts spans and exports them.
type Tracer struct {
	exporter Exporter
	service  string
	ratio    float64
	attrs    []Attr
}

// Exporter receives ended, sampled spans.
type Exporter interface {
	Export(s *Span)
	Shutdown(ctx context.Context) error
}

// NewTracer returns a tracer that samples ratio (0 to 1) of new traces and
// follows the decision of incoming ones. Resource attributes describe the
// service (service.name is added).
func NewTracer(service string, exporter Exporter, ratio float64, resource ...Attr) *Tracer {
	return &Tracer{exporter: exporter, service: service, ratio: ratio,
		attrs: append([]Attr{{"service.name", service}}, resource...)}
}

var current atomic.Pointer[Tracer]

// Use makes t the tracer Start uses (nil turns tracing off).
func Use(t *Tracer) { current.Store(t) }

// Default returns the current tracer, or nil when tracing is off.
func Default() *Tracer { return current.Load() }

type spanKey struct{}

// ContextWith returns ctx carrying span.
func ContextWith(ctx context.Context, span *Span) context.Context {
	return context.WithValue(ctx, spanKey{}, span)
}

// FromContext returns the span in ctx, or nil.
func FromContext(ctx context.Context) *Span {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(spanKey{}).(*Span)
	return s
}

// SpanOption configures a new span.
type SpanOption func(*spanConfig)

type spanConfig struct {
	kind   Kind
	start  time.Time
	parent *SpanContext
	attrs  []Attr
}

// WithKind sets the span's kind (default internal).
func WithKind(k Kind) SpanOption { return func(c *spanConfig) { c.kind = k } }

// WithStart sets the start time, for operations timed elsewhere.
func WithStart(t time.Time) SpanOption { return func(c *spanConfig) { c.start = t } }

// WithParent continues a remote trace (from Extract) instead of ctx's.
func WithParent(sc SpanContext) SpanOption { return func(c *spanConfig) { c.parent = &sc } }

// WithAttrs sets attributes.
func WithAttrs(attrs ...Attr) SpanOption { return func(c *spanConfig) { c.attrs = attrs } }

// Start starts a span as a child of the span in ctx (or a new trace) with the
// current tracer. With tracing off it returns ctx and a nil span, whose
// methods do nothing.
func Start(ctx context.Context, name string, opts ...SpanOption) (context.Context, *Span) {
	t := Default()
	if t == nil {
		return ctx, nil
	}
	return t.Start(ctx, name, opts...)
}

// Start starts a span with this tracer.
func (t *Tracer) Start(ctx context.Context, name string, opts ...SpanOption) (context.Context, *Span) {
	cfg := spanConfig{kind: KindInternal}
	for _, o := range opts {
		o(&cfg)
	}
	var parent SpanContext
	if cfg.parent != nil {
		parent = *cfg.parent
	} else if p := FromContext(ctx); p != nil {
		parent = p.ctx
	}
	s := &Span{tracer: t, name: name, kind: cfg.kind, start: cfg.start, attrs: cfg.attrs}
	if s.start.IsZero() {
		s.start = time.Now()
	}
	if parent.TraceID.IsValid() {
		s.ctx = SpanContext{TraceID: parent.TraceID, Sampled: parent.Sampled}
		s.parent = parent.SpanID
	} else {
		_, _ = rand.Read(s.ctx.TraceID[:])
		s.ctx.Sampled = t.sample(s.ctx.TraceID)
	}
	_, _ = rand.Read(s.ctx.SpanID[:])
	return ContextWith(ctx, s), s
}

// sample decides from the trace ID, so every service decides the same way.
func (t *Tracer) sample(id TraceID) bool {
	switch {
	case t.ratio >= 1:
		return true
	case t.ratio <= 0:
		return false
	}
	return float64(binary.BigEndian.Uint64(id[8:])>>11)/(1<<53) < t.ratio
}

// Shutdown flushes the exporter.
func (t *Tracer) Shutdown(ctx context.Context) error {
	if t == nil || t.exporter == nil {
		return nil
	}
	return t.exporter.Shutdown(ctx)
}

// ---- W3C trace context -----------------------------------------------------------------------

// Traceparent formats a span context as a W3C traceparent header value.
func (sc SpanContext) Traceparent() string {
	flags := "00"
	if sc.Sampled {
		flags = "01"
	}
	return "00-" + sc.TraceID.String() + "-" + sc.SpanID.String() + "-" + flags
}

// ParseTraceparent reads a W3C traceparent header value.
func ParseTraceparent(v string) (SpanContext, bool) {
	parts := strings.Split(strings.TrimSpace(v), "-")
	if len(parts) < 4 || len(parts[0]) != 2 || parts[0] == "ff" || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return SpanContext{}, false
	}
	var sc SpanContext
	if _, err := hex.Decode(sc.TraceID[:], []byte(parts[1])); err != nil {
		return SpanContext{}, false
	}
	if _, err := hex.Decode(sc.SpanID[:], []byte(parts[2])); err != nil {
		return SpanContext{}, false
	}
	flags, err := hex.DecodeString(parts[3])
	if err != nil || !sc.TraceID.IsValid() || !sc.SpanID.IsValid() {
		return SpanContext{}, false
	}
	sc.Sampled = flags[0]&1 == 1
	sc.Remote = true
	return sc, true
}

// Extract reads the trace context of an incoming request.
func Extract(h http.Header) (SpanContext, bool) { return ParseTraceparent(h.Get("traceparent")) }

// Inject adds the trace context of ctx's span to outgoing headers.
func Inject(ctx context.Context, h http.Header) {
	if s := FromContext(ctx); s != nil && s.ctx.TraceID.IsValid() {
		h.Set("traceparent", s.ctx.Traceparent())
	}
}
