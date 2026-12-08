package cache_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/cache"
	"github.com/isurutmv/cogwheel/cache/cachetest"
	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/redis"
)

func TestMemoryStore(t *testing.T) { cachetest.Run(t, cache.NewMemoryStore()) }

func TestFileStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	cachetest.Run(t, cache.NewFileStore(dir))
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("flush left %d entries", len(entries))
	}
}

func TestRedisStore(t *testing.T) {
	url := os.Getenv("COGWHEEL_TEST_REDIS")
	if url == "" {
		t.Skip("set COGWHEEL_TEST_REDIS to run against Redis")
	}
	c := redis.MustNew(redis.Config{URL: url})
	defer c.Close()
	ctx := context.Background()
	_ = c.Set(ctx, "other-app:key", "keep", 0)
	cachetest.Run(t, cache.NewRedisStore(func() (*redis.Client, error) { return c, nil }, "ct:"))
	if v, _ := c.Get(ctx, "other-app:key"); v != "keep" {
		t.Error("Flush deleted keys outside its prefix")
	}
	_, _ = c.Del(ctx, "other-app:key")
}

type post struct {
	ID    int      `json:"id"`
	Title string   `json:"title"`
	Tags  []string `json:"tags"`
}

func TestRepository(t *testing.T) {
	ctx := context.Background()
	r := cache.New(cache.NewMemoryStore(), "app:")

	if err := r.Put(ctx, "post:1", post{1, "Hello", []string{"go"}}, time.Minute); err != nil {
		t.Fatal(err)
	}
	var p post
	if ok, err := r.Get(ctx, "post:1", &p); !ok || err != nil || p.Title != "Hello" || p.Tags[0] != "go" {
		t.Errorf("get = %+v %v %v", p, ok, err)
	}
	if raw, ok, _ := r.Store().Get(ctx, "app:post:1"); !ok || string(raw) != `{"id":1,"title":"Hello","tags":["go"]}` {
		t.Errorf("stored = %s", raw)
	}
	if got, ok, _ := cache.GetIn[post](r, ctx, "post:1"); !ok || got.ID != 1 {
		t.Errorf("GetIn = %+v", got)
	}
	if ok, _ := r.Has(ctx, "post:2"); ok {
		t.Error("Has on a missing key")
	}
	if ok, _ := r.Add(ctx, "post:1", "x", 0); ok {
		t.Error("Add over an existing key")
	}
	if ok, _ := r.Pull(ctx, "post:1", &p); !ok {
		t.Error("Pull")
	}
	if ok, _ := r.Has(ctx, "post:1"); ok {
		t.Error("Pull didn't delete")
	}
	if n, _ := r.Increment(ctx, "views"); n != 1 {
		t.Errorf("increment = %d", n)
	}
	if n, _ := r.Increment(ctx, "views", 10); n != 11 {
		t.Errorf("increment by = %d", n)
	}
	if n, _ := r.Decrement(ctx, "views"); n != 10 {
		t.Errorf("decrement = %d", n)
	}
	if v, _, _ := cache.GetIn[int](r, ctx, "views"); v != 10 {
		t.Errorf("counter read back as %d", v)
	}
	if err := r.Put(ctx, "bad", make(chan int), 0); err == nil {
		t.Error("unencodable values must fail")
	}
	_ = r.Forever(ctx, "s", "text")
	var n int
	if _, err := r.Get(ctx, "s", &n); err == nil {
		t.Error("decoding into the wrong type must fail")
	}
}

func TestRemember(t *testing.T) {
	ctx := context.Background()
	r := cache.New(cache.NewMemoryStore(), "")
	var calls atomic.Int32
	load := func(context.Context) ([]post, error) {
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		return []post{{ID: 1, Title: "Hi"}}, nil
	}
	// Concurrent misses run the loader once.
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ps, err := cache.RememberIn(r, ctx, "popular", time.Minute, load)
			if err != nil || len(ps) != 1 || ps[0].Title != "Hi" {
				t.Errorf("remember = %v %v", ps, err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("loader ran %d times", calls.Load())
	}
	if _, err := cache.RememberIn(r, ctx, "popular", time.Minute, load); err != nil || calls.Load() != 1 {
		t.Error("cached value not used")
	}
	// Errors aren't cached.
	boom := errors.New("boom")
	if _, err := cache.RememberIn(r, ctx, "failing", time.Minute, func(context.Context) (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
	if ok, _ := r.Has(ctx, "failing"); ok {
		t.Error("an error result was cached")
	}
	// Panics become errors instead of hanging other callers.
	if _, err := cache.RememberIn(r, ctx, "panics", time.Minute, func(context.Context) (int, error) { panic("oops") }); err == nil {
		t.Error("panic not reported")
	}
}

func TestTags(t *testing.T) {
	ctx := context.Background()
	r := cache.New(cache.NewMemoryStore(), "")
	people, authors := r.Tags("people"), r.Tags("people", "authors")
	_ = people.Put(ctx, "john", "John", 0)
	_ = authors.Put(ctx, "ann", "Ann", 0)
	_ = r.Put(ctx, "untagged", 1, 0)

	if v, ok, _ := cache.GetIn[string](authors, ctx, "ann"); !ok || v != "Ann" {
		t.Errorf("tagged get = %q %v", v, ok)
	}
	if _, ok, _ := cache.GetIn[string](r, ctx, "ann"); ok {
		t.Error("a tagged value must not be readable without its tags")
	}
	if err := r.Tags("authors").Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.GetIn[string](authors, ctx, "ann"); ok {
		t.Error("flushing a tag kept its values")
	}
	if _, ok, _ := cache.GetIn[string](people, ctx, "john"); !ok {
		t.Error("flushing one tag removed values of another")
	}
	if ok, _ := r.Has(ctx, "untagged"); !ok {
		t.Error("a tag flush removed untagged values")
	}
	_ = people.Flush(ctx)
	if _, ok, _ := cache.GetIn[string](people, ctx, "john"); ok {
		t.Error("people flush")
	}
}

func TestLocks(t *testing.T) {
	ctx := context.Background()
	r := cache.New(cache.NewMemoryStore(), "")
	a, b := r.Lock("report", time.Minute), r.Lock("report", time.Minute)
	if ok, _ := a.Get(ctx); !ok {
		t.Fatal("first lock")
	}
	if ok, _ := b.Get(ctx); ok {
		t.Error("second owner got a held lock")
	}
	if ok, _ := b.Release(ctx); ok {
		t.Error("another owner released the lock")
	}
	if err := b.Block(ctx, 150*time.Millisecond); !errors.Is(err, cache.ErrLockTimeout) {
		t.Errorf("block = %v", err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_, _ = r.RestoreLock("report", a.Owner()).Release(ctx)
	}()
	if err := b.Block(ctx, 2*time.Second); err != nil {
		t.Errorf("block after release = %v", err)
	}
	_ = b.ForceRelease(ctx)

	ran, err := r.Lock("job", time.Minute).Run(ctx, func(context.Context) error { return nil })
	if !ran || err != nil {
		t.Errorf("run = %v %v", ran, err)
	}
	if ok, _ := r.Lock("job", time.Minute).Get(ctx); !ok {
		t.Error("Run didn't release")
	}

	short := r.Lock("short", 100*time.Millisecond)
	_, _ = short.Get(ctx)
	time.Sleep(150 * time.Millisecond)
	if ok, _ := r.Lock("short", time.Minute).Get(ctx); !ok {
		t.Error("expired lock wasn't freed")
	}
}

func TestManagerAndDefault(t *testing.T) {
	ctx := context.Background()
	m := cache.NewManager(cache.Config{Default: "mem", Prefix: "p:", Stores: map[string]cache.StoreConfig{
		"mem": {Driver: "memory"}, "off": {Driver: "null"}, "files": {Driver: "file", Path: t.TempDir()},
		"db": {Driver: "database"}, "weird": {Driver: "nope"},
	}})
	r, err := m.Store("")
	if err != nil {
		t.Fatal(err)
	}
	if again := m.MustStore("mem"); again != r {
		t.Error("stores must be reused")
	}
	_ = m.MustStore("off").Put(ctx, "k", 1, 0)
	if ok, _ := m.MustStore("off").Has(ctx, "k"); ok {
		t.Error("null store kept a value")
	}
	if _, err := m.Store("db"); err == nil {
		t.Error("database driver without WithDatabase")
	}
	for _, name := range []string{"weird", "missing"} {
		if _, err := m.Store(name); err == nil {
			t.Errorf("store %q should fail", name)
		}
	}
	if len(m.Names()) != 5 {
		t.Error("names")
	}

	cache.Use(r)
	t.Cleanup(func() { cache.Use(nil) })
	v, err := cache.Remember(ctx, "answer", time.Minute, func(context.Context) (int, error) { return 42, nil })
	if err != nil || v != 42 {
		t.Fatal(v, err)
	}
	if got, ok, _ := cache.Get[int](ctx, "answer"); !ok || got != 42 {
		t.Error("default get")
	}
	if raw, ok, _ := r.Store().Get(ctx, "p:answer"); !ok || string(raw) != "42" {
		t.Errorf("prefix not applied: %s", raw)
	}
	_ = cache.Put(ctx, "x", 1, 0)
	if ok, _ := cache.Has(ctx, "x"); !ok {
		t.Error("default put/has")
	}
	if ok, _ := cache.Add(ctx, "x", 2, 0); ok {
		t.Error("default add")
	}
	if n, _ := cache.Increment(ctx, "hits"); n != 1 {
		t.Error("default increment")
	}
	_ = cache.Tags("t").Put(ctx, "y", 1, 0)
	if ok, _ := cache.NewLock("l", time.Second).Get(ctx); !ok {
		t.Error("default lock")
	}
	if v, _ := cache.RememberForever(ctx, "f", func(context.Context) (string, error) { return "forever", nil }); v != "forever" {
		t.Error("remember forever")
	}
	_ = cache.Forget(ctx, "x")
	_ = cache.Flush(ctx)
	if ok, _ := cache.Has(ctx, "answer"); ok {
		t.Error("default flush")
	}
}

func TestExpiryFollowsTheClock(t *testing.T) {
	t.Cleanup(clock.Reset)
	clock.Freeze()
	ctx := context.Background()
	s := cache.NewMemoryStore()
	if err := s.Put(ctx, "k", []byte("v"), time.Hour); err != nil {
		t.Fatal(err)
	}
	clock.Travel(59 * time.Minute)
	if _, ok, _ := s.Get(ctx, "k"); !ok {
		t.Fatal("the entry expired early")
	}
	clock.Travel(2 * time.Minute)
	if _, ok, _ := s.Get(ctx, "k"); ok {
		t.Fatal("the entry should expire after an hour on the clock")
	}
}
