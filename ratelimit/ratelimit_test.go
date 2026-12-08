package ratelimit

import (
	"context"
	"errors"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/http"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func fakeStore() (*MemoryStore, *fakeClock) {
	clk := &fakeClock{now: time.Now()}
	s := NewMemoryStore()
	s.now = clk.Now
	return s, clk
}

func fakeLimiter() (*Limiter, *fakeClock) {
	s, clk := fakeStore()
	l := New(s)
	l.now = clk.Now
	return l, clk
}

func TestMemoryStore(t *testing.T) {
	ctx := context.Background()
	s, clk := fakeStore()
	for i := 1; i <= 3; i++ {
		if n, _, _ := s.Hit(ctx, "k", time.Minute); n != i {
			t.Fatalf("hit %d = %d", i, n)
		}
	}
	if n, reset, _ := s.Get(ctx, "k"); n != 3 || reset.Sub(clk.Now()) != time.Minute {
		t.Errorf("get = %d %v", n, reset)
	}
	clk.Add(time.Minute)
	if n, _, _ := s.Get(ctx, "k"); n != 0 {
		t.Errorf("expired window = %d", n)
	}
	if n, _, _ := s.Hit(ctx, "k", time.Minute); n != 1 {
		t.Errorf("new window = %d", n)
	}
	_ = s.Clear(ctx, "k")
	if n, _, _ := s.Get(ctx, "k"); n != 0 {
		t.Error("clear")
	}
	// Expired windows are swept.
	for i := range 2000 {
		_, _, _ = s.Hit(ctx, "client"+strconv.Itoa(i), time.Second)
	}
	clk.Add(2 * time.Second)
	for range 1100 {
		_, _, _ = s.Hit(ctx, "fresh", time.Minute)
	}
	if len(s.windows) > 1100 {
		t.Errorf("%d windows kept", len(s.windows))
	}
}

func TestAttempts(t *testing.T) {
	ctx := context.Background()
	l, clk := fakeLimiter()
	key := "login:ann@example.com"
	ran := 0
	for range 7 {
		ok, err := l.Attempt(ctx, key, 5, time.Minute, func() error { ran++; return nil })
		if err != nil {
			t.Fatal(err)
		}
		_ = ok
	}
	if ran != 5 || !l.TooManyAttempts(ctx, key, 5) || l.Remaining(ctx, key, 5) != 0 {
		t.Errorf("ran %d, too many %v, remaining %d", ran, l.TooManyAttempts(ctx, key, 5), l.Remaining(ctx, key, 5))
	}
	if in := l.AvailableIn(ctx, key); in != time.Minute {
		t.Errorf("available in %v", in)
	}
	clk.Add(30 * time.Second)
	if in := l.AvailableIn(ctx, key); in != 30*time.Second {
		t.Errorf("available in %v after 30s", in)
	}
	_ = l.Clear(ctx, key)
	if l.TooManyAttempts(ctx, key, 5) || l.Remaining(ctx, key, 5) != 5 || l.AvailableIn(ctx, key) != 0 {
		t.Error("clear")
	}
	boom := errors.New("boom")
	if ok, err := l.Attempt(ctx, key, 5, time.Minute, func() error { return boom }); !ok || !errors.Is(err, boom) {
		t.Errorf("attempt error = %v %v", ok, err)
	}
}

func TestMiddleware(t *testing.T) {
	l, clk := fakeLimiter()
	l.For("api", func(c *http.Context) Limit {
		if c.Header("X-Admin") == "1" {
			return None()
		}
		if k := c.Header("X-Key"); k != "" {
			return PerMinute(3).By(k)
		}
		return PerMinute(2)
	})
	r := http.NewRouter()
	r.Middleware(l.Throttle("api")).Get("/api", func(c *http.Context) error { return c.String(200, "ok") })
	r.Middleware(l.Middleware("upload", PerMinute(5), PerHour(6))).Post("/upload", func(c *http.Context) error { return c.String(200, "ok") })
	r.Middleware(l.Middleware("custom", PerMinute(1).WithResponse(func(c *http.Context, retry time.Duration) error {
		return c.String(503, "slow down for "+retry.String())
	}))).Get("/custom", func(c *http.Context) error { return c.String(200, "ok") })
	r.Middleware(l.Throttle("missing")).Get("/missing", func(c *http.Context) error { return nil })
	r.Build()
	srv := httptest.NewServer(r)
	defer srv.Close()

	call := func(method, path string, headers ...string) *nethttp.Response {
		req, _ := nethttp.NewRequest(method, srv.URL+path, nil)
		req.Header.Set("Accept", "application/json")
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		resp, err := nethttp.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp
	}

	if r := call("GET", "/api"); r.StatusCode != 200 || r.Header.Get("X-RateLimit-Limit") != "2" || r.Header.Get("X-RateLimit-Remaining") != "1" {
		t.Errorf("first = %d %v", r.StatusCode, r.Header)
	}
	call("GET", "/api")
	r3 := call("GET", "/api")
	if r3.StatusCode != 429 || r3.Header.Get("Retry-After") != "60" || r3.Header.Get("X-RateLimit-Remaining") != "0" || r3.Header.Get("X-RateLimit-Reset") == "" {
		t.Errorf("third = %d %v", r3.StatusCode, r3.Header)
	}
	// Other keys have their own counts.
	for i := range 3 {
		if r := call("GET", "/api", "X-Key", "token-a"); r.StatusCode != 200 {
			t.Errorf("keyed request %d = %d", i, r.StatusCode)
		}
	}
	if r := call("GET", "/api", "X-Key", "token-a"); r.StatusCode != 429 {
		t.Errorf("keyed over limit = %d", r.StatusCode)
	}
	for range 5 {
		if r := call("GET", "/api", "X-Admin", "1"); r.StatusCode != 200 {
			t.Error("None() should not limit")
		}
	}
	clk.Add(time.Minute)
	if r := call("GET", "/api"); r.StatusCode != 200 {
		t.Errorf("after the window = %d", r.StatusCode)
	}

	// Combined limits: the tightest one shows in the headers.
	for i := range 5 {
		r := call("POST", "/upload")
		if r.StatusCode != 200 {
			t.Fatalf("upload %d = %d", i, r.StatusCode)
		}
		if i == 4 && r.Header.Get("X-RateLimit-Remaining") != "0" {
			t.Errorf("remaining = %s", r.Header.Get("X-RateLimit-Remaining"))
		}
	}
	if r := call("POST", "/upload"); r.StatusCode != 429 {
		t.Errorf("per-minute limit = %d", r.StatusCode)
	}
	clk.Add(time.Minute)
	call("POST", "/upload") // the 6th this hour (the 429 above counted too)
	if r := call("POST", "/upload"); r.StatusCode != 429 || r.Header.Get("X-RateLimit-Limit") != "6" {
		t.Errorf("per-hour limit = %d %v", r.StatusCode, r.Header)
	}

	call("GET", "/custom")
	if r := call("GET", "/custom"); r.StatusCode != 503 {
		t.Errorf("custom response = %d", r.StatusCode)
	}
	if r := call("GET", "/missing"); r.StatusCode != 500 {
		t.Errorf("unknown limit name = %d", r.StatusCode)
	}
}

func TestDefaultLimiter(t *testing.T) {
	l, _ := fakeLimiter()
	Use(l)
	t.Cleanup(func() { Use(nil) })
	ctx := context.Background()
	for range 3 {
		_, _ = Hit(ctx, "x", time.Minute)
	}
	if !TooManyAttempts(ctx, "x", 3) || Remaining(ctx, "x", 5) != 2 || AvailableIn(ctx, "x") != time.Minute {
		t.Error("package functions")
	}
	_ = Clear(ctx, "x")
	if ok, _ := Attempt(ctx, "x", 1, time.Minute, func() error { return nil }); !ok {
		t.Error("attempt")
	}
	For("web", func(*http.Context) Limit { return PerMinute(1) })
	r := http.NewRouter()
	r.Middleware(Throttle("web")).Get("/", func(c *http.Context) error { return c.String(200, "ok") })
	r.Middleware(Middleware("m", PerMinute(1))).Get("/m", func(c *http.Context) error { return c.String(200, "ok") })
	r.Build()
	for _, path := range []string{"/", "/m"} {
		codes := []int{}
		for range 2 {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			codes = append(codes, w.Code)
		}
		if codes[0] != 200 || codes[1] != 429 {
			t.Errorf("%s codes = %v", path, codes)
		}
	}
}
