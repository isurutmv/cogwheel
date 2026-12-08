package migrations

import "github.com/isurutmv/cogwheel/database/schema"

// CreateJobsTable creates the tables of the database queue driver: jobs, batches
// and failed jobs.
type CreateJobsTable struct{}

// Up runs the migration.
func (CreateJobsTable) Up(s *schema.Builder) error {
	if err := s.Create("jobs", func(t *schema.Blueprint) {
		t.ID()
		t.String("queue").Index()
		t.LongText("payload")
		t.Integer("attempts").Default(0)
		t.BigInteger("reserved_at").Nullable()
		t.BigInteger("available_at")
		t.BigInteger("created_at")
	}); err != nil {
		return err
	}
	if err := s.Create("job_batches", func(t *schema.Blueprint) {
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
	}); err != nil {
		return err
	}
	return s.Create("failed_jobs", func(t *schema.Blueprint) {
		t.ID()
		t.String("uuid").Unique()
		t.Text("connection")
		t.Text("queue")
		t.LongText("payload")
		t.LongText("exception")
		t.Timestamp("failed_at").UseCurrent()
	})
}

// Down reverses the migration.
func (CreateJobsTable) Down(s *schema.Builder) error {
	for _, table := range []string{"failed_jobs", "job_batches", "jobs"} {
		if err := s.DropIfExists(table); err != nil {
			return err
		}
	}
	return nil
}
