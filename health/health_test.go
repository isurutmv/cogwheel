package health_test

import (
	"context"
	"errors"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/cache"
	"github.com/isurutmv/cogwheel/health"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/queue"
)

func get(t *testing.T, r *http.Router, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(nethttp.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

func TestReadiness(t *testing.T) {
	down := false
	healthy := true
	q := queue.NewManager(queue.Config{Default: "jobs", Connections: map[string]queue.ConnectionConfig{"jobs": {Driver: "memory"}}})
	r := http.NewRouter()
	health.Routes(r, health.Config{
		Timeout: 50 * time.Millisecond,
		Down:    func() bool { return down },
		Checks: []health.Check{
			health.Cache(cache.New(cache.NewMemoryStore(), "")),
			health.Queue(q),
			health.Func("payments", func(context.Context) error {
				if !healthy {
					return errors.New("connection refused")
				}
				return nil
			}),
		},
	})

	if code, body := get(t, r, "/health"); code != 200 || !strings.Contains(body, `"ok"`) {
		t.Fatalf("/health = %d %s", code, body)
	}
	code, body := get(t, r, "/ready")
	if code != 200 || !strings.Contains(body, `"cache":{"status":"ok"`) || !strings.Contains(body, `"queue":{"status":"ok"`) {
		t.Fatalf("/ready = %d %s", code, body)
	}

	healthy = false
	code, body = get(t, r, "/ready")
	if code != 503 || !strings.Contains(body, `"payments":{"status":"fail","error":"connection refused"`) || !strings.Contains(body, `"status":"fail"`) {
		t.Fatalf("failing check = %d %s", code, body)
	}

	down = true
	if code, body := get(t, r, "/ready"); code != 503 || !strings.Contains(body, `"down"`) {
		t.Fatalf("in maintenance = %d %s", code, body)
	}
	if code, _ := get(t, r, "/health"); code != 200 {
		t.Fatal("/health should answer during maintenance")
	}
}

func TestSlowAndPanickingChecks(t *testing.T) {
	rep := health.Run(context.Background(), []health.Check{
		health.Func("slow", func(ctx context.Context) error { time.Sleep(time.Second); return nil }),
		health.Func("broken", func(context.Context) error { panic("oops") }),
	}, 20*time.Millisecond)
	if rep.Status != "fail" || rep.Checks["slow"].Error != "timed out" || rep.Checks["broken"].Error != "the check panicked" {
		t.Fatalf("report = %+v", rep)
	}
}
