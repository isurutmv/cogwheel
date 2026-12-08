// Package metrics exposes application metrics in the Prometheus text format:
// counters, gauges and histograms with labels, plus the HTTP, database, queue
// and Go runtime metrics Install records for you.
//
//	signups := metrics.NewCounter("app_signups_total", "Accounts created.", "plan")
//	signups.Inc("pro")
//
//	latency := metrics.NewHistogram("app_payment_seconds", "Time to charge a card.", nil, "provider")
//	defer latency.Since(time.Now(), "stripe")
//
// Scrape them at /metrics (or a separate address; see Install).
package metrics

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Registry holds metrics.
type Registry struct {
	mu      sync.RWMutex
	metrics map[string]metric
	order   []string
}

type metric interface {
	write(b *strings.Builder)
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{metrics: map[string]metric{}} }

// Default is the registry the package-level constructors use.
var Default = NewRegistry()

func (r *Registry) register(name string, m metric) metric {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.metrics[name]; ok {
		return existing // registering twice (an app booted twice) returns the first
	}
	r.metrics[name] = m
	r.order = append(r.order, name)
	return m
}

// Text renders every metric in the Prometheus text exposition format.
func (r *Registry) Text() string {
	r.mu.RLock()
	names := append([]string(nil), r.order...)
	r.mu.RUnlock()
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		r.mu.RLock()
		m := r.metrics[n]
		r.mu.RUnlock()
		m.write(&b)
	}
	return b.String()
}

// ---- values ------------------------------------------------------------------------------------

// atomicFloat is a float64 updated with compare-and-swap.
type atomicFloat struct{ bits atomic.Uint64 }

func (f *atomicFloat) add(v float64) {
	for {
		old := f.bits.Load()
		if f.bits.CompareAndSwap(old, math.Float64bits(math.Float64frombits(old)+v)) {
			return
		}
	}
}
func (f *atomicFloat) set(v float64) { f.bits.Store(math.Float64bits(v)) }
func (f *atomicFloat) get() float64  { return math.Float64frombits(f.bits.Load()) }

// family is a metric's series, one per set of label values.
type family[S any] struct {
	name, help, kind string
	labels           []string
	mu               sync.RWMutex
	series           map[string]*S
	values           map[string][]string
	newSeries        func() *S
}

func newFamily[S any](name, help, kind string, labels []string, newSeries func() *S) *family[S] {
	return &family[S]{name: name, help: help, kind: kind, labels: labels,
		series: map[string]*S{}, values: map[string][]string{}, newSeries: newSeries}
}

func (f *family[S]) get(values []string) *S {
	if len(values) != len(f.labels) {
		panic(fmt.Sprintf("metrics: %s takes %d label values (%s), got %d", f.name, len(f.labels), strings.Join(f.labels, ", "), len(values)))
	}
	key := strings.Join(values, "\xff")
	f.mu.RLock()
	s := f.series[key]
	f.mu.RUnlock()
	if s != nil {
		return s
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if s = f.series[key]; s == nil {
		s = f.newSeries()
		f.series[key] = s
		f.values[key] = append([]string(nil), values...)
	}
	return s
}

func (f *family[S]) header(b *strings.Builder) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", f.name, escapeHelp(f.help), f.name, f.kind)
}

// each visits the series in a stable order.
func (f *family[S]) each(fn func(labels string, s *S)) {
	f.mu.RLock()
	keys := make([]string, 0, len(f.series))
	for k := range f.series {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	type item struct {
		labels string
		s      *S
	}
	items := make([]item, len(keys))
	for i, k := range keys {
		items[i] = item{labelString(f.labels, f.values[k], "", ""), f.series[k]}
	}
	f.mu.RUnlock()
	for _, it := range items {
		fn(it.labels, it.s)
	}
}

func labelString(names, values []string, extraName, extraValue string) string {
	if len(names) == 0 && extraName == "" {
		return ""
	}
	parts := make([]string, 0, len(names)+1)
	for i, n := range names {
		parts = append(parts, n+`="`+escapeLabel(values[i])+`"`)
	}
	if extraName != "" {
		parts = append(parts, extraName+`="`+escapeLabel(extraValue)+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }
func escapeHelp(s string) string  { return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s) }

func formatFloat(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	case math.IsNaN(v):
		return "NaN"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// ---- counters ------------------------------------------------------------------------------------

// Counter is a value that only goes up, such as requests served.
type Counter struct{ f *family[atomicFloat] }

// NewCounter registers a counter in Default. Name it with a _total suffix.
func NewCounter(name, help string, labels ...string) *Counter {
	return Default.Counter(name, help, labels...)
}

// Counter registers a counter.
func (r *Registry) Counter(name, help string, labels ...string) *Counter {
	c := &Counter{newFamily(name, help, "counter", labels, func() *atomicFloat { return &atomicFloat{} })}
	return r.register(name, c).(*Counter)
}

// Inc adds one for the label values.
func (c *Counter) Inc(labelValues ...string) { c.f.get(labelValues).add(1) }

// Add adds v (which must not be negative) for the label values.
func (c *Counter) Add(v float64, labelValues ...string) {
	if v < 0 {
		panic("metrics: a counter can't go down")
	}
	c.f.get(labelValues).add(v)
}

// Value returns the current value for the label values.
func (c *Counter) Value(labelValues ...string) float64 { return c.f.get(labelValues).get() }

func (c *Counter) write(b *strings.Builder) {
	c.f.header(b)
	c.f.each(func(labels string, s *atomicFloat) {
		b.WriteString(c.f.name + labels + " " + formatFloat(s.get()) + "\n")
	})
}

// ---- gauges ----------------------------------------------------------------------------------------

// Gauge is a value that goes up and down, such as requests in flight.
type Gauge struct{ f *family[atomicFloat] }

// NewGauge registers a gauge in Default.
func NewGauge(name, help string, labels ...string) *Gauge {
	return Default.Gauge(name, help, labels...)
}

// Gauge registers a gauge.
func (r *Registry) Gauge(name, help string, labels ...string) *Gauge {
	g := &Gauge{newFamily(name, help, "gauge", labels, func() *atomicFloat { return &atomicFloat{} })}
	return r.register(name, g).(*Gauge)
}

// Set sets the value for the label values.
func (g *Gauge) Set(v float64, labelValues ...string) { g.f.get(labelValues).set(v) }

// Add adds v (negative to subtract).
func (g *Gauge) Add(v float64, labelValues ...string) { g.f.get(labelValues).add(v) }

// Inc adds one.
func (g *Gauge) Inc(labelValues ...string) { g.Add(1, labelValues...) }

// Dec subtracts one.
func (g *Gauge) Dec(labelValues ...string) { g.Add(-1, labelValues...) }

// Value returns the current value.
func (g *Gauge) Value(labelValues ...string) float64 { return g.f.get(labelValues).get() }

func (g *Gauge) write(b *strings.Builder) {
	g.f.header(b)
	g.f.each(func(labels string, s *atomicFloat) {
		b.WriteString(g.f.name + labels + " " + formatFloat(s.get()) + "\n")
	})
}

// gaugeFunc reports a value read when scraped.
type gaugeFunc struct {
	name, help string
	fn         func() float64
}

// NewGaugeFunc registers in Default a gauge whose value fn reports at scrape time.
func NewGaugeFunc(name, help string, fn func() float64) { Default.GaugeFunc(name, help, fn) }

// GaugeFunc registers a gauge whose value fn reports at scrape time.
func (r *Registry) GaugeFunc(name, help string, fn func() float64) {
	r.register(name, &gaugeFunc{name, help, fn})
}

func (g *gaugeFunc) write(b *strings.Builder) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s gauge\n%s %s\n", g.name, escapeHelp(g.help), g.name, g.name, formatFloat(g.fn()))
}

// ---- histograms --------------------------------------------------------------------------------------

// DefBuckets are the default histogram buckets, in seconds: 5ms to 10s.
var DefBuckets = []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10}

type histSeries struct {
	counts []atomic.Uint64 // per bucket, not cumulative; the last is +Inf
	sum    atomicFloat
	count  atomic.Uint64
}

// Histogram counts observations in buckets, such as request durations.
type Histogram struct {
	f       *family[histSeries]
	buckets []float64
}

// NewHistogram registers a histogram in Default; nil buckets means DefBuckets.
func NewHistogram(name, help string, buckets []float64, labels ...string) *Histogram {
	return Default.Histogram(name, help, buckets, labels...)
}

// Histogram registers a histogram; nil buckets means DefBuckets.
func (r *Registry) Histogram(name, help string, buckets []float64, labels ...string) *Histogram {
	if buckets == nil {
		buckets = DefBuckets
	}
	bs := append([]float64(nil), buckets...)
	sort.Float64s(bs)
	h := &Histogram{buckets: bs}
	h.f = newFamily(name, help, "histogram", labels, func() *histSeries {
		return &histSeries{counts: make([]atomic.Uint64, len(bs)+1)}
	})
	return r.register(name, h).(*Histogram)
}

// Observe records a value.
func (h *Histogram) Observe(v float64, labelValues ...string) {
	s := h.f.get(labelValues)
	i := sort.SearchFloat64s(h.buckets, v) // first bucket >= v
	s.counts[i].Add(1)
	s.sum.add(v)
	s.count.Add(1)
}

// Since records the seconds elapsed since start: defer h.Since(time.Now()).
func (h *Histogram) Since(start time.Time, labelValues ...string) {
	h.Observe(time.Since(start).Seconds(), labelValues...)
}

// Count returns how many values were observed.
func (h *Histogram) Count(labelValues ...string) uint64 { return h.f.get(labelValues).count.Load() }

func (h *Histogram) write(b *strings.Builder) {
	h.f.header(b)
	h.f.mu.RLock()
	keys := make([]string, 0, len(h.f.series))
	for k := range h.f.series {
		keys = append(keys, k)
	}
	h.f.mu.RUnlock()
	sort.Strings(keys)
	for _, k := range keys {
		h.f.mu.RLock()
		s, values := h.f.series[k], h.f.values[k]
		h.f.mu.RUnlock()
		var cum uint64
		for i, le := range h.buckets {
			cum += s.counts[i].Load()
			b.WriteString(h.f.name + "_bucket" + labelString(h.f.labels, values, "le", formatFloat(le)) + " " + strconv.FormatUint(cum, 10) + "\n")
		}
		cum += s.counts[len(h.buckets)].Load()
		b.WriteString(h.f.name + "_bucket" + labelString(h.f.labels, values, "le", "+Inf") + " " + strconv.FormatUint(cum, 10) + "\n")
		ls := labelString(h.f.labels, values, "", "")
		b.WriteString(h.f.name + "_sum" + ls + " " + formatFloat(s.sum.get()) + "\n")
		b.WriteString(h.f.name + "_count" + ls + " " + strconv.FormatUint(s.count.Load(), 10) + "\n")
	}
}
