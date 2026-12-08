package logging

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
)

// Tap receives every record logged through the manager's channels, at every
// level, whether or not the channel itself writes it, with the attributes added
// by With. The dev dashboard taps logs this way.
type Tap func(ctx context.Context, r slog.Record, attrs []slog.Attr)

type taps struct {
	mu   sync.Mutex
	list atomic.Pointer[[]*Tap]
}

// Tap adds a tap and returns a function that removes it.
func (m *Manager) Tap(fn Tap) (remove func()) {
	t := &fn
	m.taps.mu.Lock()
	defer m.taps.mu.Unlock()
	var next []*Tap
	if cur := m.taps.list.Load(); cur != nil {
		next = append(next, *cur...)
	}
	next = append(next, t)
	m.taps.list.Store(&next)
	return func() {
		m.taps.mu.Lock()
		defer m.taps.mu.Unlock()
		cur := m.taps.list.Load()
		if cur == nil {
			return
		}
		var kept []*Tap
		for _, x := range *cur {
			if x != t {
				kept = append(kept, x)
			}
		}
		m.taps.list.Store(&kept)
	}
}

// tapHandler passes records to the channel's handler and to the taps.
type tapHandler struct {
	next  slog.Handler
	taps  *taps
	attrs []slog.Attr
	group string
}

func (h *tapHandler) active() []*Tap {
	if l := h.taps.list.Load(); l != nil {
		return *l
	}
	return nil
}

func (h *tapHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return len(h.active()) > 0 || h.next.Enabled(ctx, level)
}

func (h *tapHandler) Handle(ctx context.Context, r slog.Record) error {
	for _, t := range h.active() {
		(*t)(ctx, r, h.attrs)
	}
	if !h.next.Enabled(ctx, r.Level) {
		return nil
	}
	return h.next.Handle(ctx, r)
}

func (h *tapHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	prefixed := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		if h.group != "" {
			a.Key = h.group + "." + a.Key
		}
		prefixed[i] = a
	}
	return &tapHandler{next: h.next.WithAttrs(attrs), taps: h.taps,
		attrs: append(append([]slog.Attr(nil), h.attrs...), prefixed...), group: h.group}
}

func (h *tapHandler) WithGroup(name string) slog.Handler {
	g := name
	if h.group != "" {
		g = h.group + "." + name
	}
	return &tapHandler{next: h.next.WithGroup(name), taps: h.taps, attrs: h.attrs, group: g}
}
