package session

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/clock"
	"github.com/isurutmv/cogwheel/database"
)

// Store persists sessions by ID. Implement it for custom drivers.
type Store interface {
	// Read returns the session data, or nil when there is none or it expired.
	Read(ctx context.Context, id string) ([]byte, error)
	// Write saves the session data.
	Write(ctx context.Context, id string, data []byte, lifetime time.Duration) error
	// Destroy deletes a session.
	Destroy(ctx context.Context, id string) error
	// GC deletes sessions idle for longer than lifetime.
	GC(ctx context.Context, lifetime time.Duration) error
}

// ---- memory ---------------------------------------------------------------------

type memEntry struct {
	data    []byte
	expires time.Time
}

// MemoryStore keeps sessions in memory: for tests and single-process tools.
type MemoryStore struct {
	mu   sync.Mutex
	data map[string]memEntry
}

// NewMemoryStore returns an empty memory store.
func NewMemoryStore() *MemoryStore { return &MemoryStore{data: map[string]memEntry{}} }

// Read implements Store.
func (m *MemoryStore) Read(_ context.Context, id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.data[id]
	if !ok || clock.Now().After(e.expires) {
		return nil, nil
	}
	return e.data, nil
}

// Write implements Store.
func (m *MemoryStore) Write(_ context.Context, id string, data []byte, lifetime time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[id] = memEntry{data: append([]byte(nil), data...), expires: clock.Now().Add(lifetime)}
	return nil
}

// Destroy implements Store.
func (m *MemoryStore) Destroy(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, id)
	return nil
}

// GC implements Store.
func (m *MemoryStore) GC(context.Context, time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := clock.Now()
	for id, e := range m.data {
		if now.After(e.expires) {
			delete(m.data, id)
		}
	}
	return nil
}

// Len returns the number of stored sessions.
func (m *MemoryStore) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.data)
}

// ---- files ----------------------------------------------------------------------

// FileStore keeps each session in a file named after its ID. A session expires
// when its file hasn't been written for the lifetime.
type FileStore struct {
	dir      string
	lifetime time.Duration
}

// NewFileStore stores sessions in dir (created if needed).
func NewFileStore(dir string, lifetime time.Duration) *FileStore {
	return &FileStore{dir: dir, lifetime: lifetime}
}

func (f *FileStore) path(id string) string { return filepath.Join(f.dir, id) }

// Read implements Store.
func (f *FileStore) Read(_ context.Context, id string) ([]byte, error) {
	if !validID(id) {
		return nil, nil
	}
	info, err := os.Stat(f.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if f.lifetime > 0 && clock.Since(info.ModTime()) > f.lifetime {
		return nil, nil
	}
	return os.ReadFile(f.path(id))
}

// Write implements Store. The file is replaced atomically.
func (f *FileStore) Write(_ context.Context, id string, data []byte, _ time.Duration) error {
	if !validID(id) {
		return errors.New("session: invalid id")
	}
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(f.dir, ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), f.path(id))
}

// Touch refreshes a session's expiry without rewriting it.
func (f *FileStore) Touch(_ context.Context, id string) error {
	if !validID(id) {
		return nil
	}
	now := clock.Now()
	return os.Chtimes(f.path(id), now, now)
}

// Destroy implements Store.
func (f *FileStore) Destroy(_ context.Context, id string) error {
	if !validID(id) {
		return nil
	}
	err := os.Remove(f.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// GC implements Store.
func (f *FileStore) GC(_ context.Context, lifetime time.Duration) error {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() || (!validID(e.Name()) && !strings.HasPrefix(e.Name(), ".tmp-")) {
			continue // not ours
		}
		if info, err := e.Info(); err == nil && clock.Since(info.ModTime()) > lifetime {
			_ = os.Remove(filepath.Join(f.dir, e.Name()))
		}
	}
	return nil
}

// ---- database -------------------------------------------------------------------

// DatabaseStore keeps sessions in a table with id, payload and last_activity
// columns (`cogwheel make:session-table` writes its migration).
type DatabaseStore struct {
	db       func() (*database.DB, error)
	table    string
	lifetime time.Duration
}

// NewDatabaseStore stores sessions in table on the connection db returns.
func NewDatabaseStore(db func() (*database.DB, error), table string, lifetime time.Duration) *DatabaseStore {
	if table == "" {
		table = "sessions"
	}
	return &DatabaseStore{db: db, table: table, lifetime: lifetime}
}

// Read implements Store.
func (d *DatabaseStore) Read(ctx context.Context, id string) ([]byte, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	var row struct {
		Payload      string
		LastActivity int64
	}
	err = db.Table(d.table).Select("payload", "last_activity").Where("id", id).UseWriter().Scan(ctx, &row)
	if errors.Is(err, database.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if d.lifetime > 0 && row.LastActivity < clock.Now().Add(-d.lifetime).Unix() {
		return nil, nil
	}
	return []byte(row.Payload), nil
}

// Write implements Store.
func (d *DatabaseStore) Write(ctx context.Context, id string, data []byte, _ time.Duration) error {
	db, err := d.db()
	if err != nil {
		return err
	}
	_, err = db.Table(d.table).Upsert(ctx, []database.Map{{
		"id": id, "payload": string(data), "last_activity": clock.Now().Unix(),
	}}, []string{"id"}, "payload", "last_activity")
	return err
}

// Touch refreshes a session's last activity.
func (d *DatabaseStore) Touch(ctx context.Context, id string) error {
	db, err := d.db()
	if err != nil {
		return err
	}
	_, err = db.Table(d.table).Where("id", id).Update(ctx, database.Map{"last_activity": clock.Now().Unix()})
	return err
}

// Destroy implements Store.
func (d *DatabaseStore) Destroy(ctx context.Context, id string) error {
	db, err := d.db()
	if err != nil {
		return err
	}
	_, err = db.Table(d.table).Where("id", id).Delete(ctx)
	return err
}

// GC implements Store.
func (d *DatabaseStore) GC(ctx context.Context, lifetime time.Duration) error {
	db, err := d.db()
	if err != nil {
		return err
	}
	_, err = db.Table(d.table).Where("last_activity", "<", clock.Now().Add(-lifetime).Unix()).Delete(ctx)
	return err
}
