package redis

import (
	"bufio"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConfigURL(t *testing.T) {
	for url, want := range map[string]Config{
		"redis://localhost":                 {Host: "localhost", Port: 6379},
		"redis://:secret@cache:6380/3":      {Host: "cache", Port: 6380, Password: "secret", DB: 3},
		"redis://app:secret@cache/1":        {Host: "cache", Port: 6379, Username: "app", Password: "secret", DB: 1},
		"rediss://u:p@redis.example.com:25": {Host: "redis.example.com", Port: 25, Username: "u", Password: "p"},
	} {
		cfg := Config{URL: url}
		if err := cfg.normalize(); err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		if cfg.Host != want.Host || cfg.Port != want.Port || cfg.Username != want.Username || cfg.Password != want.Password || cfg.DB != want.DB {
			t.Errorf("%s = %+v", url, cfg)
		}
		if strings.HasPrefix(url, "rediss") != (cfg.TLS != nil) {
			t.Errorf("%s: TLS = %v", url, cfg.TLS != nil)
		}
	}
	for _, bad := range []string{"http://x", "redis://x/notanumber", "redis://x:port"} {
		cfg := Config{URL: bad}
		if err := cfg.normalize(); err == nil {
			t.Errorf("%s should be rejected", bad)
		}
	}
}

func TestProtocol(t *testing.T) {
	buf, err := appendCommand(nil, []any{"SET", "k", 42, 1.5, true, []byte("b")})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(buf); got != "*6\r\n$3\r\nSET\r\n$1\r\nk\r\n$2\r\n42\r\n$3\r\n1.5\r\n$1\r\n1\r\n$1\r\nb\r\n" {
		t.Errorf("command = %q", got)
	}
	if _, err := appendCommand(nil, []any{struct{}{}}); err == nil {
		t.Error("unsupported argument types must fail")
	}

	r := bufio.NewReader(strings.NewReader("+OK\r\n-ERR bad\r\n:7\r\n$5\r\nhello\r\n$-1\r\n*3\r\n$1\r\na\r\n:2\r\n*-1\r\n*0\r\n"))
	read := func() (any, error) { return readReply(r) }
	if v, _ := read(); v != "OK" {
		t.Errorf("simple = %v", v)
	}
	if _, err := read(); !errors.Is(err, Error("ERR bad")) {
		t.Errorf("error = %v", err)
	}
	if v, _ := read(); v != int64(7) {
		t.Errorf("int = %v", v)
	}
	if v, _ := read(); v != "hello" {
		t.Errorf("bulk = %v", v)
	}
	if v, err := read(); v != nil || err != nil {
		t.Errorf("nil bulk = %v %v", v, err)
	}
	if v, _ := read(); len(v.([]any)) != 3 || v.([]any)[1] != int64(2) || v.([]any)[2] != nil {
		t.Errorf("array = %#v", v)
	}
	if v, _ := read(); len(v.([]any)) != 0 {
		t.Errorf("empty array = %#v", v)
	}
}

func client(t *testing.T) *Client {
	t.Helper()
	url := os.Getenv("COGWHEEL_TEST_REDIS")
	if url == "" {
		t.Skip("set COGWHEEL_TEST_REDIS (e.g. redis://127.0.0.1:6379/0) to run against Redis")
	}
	cfg := Config{URL: url, PoolSize: 4}
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	cfg.URL, cfg.DB = "", 15 // FLUSHDB below must not touch other packages' test keys
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.Do(ctx, "FLUSHDB"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestCommands(t *testing.T) {
	c := client(t)
	ctx := context.Background()
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "missing"); !errors.Is(err, ErrNil) {
		t.Errorf("missing key err = %v", err)
	}
	if err := c.Set(ctx, "k", "v", time.Minute); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.Get(ctx, "k"); v != "v" {
		t.Errorf("get = %q", v)
	}
	if ttl, _ := c.TTL(ctx, "k"); ttl <= 50*time.Second || ttl > time.Minute {
		t.Errorf("ttl = %v", ttl)
	}
	if ok, _ := c.SetNX(ctx, "k", "other", 0); ok {
		t.Error("SetNX over an existing key")
	}
	if ok, _ := c.SetNX(ctx, "fresh", "1", 0); !ok {
		t.Error("SetNX on a new key")
	}
	if ttl, _ := c.TTL(ctx, "fresh"); ttl != -1 {
		t.Errorf("no-expiry ttl = %v", ttl)
	}
	if n, _ := c.IncrBy(ctx, "n", 5); n != 5 {
		t.Errorf("incr = %d", n)
	}
	if n, _ := c.Exists(ctx, "k", "n", "nope"); n != 2 {
		t.Errorf("exists = %d", n)
	}
	if ok, _ := c.Expire(ctx, "n", time.Hour); !ok {
		t.Error("expire")
	}
	if n, _ := c.Del(ctx, "k", "n", "nope"); n != 2 {
		t.Errorf("del = %d", n)
	}
	if _, err := c.Do(ctx, "LPUSH", "fresh", "x"); err == nil || !strings.Contains(err.Error(), "WRONGTYPE") {
		t.Errorf("wrong type err = %v", err)
	}
	if err := c.Ping(ctx); err != nil {
		t.Errorf("connection unusable after an error reply: %v", err)
	}
	for i := range 20 {
		_ = c.Set(ctx, "scan:"+string(rune('a'+i)), "1", 0)
	}
	if keys, _ := c.Scan(ctx, "scan:*"); len(keys) != 20 {
		t.Errorf("scan = %d keys", len(keys))
	}
	if vals, _ := Strings(c.Do(ctx, "MGET", "scan:a", "missing")); len(vals) != 2 || vals[0] != "1" || vals[1] != "" {
		t.Errorf("mget = %v", vals)
	}
}

func TestScripts(t *testing.T) {
	c := client(t)
	ctx := context.Background()
	s := NewScript(`return redis.call('INCRBY', KEYS[1], ARGV[1])`)
	for want := int64(3); want <= 9; want += 3 {
		if n, err := Int(s.Run(ctx, c, []string{"counter"}, 3)); err != nil || n != want {
			t.Fatalf("script = %d %v", n, err)
		}
	}
	_, _ = c.Do(ctx, "SCRIPT", "FLUSH")
	if n, err := Int(s.Run(ctx, c, []string{"counter"}, 1)); err != nil || n != 10 {
		t.Errorf("after SCRIPT FLUSH = %d %v", n, err)
	}
}

func TestBlockingAndCancellation(t *testing.T) {
	c := client(t)
	ctx := context.Background()
	go func() {
		time.Sleep(100 * time.Millisecond)
		_, _ = c.Do(ctx, "RPUSH", "jobs", "job-1")
	}()
	v, err := Strings(c.DoBlocking(ctx, 2*time.Second, "BRPOP", "jobs", 2))
	if err != nil || len(v) != 2 || v[1] != "job-1" {
		t.Fatalf("brpop = %v %v", v, err)
	}
	// Cancelling interrupts a blocked command, and the pool stays healthy.
	cctx, cancel := context.WithCancel(ctx)
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	if _, err := c.DoBlocking(cctx, 10*time.Second, "BRPOP", "empty", 10); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled brpop err = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("cancellation didn't interrupt the command")
	}
	if err := c.Ping(ctx); err != nil {
		t.Errorf("ping after cancel: %v", err)
	}
}

func TestPoolConcurrency(t *testing.T) {
	c := client(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if _, err := c.IncrBy(ctx, "hits", 1); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if n, _ := Int(c.Do(ctx, "GET", "hits")); n != 1000 {
		t.Errorf("hits = %d", n)
	}
	if len(c.idle) > 4 {
		t.Errorf("%d idle connections, pool size 4", len(c.idle))
	}
}

func TestManager(t *testing.T) {
	m := NewManager(map[string]Config{"default": {Host: "127.0.0.1"}, "cache": {URL: "redis://127.0.0.1/2", Prefix: "app:"}})
	a, err := m.Connection("")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := m.Connection("default")
	if a != b {
		t.Error("connections must be reused")
	}
	if c, _ := m.Connection("cache"); c.Prefix() != "app:" || c.cfg.DB != 2 {
		t.Error("cache connection config")
	}
	if _, err := m.Connection("nope"); err == nil {
		t.Error("unknown connection")
	}
	_ = m.Close()
}

func TestPubSub(t *testing.T) {
	c := client(t)
	ctx := context.Background()
	sub, err := c.Subscribe(ctx, "news", "alerts")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if n, err := c.Publish(ctx, "alerts", "fire"); err != nil || n != 1 {
		t.Fatalf("publish = %d %v", n, err)
	}
	m, err := sub.Receive(ctx)
	if err != nil || m.Channel != "alerts" || m.Payload != "fire" {
		t.Fatalf("receive = %+v %v", m, err)
	}
	cctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := sub.Receive(cctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("receive with nothing published = %v", err)
	}
}
