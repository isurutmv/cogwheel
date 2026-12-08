package broadcast

import (
	"context"
	"encoding/json"
	"time"

	"github.com/isurutmv/cogwheel/redis"
)

// RedisBus publishes events through Redis pub/sub, so every server delivers
// them to its own connections. Start it with Run.
type RedisBus struct {
	s       *Server
	client  func() (*redis.Client, error)
	channel string
}

// NewRedisBus returns a bus for s on the Redis pub/sub channel prefix +
// "broadcast".
func NewRedisBus(s *Server, client func() (*redis.Client, error), prefix string) *RedisBus {
	return &RedisBus{s: s, client: client, channel: prefix + "broadcast"}
}

// Publish implements Bus.
func (b *RedisBus) Publish(ctx context.Context, msg Envelope) error {
	c, err := b.client()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	_, err = c.Publish(ctx, b.channel, string(raw))
	return err
}

// Run receives published events and delivers them until ctx is cancelled,
// resubscribing after connection errors.
func (b *RedisBus) Run(ctx context.Context) {
	for ctx.Err() == nil {
		c, err := b.client()
		if err != nil {
			b.s.log().Error("broadcast: redis bus", "error", err)
			sleepCtx(ctx, time.Second)
			continue
		}
		sub, err := c.Subscribe(ctx, b.channel)
		if err != nil {
			b.s.log().Error("broadcast: subscribing to redis failed", "error", err)
			sleepCtx(ctx, time.Second)
			continue
		}
		for {
			m, err := sub.Receive(ctx)
			if err != nil {
				if ctx.Err() == nil {
					b.s.log().Warn("broadcast: redis subscription lost; reconnecting", "error", err)
				}
				break
			}
			var env Envelope
			if json.Unmarshal([]byte(m.Payload), &env) == nil {
				b.s.Deliver(env)
			}
		}
		_ = sub.Close()
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
