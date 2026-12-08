// Package cachetest checks that a cache.Store behaves like the built-in ones.
// Run it against custom stores:
//
//	func TestMyStore(t *testing.T) { cachetest.Run(t, NewMyStore()) }
package cachetest

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/cache"
)

// Run checks store's semantics. The store should be empty; Run flushes it at
// the end.
func Run(t *testing.T, store cache.Store) {
	t.Helper()
	ctx := context.Background()
	t.Cleanup(func() { _ = store.Flush(ctx) })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("get put forget", func(t *testing.T) {
		if _, ok, err := store.Get(ctx, "ct:missing"); ok || err != nil {
			t.Errorf("missing key: found %v, err %v", ok, err)
		}
		must(store.Put(ctx, "ct:k", []byte(`"v"`), time.Minute))
		if v, ok, _ := store.Get(ctx, "ct:k"); !ok || string(v) != `"v"` {
			t.Errorf("get = %q %v", v, ok)
		}
		must(store.Put(ctx, "ct:k", []byte(`"w"`), 0))
		if v, _, _ := store.Get(ctx, "ct:k"); string(v) != `"w"` {
			t.Errorf("overwrite = %q", v)
		}
		must(store.Forget(ctx, "ct:k"))
		if _, ok, _ := store.Get(ctx, "ct:k"); ok {
			t.Error("forgotten key still found")
		}
		must(store.Forget(ctx, "ct:never-set"))
	})

	t.Run("expiry", func(t *testing.T) {
		must(store.Put(ctx, "ct:short", []byte("1"), 1100*time.Millisecond))
		if _, ok, _ := store.Get(ctx, "ct:short"); !ok {
			t.Fatal("value expired too early")
		}
		time.Sleep(2100 * time.Millisecond)
		if _, ok, _ := store.Get(ctx, "ct:short"); ok {
			t.Error("value didn't expire")
		}
		// An expired key is free for Add.
		if ok, _ := store.Add(ctx, "ct:short", []byte("2"), time.Minute); !ok {
			t.Error("Add on an expired key failed")
		}
	})

	t.Run("add", func(t *testing.T) {
		if ok, err := store.Add(ctx, "ct:once", []byte("a"), time.Minute); !ok || err != nil {
			t.Fatalf("first add = %v %v", ok, err)
		}
		if ok, _ := store.Add(ctx, "ct:once", []byte("b"), time.Minute); ok {
			t.Error("second add succeeded")
		}
		if v, _, _ := store.Get(ctx, "ct:once"); string(v) != "a" {
			t.Errorf("value = %q", v)
		}
		// Exactly one of many concurrent adds wins.
		var wins atomic.Int32
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if ok, err := store.Add(ctx, "ct:race", []byte(fmt.Sprint(i)), time.Minute); err == nil && ok {
					wins.Add(1)
				}
			}()
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Errorf("%d concurrent adds won, want 1", wins.Load())
		}
	})

	t.Run("increment", func(t *testing.T) {
		if n, err := store.Increment(ctx, "ct:n", 5); n != 5 || err != nil {
			t.Fatalf("increment new = %d %v", n, err)
		}
		if n, _ := store.Increment(ctx, "ct:n", -2); n != 3 {
			t.Errorf("decrement = %d", n)
		}
		if v, _, _ := store.Get(ctx, "ct:n"); string(v) != "3" {
			t.Errorf("stored = %q", v)
		}
		must(store.Put(ctx, "ct:text", []byte(`"x"`), 0))
		if _, err := store.Increment(ctx, "ct:text", 1); err == nil {
			t.Error("incrementing a non-integer should fail")
		}
	})

	t.Run("forget if", func(t *testing.T) {
		must(store.Put(ctx, "ct:lock", []byte("owner-a"), time.Minute))
		if ok, _ := store.ForgetIf(ctx, "ct:lock", []byte("owner-b")); ok {
			t.Error("ForgetIf with the wrong value succeeded")
		}
		if ok, err := store.ForgetIf(ctx, "ct:lock", []byte("owner-a")); !ok || err != nil {
			t.Errorf("ForgetIf = %v %v", ok, err)
		}
		if _, ok, _ := store.Get(ctx, "ct:lock"); ok {
			t.Error("value still there")
		}
	})

	t.Run("flush", func(t *testing.T) {
		must(store.Put(ctx, "ct:a", []byte("1"), 0))
		must(store.Put(ctx, "ct:b", []byte("2"), time.Minute))
		must(store.Flush(ctx))
		for _, k := range []string{"ct:a", "ct:b"} {
			if _, ok, _ := store.Get(ctx, k); ok {
				t.Errorf("%s survived Flush", k)
			}
		}
	})
}
