package integration

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/schema"
	"github.com/isurutmv/cogwheel/queue"
	"github.com/isurutmv/cogwheel/queue/queuetest"
)

// createQueueTables mirrors the migration of cogwheel make:queue-table.
func createQueueTables(t *testing.T, s *schema.Builder) {
	t.Helper()
	must(t, s.Create("jobs", func(t *schema.Blueprint) {
		t.ID()
		t.String("queue").Index()
		t.LongText("payload")
		t.Integer("attempts").Default(0)
		t.BigInteger("reserved_at").Nullable()
		t.BigInteger("available_at")
		t.BigInteger("created_at")
	}))
	must(t, s.Create("job_batches", func(t *schema.Blueprint) {
		t.String("id").Primary()
		t.String("name")
		t.Integer("total_jobs")
		t.Integer("pending_jobs")
		t.Integer("failed_jobs")
		t.LongText("failed_job_ids")
		t.MediumText("options").Nullable()
		t.BigInteger("cancelled_at").Nullable()
		t.BigInteger("created_at")
		t.BigInteger("finished_at").Nullable()
	}))
	must(t, s.Create("failed_jobs", func(t *schema.Blueprint) {
		t.ID()
		t.String("uuid").Unique()
		t.Text("connection")
		t.Text("queue")
		t.LongText("payload")
		t.LongText("exception")
		t.Timestamp("failed_at").UseCurrent()
	}))
}

var queueLog struct {
	sync.Mutex
	ran []string
}

type noteJob struct {
	Text string `json:"text"`
}

func (j *noteJob) Handle(context.Context) error {
	queueLog.Lock()
	queueLog.ran = append(queueLog.ran, j.Text)
	queueLog.Unlock()
	return nil
}

type failJob struct{}

func (failJob) Handle(context.Context) error { return errors.New("always fails") }

func init() { queue.Register(&noteJob{}, failJob{}) }

func TestDatabaseQueue(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		createQueueTables(t, fresh(t, ctx, db))
		conn := func() (*database.DB, error) { return db, nil }

		t.Run("driver", func(t *testing.T) {
			queuetest.Run(t, queue.NewDatabaseDriver(conn, "", queuetest.RetryAfter))
		})

		t.Run("batches and failed jobs", func(t *testing.T) {
			queueLog.Lock()
			queueLog.ran = nil
			queueLog.Unlock()
			m := queue.NewManager(queue.Config{
				Default:     "database",
				Connections: map[string]queue.ConnectionConfig{"database": {Driver: "database"}},
			}, queue.WithDatabase(func(string) (*database.DB, error) { return db, nil }),
				queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

			b, err := m.Batch(&noteJob{Text: "a"}, failJob{}, &noteJob{Text: "b"}).Name("import").AllowFailures().
				Catch(&noteJob{Text: "catch"}).Finally(&noteJob{Text: "finally"}).Dispatch(ctx)
			must(t, err)
			for range 2 { // the callbacks are queued by the last job
				must(t, m.Work(ctx, queue.WorkerOptions{StopWhenEmpty: true, Concurrency: 2, Sleep: 10 * time.Millisecond}))
			}
			queueLog.Lock()
			ran := append([]string(nil), queueLog.ran...)
			queueLog.Unlock()
			if len(ran) != 4 {
				t.Errorf("ran = %v", ran)
			}
			b, err = m.FindBatch(ctx, b.ID)
			must(t, err)
			if b.Name != "import" || b.TotalJobs != 3 || b.PendingJobs != 1 || b.FailedJobs != 1 || b.Cancelled() || len(b.FailedJobIDs) != 1 {
				t.Errorf("batch = %+v", b)
			}
			failed, err := m.Failed().All(ctx)
			must(t, err)
			if len(failed) != 1 || failed[0].Name() != "integration.failJob" || failed[0].Exception != "always fails" ||
				failed[0].Connection != "database" || failed[0].Queue != "default" || failed[0].FailedAt.IsZero() {
				t.Fatalf("failed jobs = %+v", failed)
			}
			must(t, m.Retry(ctx, failed[0].UUID))
			if n, _ := db.Table("jobs").Count(ctx); n != 1 {
				t.Errorf("retry queued %d jobs", n)
			}
			if _, err := m.Failed().Find(ctx, failed[0].UUID); !errors.Is(err, queue.ErrNotFound) {
				t.Errorf("retried job still listed: %v", err)
			}
			must(t, m.Failed().Flush(ctx))
		})
	})
}
