package session

import (
	"context"
	"errors"
	"time"

	"github.com/isurutmv/cogwheel/redis"
)

// RedisStore keeps sessions in Redis, which expires them by itself, so several
// servers can share them.
type RedisStore struct {
	client func() (*redis.Client, error)
	prefix string
}

// NewRedisStore returns a store on the client; keys are prefix + "sessions:" + id
// (prefix defaults to the client's).
func NewRedisStore(client func() (*redis.Client, error), prefix ...string) *RedisStore {
	s := &RedisStore{client: client}
	if len(prefix) > 0 {
		s.prefix = prefix[0]
	} else if c, err := client(); err == nil {
		s.prefix = c.Prefix()
	}
	return s
}

func (s *RedisStore) key(id string) string { return s.prefix + "sessions:" + id }

// Read implements Store.
func (s *RedisStore) Read(ctx context.Context, id string) ([]byte, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	v, err := c.Get(ctx, s.key(id))
	if errors.Is(err, redis.ErrNil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return []byte(v), nil
}

// Write implements Store.
func (s *RedisStore) Write(ctx context.Context, id string, data []byte, lifetime time.Duration) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.Set(ctx, s.key(id), string(data), lifetime)
}

// Destroy implements Store.
func (s *RedisStore) Destroy(ctx context.Context, id string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	_, err = c.Del(ctx, s.key(id))
	return err
}

// GC implements Store; Redis expires sessions itself.
func (s *RedisStore) GC(context.Context, time.Duration) error { return nil }
