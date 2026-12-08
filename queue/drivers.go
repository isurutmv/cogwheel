package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/redis"
)

// Driver stores and hands out jobs for one connection.
type Driver interface {
	// Push adds a payload to a queue, available after delay.
	Push(ctx context.Context, queue string, payload []byte, delay time.Duration) error
	// Pop reserves the next available job, or returns nil when there is none.
	// A reservation older than the connection's retry-after is handed out again
	// (its worker is presumed dead).
	Pop(ctx context.Context, queue string) (*Reserved, error)
	// Ack deletes a finished job.
	Ack(ctx context.Context, r *Reserved) error
	// Release puts a reserved job back, available after delay.
	Release(ctx context.Context, r *Reserved, delay time.Duration) error
	// Size counts a queue's jobs, waiting, delayed and reserved.
	Size(ctx context.Context, queue string) (int64, error)
	// Clear deletes a queue's jobs and returns how many there were.
	Clear(ctx context.Context, queue string) (int64, error)
}

// Reserved is a job taken from a queue.
type Reserved struct {
	ID       string // the driver's handle
	Queue    string
	Payload  []byte
	Attempts int // including this one
}

// ---- memory -----------------------------------------------------------------------------

type memJob struct {
	id        int64
	payload   []byte
	attempts  int
	available time.Time
	reserved  time.Time // zero: not reserved
}

// MemoryDriver keeps queues in this process: for tests, or work that can be lost
// on restart.
type MemoryDriver struct {
	mu         sync.Mutex
	queues     map[string][]*memJob
	next       int64
	retryAfter time.Duration
}

// NewMemoryDriver returns an empty memory driver.
func NewMemoryDriver(retryAfter time.Duration) *MemoryDriver {
	if retryAfter <= 0 {
		retryAfter = 90 * time.Second
	}
	return &MemoryDriver{queues: map[string][]*memJob{}, retryAfter: retryAfter}
}

// Push implements Driver.
func (d *MemoryDriver) Push(_ context.Context, queue string, payload []byte, delay time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.next++
	d.queues[queue] = append(d.queues[queue], &memJob{id: d.next, payload: append([]byte(nil), payload...), available: clock.Now().Add(delay)})
	return nil
}

// Pop implements Driver.
func (d *MemoryDriver) Pop(_ context.Context, queue string) (*Reserved, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := clock.Now()
	for _, j := range d.queues[queue] {
		free := j.reserved.IsZero() && !now.Before(j.available)
		stale := !j.reserved.IsZero() && now.Sub(j.reserved) >= d.retryAfter
		if free || stale {
			j.reserved = now
			j.attempts++
			return &Reserved{ID: strconv.FormatInt(j.id, 10), Queue: queue, Payload: j.payload, Attempts: j.attempts}, nil
		}
	}
	return nil, nil
}

func (d *MemoryDriver) find(r *Reserved) (int, *memJob) {
	for i, j := range d.queues[r.Queue] {
		if strconv.FormatInt(j.id, 10) == r.ID {
			return i, j
		}
	}
	return -1, nil
}

// Ack implements Driver.
func (d *MemoryDriver) Ack(_ context.Context, r *Reserved) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if i, _ := d.find(r); i >= 0 {
		q := d.queues[r.Queue]
		d.queues[r.Queue] = append(q[:i:i], q[i+1:]...)
	}
	return nil
}

// Release implements Driver.
func (d *MemoryDriver) Release(_ context.Context, r *Reserved, delay time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, j := d.find(r); j != nil {
		j.reserved = time.Time{}
		j.available = clock.Now().Add(delay)
	}
	return nil
}

// Size implements Driver.
func (d *MemoryDriver) Size(_ context.Context, queue string) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return int64(len(d.queues[queue])), nil
}

// Clear implements Driver.
func (d *MemoryDriver) Clear(_ context.Context, queue string) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := len(d.queues[queue])
	delete(d.queues, queue)
	return int64(n), nil
}

// ---- database ---------------------------------------------------------------------------

// DatabaseDriver keeps jobs in a table (default "jobs") with id, queue, payload,
// attempts, reserved_at, available_at and created_at columns (Unix seconds).
// Workers take jobs with SELECT ... FOR UPDATE SKIP LOCKED where the database
// supports it.
type DatabaseDriver struct {
	db         func() (*database.DB, error)
	table      string
	retryAfter time.Duration
}

// NewDatabaseDriver returns a database driver.
func NewDatabaseDriver(db func() (*database.DB, error), table string, retryAfter time.Duration) *DatabaseDriver {
	if table == "" {
		table = "jobs"
	}
	if retryAfter <= 0 {
		retryAfter = 90 * time.Second
	}
	return &DatabaseDriver{db: db, table: table, retryAfter: retryAfter}
}

// Push implements Driver.
func (d *DatabaseDriver) Push(ctx context.Context, queue string, payload []byte, delay time.Duration) error {
	db, err := d.db()
	if err != nil {
		return err
	}
	now := clock.Now()
	return db.Table(d.table).Insert(ctx, database.Map{
		"queue": queue, "payload": string(payload), "attempts": 0,
		"available_at": now.Add(delay).Unix(), "created_at": now.Unix(),
	})
}

type dbJob struct {
	ID       int64
	Payload  string
	Attempts int
}

// Pop implements Driver.
func (d *DatabaseDriver) Pop(ctx context.Context, queue string) (*Reserved, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	var r *Reserved
	err = db.Transaction(ctx, func(ctx context.Context) error {
		now := clock.Now().Unix()
		var job dbJob
		err := db.Table(d.table).Select("id", "payload", "attempts").
			Where("queue", queue).
			WhereRaw("((reserved_at IS NULL AND available_at <= ?) OR reserved_at <= ?)", now, now-int64(d.retryAfter/time.Second)).
			OrderBy("id").Limit(1).SkipLocked().Scan(ctx, &job)
		if errors.Is(err, database.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := db.Table(d.table).Where("id", job.ID).
			Update(ctx, database.Map{"reserved_at": now, "attempts": job.Attempts + 1}); err != nil {
			return err
		}
		r = &Reserved{ID: strconv.FormatInt(job.ID, 10), Queue: queue, Payload: []byte(job.Payload), Attempts: job.Attempts + 1}
		return nil
	})
	return r, err
}

// Ack implements Driver.
func (d *DatabaseDriver) Ack(ctx context.Context, r *Reserved) error {
	db, err := d.db()
	if err != nil {
		return err
	}
	_, err = db.Table(d.table).Where("id", r.ID).Delete(ctx)
	return err
}

// Release implements Driver.
func (d *DatabaseDriver) Release(ctx context.Context, r *Reserved, delay time.Duration) error {
	db, err := d.db()
	if err != nil {
		return err
	}
	_, err = db.Table(d.table).Where("id", r.ID).Update(ctx, database.Map{
		"reserved_at": nil, "available_at": clock.Now().Add(delay).Unix(),
	})
	return err
}

// Size implements Driver.
func (d *DatabaseDriver) Size(ctx context.Context, queue string) (int64, error) {
	db, err := d.db()
	if err != nil {
		return 0, err
	}
	return db.Table(d.table).Where("queue", queue).Count(ctx)
}

// Clear implements Driver.
func (d *DatabaseDriver) Clear(ctx context.Context, queue string) (int64, error) {
	db, err := d.db()
	if err != nil {
		return 0, err
	}
	return db.Table(d.table).Where("queue", queue).Delete(ctx)
}

// ---- redis -----------------------------------------------------------------------------------

// RedisDriver keeps each queue in a list, with sorted sets for delayed and
// reserved jobs, moved atomically by Lua scripts.
type RedisDriver struct {
	client     func() (*redis.Client, error)
	prefix     string
	retryAfter time.Duration
}

// NewRedisDriver returns a redis driver; keys are prefix + "queues:" + name.
func NewRedisDriver(client func() (*redis.Client, error), prefix string, retryAfter time.Duration) *RedisDriver {
	if retryAfter <= 0 {
		retryAfter = 90 * time.Second
	}
	return &RedisDriver{client: client, prefix: prefix, retryAfter: retryAfter}
}

func (d *RedisDriver) keys(queue string) (list, delayed, reserved string) {
	base := d.prefix + "queues:" + queue
	return base, base + ":delayed", base + ":reserved"
}

// Push implements Driver.
func (d *RedisDriver) Push(ctx context.Context, queue string, payload []byte, delay time.Duration) error {
	c, err := d.client()
	if err != nil {
		return err
	}
	list, delayed, _ := d.keys(queue)
	if delay > 0 {
		_, err = c.Do(ctx, "ZADD", delayed, clock.Now().Add(delay).UnixMilli(), payload)
	} else {
		_, err = c.Do(ctx, "RPUSH", list, payload)
	}
	return err
}

// migrate moves due jobs from a sorted set onto the list.
var migrate = redis.NewScript(`
local due = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', ARGV[1], 'LIMIT', 0, 100)
if #due > 0 then
  redis.call('ZREM', KEYS[1], unpack(due))
  redis.call('RPUSH', KEYS[2], unpack(due))
end
return #due`)

// pop takes the next job, counts the attempt (the payload starts with
// {"attempts":N) and records the reservation.
var pop = redis.NewScript(`
local job = redis.call('LPOP', KEYS[1])
if not job then return false end
local reserved = string.gsub(job, '^{"attempts":(%d+)', function(n) return '{"attempts":' .. (tonumber(n) + 1) end, 1)
redis.call('ZADD', KEYS[2], ARGV[1], reserved)
return reserved`)

// Pop implements Driver.
func (d *RedisDriver) Pop(ctx context.Context, queue string) (*Reserved, error) {
	c, err := d.client()
	if err != nil {
		return nil, err
	}
	list, delayed, reserved := d.keys(queue)
	now := clock.Now().UnixMilli()
	for _, from := range []string{delayed, reserved} {
		if _, err := migrate.Run(ctx, c, []string{from, list}, now); err != nil {
			return nil, err
		}
	}
	v, err := pop.Run(ctx, c, []string{list, reserved}, clock.Now().Add(d.retryAfter).UnixMilli())
	if err != nil || v == nil {
		return nil, err
	}
	s, _ := v.(string)
	var p struct {
		Attempts int `json:"attempts"`
	}
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return nil, fmt.Errorf("queue: corrupt payload on %s: %w", queue, err)
	}
	return &Reserved{ID: s, Queue: queue, Payload: []byte(s), Attempts: p.Attempts}, nil
}

// Ack implements Driver.
func (d *RedisDriver) Ack(ctx context.Context, r *Reserved) error {
	c, err := d.client()
	if err != nil {
		return err
	}
	_, _, reserved := d.keys(r.Queue)
	_, err = c.Do(ctx, "ZREM", reserved, r.ID)
	return err
}

var release = redis.NewScript(`
redis.call('ZREM', KEYS[1], ARGV[1])
redis.call('ZADD', KEYS[2], ARGV[2], ARGV[1])
return 1`)

// Release implements Driver.
func (d *RedisDriver) Release(ctx context.Context, r *Reserved, delay time.Duration) error {
	c, err := d.client()
	if err != nil {
		return err
	}
	_, delayed, reserved := d.keys(r.Queue)
	_, err = release.Run(ctx, c, []string{reserved, delayed}, r.ID, clock.Now().Add(delay).UnixMilli())
	return err
}

var size = redis.NewScript(`
return redis.call('LLEN', KEYS[1]) + redis.call('ZCARD', KEYS[2]) + redis.call('ZCARD', KEYS[3])`)

// Size implements Driver.
func (d *RedisDriver) Size(ctx context.Context, queue string) (int64, error) {
	c, err := d.client()
	if err != nil {
		return 0, err
	}
	list, delayed, reserved := d.keys(queue)
	return redis.Int(size.Run(ctx, c, []string{list, delayed, reserved}))
}

// Clear implements Driver.
func (d *RedisDriver) Clear(ctx context.Context, queue string) (int64, error) {
	n, err := d.Size(ctx, queue)
	if err != nil {
		return 0, err
	}
	c, err := d.client()
	if err != nil {
		return 0, err
	}
	list, delayed, reserved := d.keys(queue)
	_, err = c.Del(ctx, list, delayed, reserved)
	return n, err
}
