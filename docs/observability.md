# Observability

Production apps need to say whether they are healthy, how they are doing and
where time goes. Torque has health checks, Prometheus metrics and tracing built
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
| `torque_http_requests_total` | `method`, `route` (the pattern, e.g. `/posts/{post}`), `status` |
| `torque_http_request_duration_seconds` (histogram) | `method`, `route` |
| `torque_http_requests_in_flight` | |
| `torque_db_queries_total` | `connection`, `status` |
| `torque_db_query_duration_seconds` (histogram) | `connection` |
| `torque_queue_jobs_total` | `queue`, `job`, `status` |
| `torque_queue_job_duration_seconds` (histogram) | `queue`, `job` |
| `go_goroutines`, `go_memstats_*`, `go_gc_cycles_total`, `process_start_time_seconds` | |
| `torque_build_info` | `version`, `goversion` |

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
