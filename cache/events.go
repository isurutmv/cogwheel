package cache

import (
	"context"
	"sync"
	"sync/atomic"
)

// Event describes a cache operation, for tools such as the dev dashboard.
type Event struct {
	Op  string // "hit", "miss", "write", "forget" or "flush"
	Key string // as the application named it, without the prefix
}

var observers struct {
	mu   sync.Mutex
	list atomic.Pointer[[]*func(context.Context, Event)]
}

// Observe calls fn for every cache operation of every repository, and returns a
// function that stops it.
func Observe(fn func(ctx context.Context, e Event)) (remove func()) {
	p := &fn
	observers.mu.Lock()
	defer observers.mu.Unlock()
	var next []*func(context.Context, Event)
	if cur := observers.list.Load(); cur != nil {
		next = append(next, *cur...)
	}
	next = append(next, p)
	observers.list.Store(&next)
	return func() {
		observers.mu.Lock()
		defer observers.mu.Unlock()
		var kept []*func(context.Context, Event)
		if cur := observers.list.Load(); cur != nil {
			for _, x := range *cur {
				if x != p {
					kept = append(kept, x)
				}
			}
		}
		observers.list.Store(&kept)
	}
}

func emit(ctx context.Context, op, key string) {
	cur := observers.list.Load()
	if cur == nil {
		return
	}
	for _, fn := range *cur {
		(*fn)(ctx, Event{Op: op, Key: key})
	}
}
