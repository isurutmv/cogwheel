package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/redis"
)

// RedisStore keeps counts in Redis, so servers behind a load balancer share
// limits.
type RedisStore struct {
	client func() (*redis.Client, error)
	prefix string
}

// NewRedisStore returns a store on the client; keys get the client's prefix.
func NewRedisStore(client func() (*redis.Client, error)) *RedisStore {
	s := &RedisStore{client: client}
	if c, err := client(); err == nil {
		s.prefix = c.Prefix()
	}
	return s
}

// hit counts one hit and starts the window on the first one, atomically.
var hit = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
local ttl = redis.call('PTTL', KEYS[1])
if ttl < 0 then redis.call('PEXPIRE', KEYS[1], ARGV[1]); ttl = tonumber(ARGV[1]) end
return {n, ttl}`)

func pair(v any) (int, time.Duration, error) {
	arr, ok := v.([]any)
	if !ok || len(arr) != 2 {
		return 0, 0, fmt.Errorf("ratelimit: unexpected reply %v", v)
	}
	n, _ := arr[0].(int64)
	ttl, _ := arr[1].(int64)
	return int(n), time.Duration(ttl) * time.Millisecond, nil
}

// Hit implements Store.
func (s *RedisStore) Hit(ctx context.Context, key string, decay time.Duration) (int, time.Time, error) {
	c, err := s.client()
	if err != nil {
		return 0, time.Time{}, err
	}
	v, err := hit.Run(ctx, c, []string{s.prefix + key}, max(decay.Milliseconds(), 1))
	if err != nil {
		return 0, time.Time{}, err
	}
	n, ttl, err := pair(v)
	return n, clock.Now().Add(ttl), err
}

var get = redis.NewScript(`return {tonumber(redis.call('GET', KEYS[1]) or '0'), redis.call('PTTL', KEYS[1])}`)

// Get implements Store.
func (s *RedisStore) Get(ctx context.Context, key string) (int, time.Time, error) {
	c, err := s.client()
	if err != nil {
		return 0, time.Time{}, err
	}
	v, err := get.Run(ctx, c, []string{s.prefix + key})
	if errors.Is(err, redis.ErrNil) {
		return 0, time.Time{}, nil
	}
	if err != nil {
		return 0, time.Time{}, err
	}
	n, ttl, err := pair(v)
	if n == 0 || ttl <= 0 {
		return 0, time.Time{}, err
	}
	return n, clock.Now().Add(ttl), err
}

// Clear implements Store.
func (s *RedisStore) Clear(ctx context.Context, key string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	_, err = c.Del(ctx, s.prefix+key)
	return err
}
