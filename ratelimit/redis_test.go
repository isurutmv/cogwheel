package ratelimit

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/redis"
)

func TestRedisStore(t *testing.T) {
	url := os.Getenv("COGWHEEL_TEST_REDIS")
	if url == "" {
		t.Skip("set COGWHEEL_TEST_REDIS to run against Redis")
	}
	c := redis.MustNew(redis.Config{URL: url, Prefix: "ratetest:"})
	defer c.Close()
	ctx := context.Background()
	s := NewRedisStore(func() (*redis.Client, error) { return c, nil })
	_ = s.Clear(ctx, "k")
	if n, _, _ := s.Get(ctx, "k"); n != 0 {
		t.Errorf("empty get = %d", n)
	}
	var reset time.Time
	for i := 1; i <= 3; i++ {
		n, r, err := s.Hit(ctx, "k", 300*time.Millisecond)
		if err != nil || n != i {
			t.Fatalf("hit %d = %d %v", i, n, err)
		}
		reset = r
	}
	if until := time.Until(reset); until <= 0 || until > 300*time.Millisecond {
		t.Errorf("reset in %v", until)
	}
	if n, _, _ := s.Get(ctx, "k"); n != 3 {
		t.Errorf("get = %d", n)
	}
	time.Sleep(350 * time.Millisecond)
	if n, _, _ := s.Hit(ctx, "k", time.Minute); n != 1 {
		t.Errorf("new window = %d", n)
	}
	_ = s.Clear(ctx, "k")
	// The limiter works on it unchanged.
	l := New(s)
	for range 5 {
		_, _ = l.Hit(ctx, "login", time.Minute)
	}
	if !l.TooManyAttempts(ctx, "login", 5) || l.AvailableIn(ctx, "login") <= 59*time.Second {
		t.Errorf("limiter on redis: too many %v, available in %v", l.TooManyAttempts(ctx, "login", 5), l.AvailableIn(ctx, "login"))
	}
	_ = l.Clear(ctx, "login")
}
