package broadcast

import (
	"context"
	"encoding/json"
	"sort"
	"sync"

	"github.com/isurutmv/cogwheel/redis"
)

// PresenceStore keeps who is in each presence channel. A member may be connected
// several times (tabs); they join with the first connection and leave with
// the last.
type PresenceStore interface {
	// Join adds a connection and reports whether it is the member's first.
	Join(ctx context.Context, channel string, m Member, connID string) (first bool, err error)
	// Leave removes a connection and reports whether it was the member's last.
	Leave(ctx context.Context, channel, userID, connID string) (last bool, err error)
	// Members lists a channel's members.
	Members(ctx context.Context, channel string) ([]Member, error)
}

type memEntry struct {
	member Member
	conns  map[string]struct{}
}

// MemoryPresence keeps presence in this process: right for one server.
type MemoryPresence struct {
	mu       sync.Mutex
	channels map[string]map[string]*memEntry
}

// NewMemoryPresence returns an empty memory presence store.
func NewMemoryPresence() *MemoryPresence {
	return &MemoryPresence{channels: map[string]map[string]*memEntry{}}
}

// Join implements PresenceStore.
func (p *MemoryPresence) Join(_ context.Context, channel string, m Member, connID string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.channels[channel] == nil {
		p.channels[channel] = map[string]*memEntry{}
	}
	e := p.channels[channel][m.UserID]
	if e == nil {
		e = &memEntry{member: m, conns: map[string]struct{}{}}
		p.channels[channel][m.UserID] = e
	}
	e.member = m
	e.conns[connID] = struct{}{}
	return len(e.conns) == 1, nil
}

// Leave implements PresenceStore.
func (p *MemoryPresence) Leave(_ context.Context, channel, userID, connID string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.channels[channel][userID]
	if e == nil {
		return false, nil
	}
	delete(e.conns, connID)
	if len(e.conns) > 0 {
		return false, nil
	}
	delete(p.channels[channel], userID)
	if len(p.channels[channel]) == 0 {
		delete(p.channels, channel)
	}
	return true, nil
}

// Members implements PresenceStore.
func (p *MemoryPresence) Members(_ context.Context, channel string) ([]Member, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Member, 0, len(p.channels[channel]))
	for _, e := range p.channels[channel] {
		out = append(out, e.member)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UserID < out[j].UserID })
	return out, nil
}

// RedisPresence keeps presence in Redis, so every server sees the same
// members. If a server crashes, its connections stay listed until the
// members reconnect and leave; RedisPresence.Clear resets a channel.
type RedisPresence struct {
	client func() (*redis.Client, error)
	prefix string
}

// NewRedisPresence returns a Redis presence store; keys get prefix.
func NewRedisPresence(client func() (*redis.Client, error), prefix string) *RedisPresence {
	return &RedisPresence{client: client, prefix: prefix}
}

func (p *RedisPresence) keys(channel, userID string) []string {
	base := p.prefix + "presence:" + channel
	return []string{base + ":members", base + ":conns:" + userID}
}

var joinScript = redis.NewScript(`
redis.call('SADD', KEYS[2], ARGV[2])
redis.call('HSET', KEYS[1], ARGV[1], ARGV[3])
return redis.call('SCARD', KEYS[2])`)

var leaveScript = redis.NewScript(`
redis.call('SREM', KEYS[2], ARGV[2])
local n = redis.call('SCARD', KEYS[2])
if n == 0 then redis.call('HDEL', KEYS[1], ARGV[1]) end
return n`)

// Join implements PresenceStore.
func (p *RedisPresence) Join(ctx context.Context, channel string, m Member, connID string) (bool, error) {
	c, err := p.client()
	if err != nil {
		return false, err
	}
	info, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	n, err := redis.Int(joinScript.Run(ctx, c, p.keys(channel, m.UserID), m.UserID, connID, string(info)))
	return n == 1, err
}

// Leave implements PresenceStore.
func (p *RedisPresence) Leave(ctx context.Context, channel, userID, connID string) (bool, error) {
	c, err := p.client()
	if err != nil {
		return false, err
	}
	n, err := redis.Int(leaveScript.Run(ctx, c, p.keys(channel, userID), userID, connID))
	return n == 0, err
}

// Members implements PresenceStore.
func (p *RedisPresence) Members(ctx context.Context, channel string) ([]Member, error) {
	c, err := p.client()
	if err != nil {
		return nil, err
	}
	vals, err := redis.Strings(c.Do(ctx, "HVALS", p.keys(channel, "")[0]))
	if err != nil {
		return nil, err
	}
	out := make([]Member, 0, len(vals))
	for _, v := range vals {
		var m Member
		if json.Unmarshal([]byte(v), &m) == nil {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UserID < out[j].UserID })
	return out, nil
}

// Clear forgets a channel's members.
func (p *RedisPresence) Clear(ctx context.Context, channel string) error {
	c, err := p.client()
	if err != nil {
		return err
	}
	keys, err := c.Scan(ctx, p.prefix+"presence:"+channel+":*")
	if err != nil {
		return err
	}
	_, err = c.Del(ctx, keys...)
	return err
}
