package ratelimit

import (
	"context"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/clock"
)

type window struct {
	hits    int
	resetAt time.Time
}

// MemoryStore keeps counts in memory, for one server (and tests).
type MemoryStore struct {
	mu      sync.Mutex
	windows map[string]*window
	ops     int
	now     func() time.Time
}

// NewMemoryStore returns an empty memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{windows: map[string]*window{}, now: clock.Now}
}

// sweep drops expired windows now and then, so memory doesn't grow with every
// client ever seen.
func (s *MemoryStore) sweep(now time.Time) {
	s.ops++
	if s.ops < 1024 {
		return
	}
	s.ops = 0
	for k, w := range s.windows {
		if !now.Before(w.resetAt) {
			delete(s.windows, k)
		}
	}
}

// Hit implements Store.
func (s *MemoryStore) Hit(_ context.Context, key string, decay time.Duration) (int, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.sweep(now)
	w := s.windows[key]
	if w == nil || !now.Before(w.resetAt) {
		w = &window{resetAt: now.Add(decay)}
		s.windows[key] = w
	}
	w.hits++
	return w.hits, w.resetAt, nil
}

// Get implements Store.
func (s *MemoryStore) Get(_ context.Context, key string) (int, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.windows[key]
	if w == nil || !s.now().Before(w.resetAt) {
		return 0, time.Time{}, nil
	}
	return w.hits, w.resetAt, nil
}

// Clear implements Store.
func (s *MemoryStore) Clear(_ context.Context, key string) error {
	s.mu.Lock()
	delete(s.windows, key)
	s.mu.Unlock()
	return nil
}
