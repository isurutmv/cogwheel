// Package queuetest checks that a queue.Driver behaves like the built-in ones.
//
//	func TestMyDriver(t *testing.T) { queuetest.Run(t, NewMyDriver(retryAfter)) }
//
// The driver must be empty, and created with a retry-after of RetryAfter.
package queuetest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/queue"
)

// RetryAfter is the retry-after the driver under test must use.
const RetryAfter = 2 * time.Second

func payload(n int) []byte {
	return []byte(fmt.Sprintf(`{"attempts":0,"uuid":"u%d","job":"j","data":{"n":%d}}`, n, n))
}

// Run checks d's semantics, using queues named "qt-*".
func Run(t *testing.T, d queue.Driver) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pop := func(q string) *queue.Reserved {
		t.Helper()
		r, err := d.Pop(ctx, q)
		must(err)
		return r
	}

	t.Run("fifo, ack, size", func(t *testing.T) {
		if r := pop("qt-a"); r != nil {
			t.Fatalf("empty queue gave %s", r.Payload)
		}
		for i := 1; i <= 3; i++ {
			must(d.Push(ctx, "qt-a", payload(i), 0))
		}
		if n, _ := d.Size(ctx, "qt-a"); n != 3 {
			t.Errorf("size = %d", n)
		}
		first := pop("qt-a")
		if first == nil || first.Attempts != 1 || first.Queue != "qt-a" {
			t.Fatalf("first = %+v", first)
		}
		if string(first.Payload) == "" || !contains(first.Payload, `"n":1`) {
			t.Errorf("first payload = %s", first.Payload)
		}
		must(d.Ack(ctx, first))
		if second := pop("qt-a"); second == nil || !contains(second.Payload, `"n":2`) {
			t.Errorf("second = %+v", second)
		}
		if n, _ := d.Size(ctx, "qt-a"); n != 2 { // one reserved, one waiting
			t.Errorf("size after ack = %d", n)
		}
		if n, err := d.Clear(ctx, "qt-a"); n != 2 || err != nil {
			t.Errorf("clear = %d %v", n, err)
		}
		if n, _ := d.Size(ctx, "qt-a"); n != 0 {
			t.Errorf("size after clear = %d", n)
		}
	})

	t.Run("delay and release", func(t *testing.T) {
		must(d.Push(ctx, "qt-b", payload(1), 1500*time.Millisecond))
		if r := pop("qt-b"); r != nil {
			t.Fatal("a delayed job was handed out early")
		}
		time.Sleep(2100 * time.Millisecond)
		r := pop("qt-b")
		if r == nil {
			t.Fatal("the delayed job never became available")
		}
		must(d.Release(ctx, r, 0))
		again := pop("qt-b")
		if again == nil || again.Attempts != 2 {
			t.Fatalf("released job = %+v (attempts must carry over)", again)
		}
		must(d.Release(ctx, again, 1500*time.Millisecond))
		if r := pop("qt-b"); r != nil {
			t.Error("a job released with a delay came back early")
		}
		time.Sleep(2100 * time.Millisecond)
		third := pop("qt-b")
		if third == nil || third.Attempts != 3 {
			t.Fatalf("third = %+v", third)
		}
		must(d.Ack(ctx, third))
	})

	t.Run("abandoned reservations come back", func(t *testing.T) {
		must(d.Push(ctx, "qt-c", payload(1), 0))
		if r := pop("qt-c"); r == nil {
			t.Fatal("no job")
		}
		if r := pop("qt-c"); r != nil {
			t.Fatal("a reserved job was handed out twice")
		}
		time.Sleep(RetryAfter + 1100*time.Millisecond)
		r := pop("qt-c")
		if r == nil || r.Attempts != 2 {
			t.Fatalf("job of a dead worker = %+v", r)
		}
		must(d.Ack(ctx, r))
	})

	t.Run("concurrent workers take different jobs", func(t *testing.T) {
		const n = 20
		for i := range n {
			must(d.Push(ctx, "qt-d", payload(i), 0))
		}
		var mu sync.Mutex
		seen := map[string]bool{}
		var wg sync.WaitGroup
		for range 5 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					r, err := d.Pop(ctx, "qt-d")
					if err != nil {
						t.Error(err)
						return
					}
					if r == nil {
						return
					}
					mu.Lock()
					if seen[string(r.Payload)] {
						t.Errorf("job handed out twice: %s", r.Payload)
					}
					seen[string(r.Payload)] = true
					mu.Unlock()
					if err := d.Ack(ctx, r); err != nil {
						t.Error(err)
					}
				}
			}()
		}
		wg.Wait()
		if len(seen) != n {
			t.Errorf("%d of %d jobs taken", len(seen), n)
		}
	})
}

func contains(b []byte, s string) bool { return strings.Contains(string(b), s) }
