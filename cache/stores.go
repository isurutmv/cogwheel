package cache

import (
	"context"
	"crypto/sha1" //nolint:gosec // file names for cache keys, not security
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/redis"
)

func expiry(ttl time.Duration) time.Time {
	if ttl <= 0 {
		return time.Time{}
	}
	return clock.Now().Add(ttl)
}

// ---- memory --------------------------------------------------------------------------

type memEntry struct {
	value   []byte
	expires time.Time // zero: never
}

func (e memEntry) live(now time.Time) bool { return e.expires.IsZero() || now.Before(e.expires) }

// MemoryStore keeps values in this process's memory: for tests and single
// servers.
type MemoryStore struct {
	mu   sync.Mutex
	data map[string]memEntry
	ops  int
}

// NewMemoryStore returns an empty memory store.
func NewMemoryStore() *MemoryStore { return &MemoryStore{data: map[string]memEntry{}} }

func (s *MemoryStore) sweep(now time.Time) {
	if s.ops++; s.ops < 1024 {
		return
	}
	s.ops = 0
	for k, e := range s.data {
		if !e.live(now) {
			delete(s.data, k)
		}
	}
}

// Get implements Store.
func (s *MemoryStore) Get(_ context.Context, key string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.data[key]
	if !ok || !e.live(clock.Now()) {
		return nil, false, nil
	}
	return append([]byte(nil), e.value...), true, nil
}

// Put implements Store.
func (s *MemoryStore) Put(_ context.Context, key string, value []byte, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(clock.Now())
	s.data[key] = memEntry{value: append([]byte(nil), value...), expires: expiry(ttl)}
	return nil
}

// Add implements Store.
func (s *MemoryStore) Add(_ context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.data[key]; ok && e.live(clock.Now()) {
		return false, nil
	}
	s.data[key] = memEntry{value: append([]byte(nil), value...), expires: expiry(ttl)}
	return true, nil
}

// Increment implements Store.
func (s *MemoryStore) Increment(_ context.Context, key string, by int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.data[key]
	var n int64
	if ok && e.live(clock.Now()) {
		var err error
		if n, err = strconv.ParseInt(string(e.value), 10, 64); err != nil {
			return 0, fmt.Errorf("cache: %q doesn't hold an integer", key)
		}
	} else {
		e = memEntry{}
	}
	n += by
	e.value = []byte(strconv.FormatInt(n, 10))
	s.data[key] = e
	return n, nil
}

// Forget implements Store.
func (s *MemoryStore) Forget(_ context.Context, key string) error {
	s.mu.Lock()
	delete(s.data, key)
	s.mu.Unlock()
	return nil
}

// ForgetIf implements Store.
func (s *MemoryStore) ForgetIf(_ context.Context, key string, value []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.data[key]; ok && e.live(clock.Now()) && string(e.value) == string(value) {
		delete(s.data, key)
		return true, nil
	}
	return false, nil
}

// Flush implements Store.
func (s *MemoryStore) Flush(context.Context) error {
	s.mu.Lock()
	s.data = map[string]memEntry{}
	s.mu.Unlock()
	return nil
}

// ---- null ------------------------------------------------------------------------------

// NullStore caches nothing: every Get misses. Useful to switch caching off.
type NullStore struct{}

// Get implements Store.
func (NullStore) Get(context.Context, string) ([]byte, bool, error) { return nil, false, nil }

// Put implements Store.
func (NullStore) Put(context.Context, string, []byte, time.Duration) error { return nil }

// Add implements Store; it always succeeds, so locks never block.
func (NullStore) Add(context.Context, string, []byte, time.Duration) (bool, error) {
	return true, nil
}

// Increment implements Store.
func (NullStore) Increment(_ context.Context, _ string, by int64) (int64, error) { return by, nil }

// Forget implements Store.
func (NullStore) Forget(context.Context, string) error { return nil }

// ForgetIf implements Store.
func (NullStore) ForgetIf(context.Context, string, []byte) (bool, error) { return true, nil }

// Flush implements Store.
func (NullStore) Flush(context.Context) error { return nil }

// ---- file -------------------------------------------------------------------------------

// FileStore keeps one file per key under a directory (by default
// storage/framework/cache/data). Each file starts with a 10-digit Unix expiry
// (0000000000: never). Add is atomic across processes; Increment only within
// one process.
type FileStore struct {
	dir string
	mu  sync.Mutex
}

// NewFileStore returns a store in dir, created on first write.
func NewFileStore(dir string) *FileStore { return &FileStore{dir: dir} }

func (s *FileStore) path(key string) string {
	sum := sha1.Sum([]byte(key)) //nolint:gosec // file names, not security
	h := hex.EncodeToString(sum[:])
	return filepath.Join(s.dir, h[:2], h[2:4], h)
}

func encodeFile(value []byte, ttl time.Duration) []byte {
	var exp int64
	if ttl > 0 {
		exp = clock.Now().Add(ttl).Unix()
		if ttl < time.Second {
			exp++ // never round a short ttl down to "already expired"
		}
	}
	return append([]byte(fmt.Sprintf("%010d", exp)), value...)
}

// read returns the value, or found=false for missing, expired or partly
// written files.
func (s *FileStore) read(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path) //nolint:gosec // inside the cache directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(data) < 10 {
		return nil, false, nil
	}
	exp, err := strconv.ParseInt(string(data[:10]), 10, 64)
	if err != nil {
		return nil, false, nil //nolint:nilerr // a partly written file is a miss
	}
	if exp != 0 && clock.Now().Unix() >= exp {
		_ = os.Remove(path)
		return nil, false, nil
	}
	return data[10:], true, nil
}

func (s *FileStore) write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // the app's own storage directory
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Get implements Store.
func (s *FileStore) Get(_ context.Context, key string) ([]byte, bool, error) {
	return s.read(s.path(key))
}

// Put implements Store.
func (s *FileStore) Put(_ context.Context, key string, value []byte, ttl time.Duration) error {
	return s.write(s.path(key), encodeFile(value, ttl))
}

// Add implements Store.
func (s *FileStore) Add(_ context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.path(key)
	if _, ok, err := s.read(path); err != nil || ok {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // the app's own storage directory
		return false, err
	}
	// O_EXCL makes creation atomic across processes; read removed expired files.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644) //nolint:gosec // inside the cache directory
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = f.Write(encodeFile(value, ttl))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err == nil, err
}

// Increment implements Store.
func (s *FileStore) Increment(_ context.Context, key string, by int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.path(key)
	raw, ok, err := s.read(path)
	if err != nil {
		return 0, err
	}
	var n int64
	keepExp := []byte("0000000000")
	if ok {
		if n, err = strconv.ParseInt(string(raw), 10, 64); err != nil {
			return 0, fmt.Errorf("cache: %q doesn't hold an integer", key)
		}
		if data, err := os.ReadFile(path); err == nil && len(data) >= 10 { //nolint:gosec // inside the cache directory
			keepExp = data[:10]
		}
	}
	n += by
	return n, s.write(path, append(append([]byte(nil), keepExp...), strconv.FormatInt(n, 10)...))
}

// Forget implements Store.
func (s *FileStore) Forget(_ context.Context, key string) error {
	err := os.Remove(s.path(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// ForgetIf implements Store.
func (s *FileStore) ForgetIf(_ context.Context, key string, value []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.path(key)
	raw, ok, err := s.read(path)
	if err != nil || !ok || string(raw) != string(value) {
		return false, err
	}
	return true, os.Remove(path)
}

// Flush implements Store.
func (s *FileStore) Flush(context.Context) error {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(s.dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// ---- database ------------------------------------------------------------------------------

// DatabaseStore keeps values in a table with key (primary), value and
// expiration (Unix seconds, 0: never) columns; `cogwheel make:cache-table`
// creates it.
type DatabaseStore struct {
	db    func() (*database.DB, error)
	table string
}

// NewDatabaseStore returns a store on table (default "cache").
func NewDatabaseStore(db func() (*database.DB, error), table string) *DatabaseStore {
	if table == "" {
		table = "cache"
	}
	return &DatabaseStore{db: db, table: table}
}

type dbRow struct {
	Key        string
	Value      string
	Expiration int64
}

func dbExpiration(ttl time.Duration) int64 {
	if ttl <= 0 {
		return 0
	}
	return clock.Now().Add(ttl + time.Second - 1).Unix() // round up
}

func (s *DatabaseStore) live(r dbRow) bool {
	return r.Expiration == 0 || clock.Now().Unix() < r.Expiration
}

// Get implements Store.
func (s *DatabaseStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	db, err := s.db()
	if err != nil {
		return nil, false, err
	}
	var row dbRow
	err = db.Table(s.table).Where("key", key).Scan(ctx, &row)
	if errors.Is(err, database.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !s.live(row) {
		_, _ = db.Table(s.table).Where("key", key).Where("expiration", row.Expiration).Delete(ctx)
		return nil, false, nil
	}
	return []byte(row.Value), true, nil
}

// Put implements Store.
func (s *DatabaseStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.Table(s.table).Upsert(ctx, []database.Map{{"key": key, "value": string(value), "expiration": dbExpiration(ttl)}},
		[]string{"key"}, "value", "expiration")
	return err
}

// Add implements Store.
func (s *DatabaseStore) Add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	db, err := s.db()
	if err != nil {
		return false, err
	}
	// Clear an expired row first; the insert below only succeeds for a free key.
	if _, err := db.Table(s.table).Where("key", key).Where("expiration", ">", 0).
		Where("expiration", "<=", clock.Now().Unix()).Delete(ctx); err != nil {
		return false, err
	}
	n, err := db.Table(s.table).InsertOrIgnore(ctx, database.Map{"key": key, "value": string(value), "expiration": dbExpiration(ttl)})
	return n == 1, err
}

// Increment implements Store.
func (s *DatabaseStore) Increment(ctx context.Context, key string, by int64) (int64, error) {
	db, err := s.db()
	if err != nil {
		return 0, err
	}
	var n int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		var row dbRow
		err := db.Table(s.table).Where("key", key).LockForUpdate().Scan(ctx, &row)
		switch {
		case errors.Is(err, database.ErrNotFound), err == nil && !s.live(row):
			n = by
			_, err = db.Table(s.table).Upsert(ctx, []database.Map{{"key": key, "value": strconv.FormatInt(n, 10), "expiration": 0}},
				[]string{"key"}, "value", "expiration")
			return err
		case err != nil:
			return err
		}
		cur, perr := strconv.ParseInt(row.Value, 10, 64)
		if perr != nil {
			return fmt.Errorf("cache: %q doesn't hold an integer", key)
		}
		n = cur + by
		_, err = db.Table(s.table).Where("key", key).Update(ctx, database.Map{"value": strconv.FormatInt(n, 10)})
		return err
	})
	return n, err
}

// Forget implements Store.
func (s *DatabaseStore) Forget(ctx context.Context, key string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.Table(s.table).Where("key", key).Delete(ctx)
	return err
}

// ForgetIf implements Store.
func (s *DatabaseStore) ForgetIf(ctx context.Context, key string, value []byte) (bool, error) {
	db, err := s.db()
	if err != nil {
		return false, err
	}
	n, err := db.Table(s.table).Where("key", key).Where("value", string(value)).Delete(ctx)
	return n == 1, err
}

// Flush implements Store.
func (s *DatabaseStore) Flush(ctx context.Context) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.Table(s.table).Delete(ctx)
	return err
}

// ---- redis ------------------------------------------------------------------------------------

// RedisStore keeps values in Redis. Flush deletes only keys with the store's
// prefix, so apps can share a server.
type RedisStore struct {
	client func() (*redis.Client, error)
	prefix string
}

// NewRedisStore returns a store; prefix scopes Flush (the repository adds the
// same prefix to every key).
func NewRedisStore(client func() (*redis.Client, error), prefix string) *RedisStore {
	return &RedisStore{client: client, prefix: prefix}
}

// Get implements Store.
func (s *RedisStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	c, err := s.client()
	if err != nil {
		return nil, false, err
	}
	v, err := c.Get(ctx, key)
	if errors.Is(err, redis.ErrNil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(v), true, nil
}

// Put implements Store.
func (s *RedisStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.Set(ctx, key, string(value), ttl)
}

// Add implements Store.
func (s *RedisStore) Add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	c, err := s.client()
	if err != nil {
		return false, err
	}
	return c.SetNX(ctx, key, string(value), ttl)
}

// Increment implements Store.
func (s *RedisStore) Increment(ctx context.Context, key string, by int64) (int64, error) {
	c, err := s.client()
	if err != nil {
		return 0, err
	}
	return c.IncrBy(ctx, key, by)
}

// Forget implements Store.
func (s *RedisStore) Forget(ctx context.Context, key string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	_, err = c.Del(ctx, key)
	return err
}

var forgetIf = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end
return 0`)

// ForgetIf implements Store.
func (s *RedisStore) ForgetIf(ctx context.Context, key string, value []byte) (bool, error) {
	c, err := s.client()
	if err != nil {
		return false, err
	}
	return redis.Bool(forgetIf.Run(ctx, c, []string{key}, string(value)))
}

// Flush implements Store.
func (s *RedisStore) Flush(ctx context.Context) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	if s.prefix == "" {
		_, err := c.Do(ctx, "FLUSHDB")
		return err
	}
	keys, err := c.Scan(ctx, escapeGlob(s.prefix)+"*")
	if err != nil {
		return err
	}
	for len(keys) > 0 {
		n := min(len(keys), 500)
		if _, err := c.Del(ctx, keys[:n]...); err != nil {
			return err
		}
		keys = keys[n:]
	}
	return nil
}

func escapeGlob(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`)
	return r.Replace(s)
}
