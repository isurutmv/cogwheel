# Observability

Production apps need to say whether they are healthy, how they are doing and
where time goes. Cogwheel has health checks, Prometheus metrics and tracing built
in, with no dependencies.

## Health checks

New projects answer two endpoints, for load balancers and orchestrators
(Kubernetes probes, ECS, Fly, Render...):

| Endpoint | Answers |
|---|---|
| `GET /health` | `200 {"status":"ok"}` while the process is up (liveness) |
| `GET /ready` | `200` when every check passes, `503` otherwise (readiness) |

```json
{"status": "ok", "checks": {"database": {"status": "ok", "duration_ms": 1.2},
  "cache": {"status": "ok", "duration_ms": 0.3}, "queue": {"status": "ok", "duration_ms": 0.9}}}
```

`/ready` checks the database, the cache, the queue's storage and Redis (when a
driver uses it), each with a 3 second timeout, concurrently. In maintenance mode
it answers `503` so traffic drains, while `/health` keeps answering `200`.

Add your own checks in `InfrastructureServiceProvider.Boot`:

```go
checks = append(checks, health.Func("payments", func(ctx context.Context) error {
	return payments.Ping(ctx)
}))
```

## Metrics

Set `METRICS_ENABLED=true` to serve [Prometheus](https://prometheus.io) metrics.
They are served at `/metrics` on the app, or on their own listener with
`METRICS_ADDR=:9090` (recommended, so they aren't public). `METRICS_TOKEN`
requires `Authorization: Bearer <token>`.

Recorded for you:

| Metric | Labels |
|---|---|
| `cogwheel_http_requests_total` | `method`, `route` (the pattern, e.g. `/posts/{post}`), `status` |
| `cogwheel_http_request_duration_seconds` (histogram) | `method`, `route` |
| `cogwheel_http_requests_in_flight` | |
| `cogwheel_db_queries_total` | `connection`, `status` |
| `cogwheel_db_query_duration_seconds` (histogram) | `connection` |
| `cogwheel_queue_jobs_total` | `queue`, `job`, `status` |
| `cogwheel_queue_job_duration_seconds` (histogram) | `queue`, `job` |
| `go_goroutines`, `go_memstats_*`, `go_gc_cycles_total`, `process_start_time_seconds` | |
| `cogwheel_build_info` | `version`, `goversion` |

Routes are labeled by pattern, not path, so `/posts/1` and `/posts/2` are one
series; requests that match no route are `unmatched`.

Your own metrics:

```go
var signups = metrics.NewCounter("app_signups_total", "Accounts created.", "plan")
var charge = metrics.NewHistogram("app_charge_seconds", "Time to charge a card.", nil, "provider")
var depth = metrics.NewGauge("app_export_queue_depth", "Exports waiting.")

signups.Inc("pro")
defer charge.Since(time.Now(), "stripe")
depth.Set(float64(n))
metrics.NewGaugeFunc("app_open_carts", "Carts not checked out.", countOpenCarts)
```

Keep label values few (plans, providers, statuses), never user IDs or URLs:
every combination is a series Prometheus stores.

## Tracing

Set `OTEL_EXPORTER_OTLP_ENDPOINT` and every request becomes a trace, sent over
OTLP/HTTP to an [OpenTelemetry](https://opentelemetry.io) collector or any
backend that speaks it (Jaeger, Grafana Tempo, Honeycomb, Datadog, New Relic...):

```bash
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318
OTEL_EXPORTER_OTLP_HEADERS=x-honeycomb-team=your-key   # for hosted backends
OTEL_SERVICE_NAME=blog
OTEL_TRACES_SAMPLER_ARG=0.1                             # record 10% of new traces
```

Each trace has:

- a **server span** per request, named after its route (`GET /posts/{post}`), with
  the method, route, status and client address; failed (5xx) requests are marked
  as errors
- a **client span** per database query (`SELECT posts`), with its SQL
- a **consumer span** per queued job, in the trace of the request that queued it,
  even when a worker runs it later on another machine
- a **client span** per outgoing HTTP call made through `tracing.Transport`

Trace context travels in W3C `traceparent` headers: requests that arrive with one
continue the caller's trace, and `tracing.Transport` passes it on:

```go
client := &http.Client{Transport: tracing.Transport(nil)}
req, _ := http.NewRequestWithContext(c, "GET", "https://api.example.com/rates", nil) // c: the request
resp, err := client.Do(req)
```

Spans of your own:

```go
ctx, span := tracing.Start(c, "generate invoice")
defer span.End()
span.SetAttr("invoice.lines", len(lines))
if err != nil {
	span.RecordError(err)
}
```

With tracing off (no endpoint), `tracing.Start` returns a nil span whose methods
do nothing, so instrumented code costs almost nothing. Spans are sent in batches
every 2 seconds and on shutdown; if the collector can't keep up, spans are
dropped rather than slowing requests.

The sampling decision is made from the trace ID, so every service that sees a
trace makes the same choice, and traces that arrive with a decision keep it.
