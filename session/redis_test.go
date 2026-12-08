package session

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
	c := redis.MustNew(redis.Config{URL: url, Prefix: "sessiontest:"})
	defer c.Close()
	ctx := context.Background()
	m, err := NewManager(Config{Driver: "redis"}, WithRedis(func() (*redis.Client, error) { return c, nil }))
	if err != nil {
		t.Fatal(err)
	}
	s := m.Store()
	if data, err := s.Read(ctx, "missing"); data != nil || err != nil {
		t.Errorf("missing = %q %v", data, err)
	}
	if err := s.Write(ctx, "abc", []byte(`{"a":1}`), time.Minute); err != nil {
		t.Fatal(err)
	}
	if data, _ := s.Read(ctx, "abc"); string(data) != `{"a":1}` {
		t.Errorf("read = %q", data)
	}
	if ttl, _ := c.TTL(ctx, "sessiontest:sessions:abc"); ttl <= 0 || ttl > time.Minute {
		t.Errorf("ttl = %v", ttl)
	}
	if err := s.Destroy(ctx, "abc"); err != nil {
		t.Fatal(err)
	}
	if data, _ := s.Read(ctx, "abc"); data != nil {
		t.Error("destroyed session still readable")
	}
	if err := s.GC(ctx, time.Minute); err != nil {
		t.Error(err)
	}
	if _, err := NewManager(Config{Driver: "redis"}); err == nil {
		t.Error("the redis driver without WithRedis should fail")
	}
}
