package queue

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/database"
)

// ---- failed jobs -------------------------------------------------------------------------

// FailedJob is a job that failed for good.
type FailedJob struct {
	ID         int64     `json:"id"`
	UUID       string    `json:"uuid"`
	Connection string    `json:"connection"`
	Queue      string    `json:"queue"`
	Payload    []byte    `json:"payload"`
	Exception  string    `json:"exception"`
	FailedAt   time.Time `json:"failed_at"`
}

// Name returns the job's name from its payload.
func (f FailedJob) Name() string {
	var p Payload
	_ = json.Unmarshal(f.Payload, &p)
	return p.Job
}

// FailedStore records failed jobs so they can be inspected and retried.
type FailedStore interface {
	Log(ctx context.Context, f FailedJob) error
	All(ctx context.Context) ([]FailedJob, error)
	// Find looks a job up by UUID.
	Find(ctx context.Context, uuid string) (*FailedJob, error)
	Forget(ctx context.Context, uuid string) (bool, error)
	Flush(ctx context.Context) error
}

// ErrNotFound is returned for unknown failed jobs and batches.
var ErrNotFound = errors.New("queue: not found")

// MemoryFailedStore keeps failed jobs in memory.
type MemoryFailedStore struct {
	mu   sync.Mutex
	jobs []FailedJob
	next int64
}

// Log implements FailedStore.
func (s *MemoryFailedStore) Log(_ context.Context, f FailedJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	f.ID = s.next
	s.jobs = append(s.jobs, f)
	return nil
}

// All implements FailedStore; newest first.
func (s *MemoryFailedStore) All(context.Context) ([]FailedJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.jobs)
	slices.Reverse(out)
	return out, nil
}

// Find implements FailedStore.
func (s *MemoryFailedStore) Find(_ context.Context, uuid string) (*FailedJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.jobs {
		if f.UUID == uuid {
			return &f, nil
		}
	}
	return nil, ErrNotFound
}

// Forget implements FailedStore.
func (s *MemoryFailedStore) Forget(_ context.Context, uuid string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.jobs {
		if f.UUID == uuid {
			s.jobs = slices.Delete(s.jobs, i, i+1)
			return true, nil
		}
	}
	return false, nil
}

// Flush implements FailedStore.
func (s *MemoryFailedStore) Flush(context.Context) error {
	s.mu.Lock()
	s.jobs = nil
	s.mu.Unlock()
	return nil
}

// DatabaseFailedStore keeps failed jobs in a table (default "failed_jobs").
type DatabaseFailedStore struct {
	db    func() (*database.DB, error)
	table string
}

// NewDatabaseFailedStore returns a database failed-job store.
func NewDatabaseFailedStore(db func() (*database.DB, error), table string) *DatabaseFailedStore {
	if table == "" {
		table = "failed_jobs"
	}
	return &DatabaseFailedStore{db: db, table: table}
}

type failedRow struct {
	ID         int64
	UUID       string
	Connection string
	Queue      string
	Payload    string
	Exception  string
	FailedAt   time.Time
}

func (r failedRow) job() FailedJob {
	return FailedJob{ID: r.ID, UUID: r.UUID, Connection: r.Connection, Queue: r.Queue,
		Payload: []byte(r.Payload), Exception: r.Exception, FailedAt: r.FailedAt}
}

// Log implements FailedStore.
func (s *DatabaseFailedStore) Log(ctx context.Context, f FailedJob) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	return db.Table(s.table).Insert(ctx, database.Map{
		"uuid": f.UUID, "connection": f.Connection, "queue": f.Queue,
		"payload": string(f.Payload), "exception": f.Exception, "failed_at": f.FailedAt.UTC(),
	})
}

// All implements FailedStore; newest first.
func (s *DatabaseFailedStore) All(ctx context.Context) ([]FailedJob, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	var rows []failedRow
	if err := db.Table(s.table).OrderByDesc("id").Scan(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]FailedJob, len(rows))
	for i, r := range rows {
		out[i] = r.job()
	}
	return out, nil
}

// Find implements FailedStore.
func (s *DatabaseFailedStore) Find(ctx context.Context, uuid string) (*FailedJob, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	var row failedRow
	err = db.Table(s.table).Where("uuid", uuid).Scan(ctx, &row)
	if errors.Is(err, database.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	f := row.job()
	return &f, nil
}

// Forget implements FailedStore.
func (s *DatabaseFailedStore) Forget(ctx context.Context, uuid string) (bool, error) {
	db, err := s.db()
	if err != nil {
		return false, err
	}
	n, err := db.Table(s.table).Where("uuid", uuid).Delete(ctx)
	return n > 0, err
}

// Flush implements FailedStore.
func (s *DatabaseFailedStore) Flush(ctx context.Context) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.Table(s.table).Delete(ctx)
	return err
}

// ---- batches ------------------------------------------------------------------------------

// BatchInfo is a batch's progress.
type BatchInfo struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	TotalJobs    int        `json:"total_jobs"`
	PendingJobs  int        `json:"pending_jobs"` // not yet succeeded (failed jobs stay pending)
	FailedJobs   int        `json:"failed_jobs"`
	FailedJobIDs []string   `json:"failed_job_ids"`
	Options      BatchOpts  `json:"options"`
	CreatedAt    time.Time  `json:"created_at"`
	CancelledAt  *time.Time `json:"cancelled_at"`
	FinishedAt   *time.Time `json:"finished_at"`
}

// BatchOpts holds a batch's callbacks and settings.
type BatchOpts struct {
	Then          *Link `json:"then,omitempty"`
	Catch         *Link `json:"catch,omitempty"`
	Finally       *Link `json:"finally,omitempty"`
	AllowFailures bool  `json:"allow_failures,omitempty"`
}

// Progress returns the percentage of jobs that have run.
func (b *BatchInfo) Progress() int {
	if b.TotalJobs == 0 {
		return 100
	}
	return (b.TotalJobs - b.PendingJobs) * 100 / b.TotalJobs
}

// Finished reports whether every job has succeeded.
func (b *BatchInfo) Finished() bool { return b.FinishedAt != nil }

// Cancelled reports whether the batch was cancelled (by a failure, or Cancel).
func (b *BatchInfo) Cancelled() bool { return b.CancelledAt != nil }

// allRan reports whether every job has run at least once (succeeded or failed).
func (b *BatchInfo) allRan() bool { return b.PendingJobs-b.FailedJobs == 0 }

// BatchStore keeps batch progress where every worker sees it.
type BatchStore interface {
	Create(ctx context.Context, b *BatchInfo) error
	Find(ctx context.Context, id string) (*BatchInfo, error)
	// Update applies fn to the stored batch atomically and saves the result.
	Update(ctx context.Context, id string, fn func(b *BatchInfo)) (*BatchInfo, error)
	Delete(ctx context.Context, id string) error
}

// MemoryBatchStore keeps batches in memory.
type MemoryBatchStore struct {
	mu      sync.Mutex
	batches map[string]*BatchInfo
}

// Create implements BatchStore.
func (s *MemoryBatchStore) Create(_ context.Context, b *BatchInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.batches == nil {
		s.batches = map[string]*BatchInfo{}
	}
	cp := *b
	s.batches[b.ID] = &cp
	return nil
}

// Find implements BatchStore.
func (s *MemoryBatchStore) Find(_ context.Context, id string) (*BatchInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.batches[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *b
	return &cp, nil
}

// Update implements BatchStore.
func (s *MemoryBatchStore) Update(_ context.Context, id string, fn func(b *BatchInfo)) (*BatchInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.batches[id]
	if !ok {
		return nil, ErrNotFound
	}
	fn(b)
	cp := *b
	return &cp, nil
}

// Delete implements BatchStore.
func (s *MemoryBatchStore) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	delete(s.batches, id)
	s.mu.Unlock()
	return nil
}

// DatabaseBatchStore keeps batches in a table (default "job_batches").
type DatabaseBatchStore struct {
	db    func() (*database.DB, error)
	table string
}

// NewDatabaseBatchStore returns a database batch store.
func NewDatabaseBatchStore(db func() (*database.DB, error), table string) *DatabaseBatchStore {
	if table == "" {
		table = "job_batches"
	}
	return &DatabaseBatchStore{db: db, table: table}
}

type batchRow struct {
	ID           string
	Name         string
	TotalJobs    int
	PendingJobs  int
	FailedJobs   int
	FailedJobIDs string `db:"failed_job_ids"`
	Options      string
	CancelledAt  *int64
	CreatedAt    int64
	FinishedAt   *int64
}

func unixPtr(p *int64) *time.Time {
	if p == nil {
		return nil
	}
	t := time.Unix(*p, 0)
	return &t
}

func timePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Unix()
}

func (r batchRow) info() *BatchInfo {
	b := &BatchInfo{ID: r.ID, Name: r.Name, TotalJobs: r.TotalJobs, PendingJobs: r.PendingJobs, FailedJobs: r.FailedJobs,
		CreatedAt: time.Unix(r.CreatedAt, 0), CancelledAt: unixPtr(r.CancelledAt), FinishedAt: unixPtr(r.FinishedAt)}
	if r.FailedJobIDs != "" {
		b.FailedJobIDs = strings.Split(r.FailedJobIDs, ",")
	}
	_ = json.Unmarshal([]byte(r.Options), &b.Options)
	return b
}

func (s *DatabaseBatchStore) row(b *BatchInfo) database.Map {
	opts, _ := json.Marshal(b.Options)
	return database.Map{
		"name": b.Name, "total_jobs": b.TotalJobs, "pending_jobs": b.PendingJobs, "failed_jobs": b.FailedJobs,
		"failed_job_ids": strings.Join(b.FailedJobIDs, ","), "options": string(opts),
		"cancelled_at": timePtr(b.CancelledAt), "finished_at": timePtr(b.FinishedAt),
	}
}

// Create implements BatchStore.
func (s *DatabaseBatchStore) Create(ctx context.Context, b *BatchInfo) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	row := s.row(b)
	row["id"], row["created_at"] = b.ID, b.CreatedAt.Unix()
	return db.Table(s.table).Insert(ctx, row)
}

// Find implements BatchStore.
func (s *DatabaseBatchStore) Find(ctx context.Context, id string) (*BatchInfo, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	var row batchRow
	err = db.Table(s.table).Where("id", id).Scan(ctx, &row)
	if errors.Is(err, database.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return row.info(), nil
}

// Update implements BatchStore.
func (s *DatabaseBatchStore) Update(ctx context.Context, id string, fn func(b *BatchInfo)) (*BatchInfo, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	var out *BatchInfo
	err = db.Transaction(ctx, func(ctx context.Context) error {
		var row batchRow
		err := db.Table(s.table).Where("id", id).LockForUpdate().Scan(ctx, &row)
		if errors.Is(err, database.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		out = row.info()
		fn(out)
		_, err = db.Table(s.table).Where("id", id).Update(ctx, s.row(out))
		return err
	})
	return out, err
}

// Delete implements BatchStore.
func (s *DatabaseBatchStore) Delete(ctx context.Context, id string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.Table(s.table).Where("id", id).Delete(ctx)
	return err
}
