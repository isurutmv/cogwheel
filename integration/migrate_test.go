package integration

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/migrate"
	"github.com/isurutmv/cogwheel/database/schema"
	"github.com/isurutmv/cogwheel/database/seed"
)

type createUsers struct{}

func (createUsers) Up(s *schema.Builder) error {
	return s.Create("users", func(t *schema.Blueprint) {
		t.ID()
		t.String("name")
		t.String("email").Unique()
		t.Integer("votes").Default(0)
		t.Boolean("active").Default(true)
		t.Timestamps()
	})
}
func (createUsers) Down(s *schema.Builder) error { return s.DropIfExists("users") }

type createPosts struct{}

func (createPosts) Up(s *schema.Builder) error {
	return s.Create("posts", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("user_id").Constrained().CascadeOnDelete()
		t.String("title")
		t.Timestamps()
	})
}
func (createPosts) Down(s *schema.Builder) error { return s.DropIfExists("posts") }

type addSlug struct{}

func (addSlug) Up(s *schema.Builder) error {
	if err := s.Table("posts", func(t *schema.Blueprint) { t.String("slug").Nullable() }); err != nil {
		return err
	}
	// Data changes share the migration's transaction through s.Context().
	_, err := s.DB().Table("posts").Update(s.Context(), database.Map{"slug": "x"})
	return err
}
func (addSlug) Down(s *schema.Builder) error {
	return s.Table("posts", func(t *schema.Blueprint) { t.DropColumn("slug") })
}

var testMigrations = []migrate.Entry{
	{Name: "2025_01_02_000000_create_posts_table", Migration: createPosts{}},
	{Name: "2025_01_01_000000_create_users_table", Migration: createUsers{}},
	{Name: "2025_01_03_000000_add_slug_to_posts", Migration: addSlug{}},
}

func TestMigrator(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		s := fresh(t, ctx, db)
		var events []string
		m := migrate.New(db, testMigrations, migrate.OnEvent(func(ev migrate.Event) {
			events = append(events, ev.Direction+":"+ev.Name[18:])
		}))

		ran, err := m.Run(ctx, migrate.RunOptions{})
		must(t, err)
		if len(ran) != 3 || ran[0] != "2025_01_01_000000_create_users_table" {
			t.Fatalf("ran = %v", ran)
		}
		again, _ := m.Run(ctx, migrate.RunOptions{})
		if len(again) != 0 {
			t.Errorf("second run ran %v", again)
		}
		ok, _ := s.HasColumn("posts", "slug")
		if !ok {
			t.Error("slug column missing")
		}

		status, err := m.Status(ctx)
		must(t, err)
		for _, st := range status {
			if !st.Ran || st.Batch != 1 {
				t.Errorf("status %+v", st)
			}
		}

		done, err := m.Rollback(ctx, migrate.RollbackOptions{Steps: 1})
		must(t, err)
		if len(done) != 1 || done[0] != "2025_01_03_000000_add_slug_to_posts" {
			t.Errorf("rollback step = %v", done)
		}
		ok, _ = s.HasColumn("posts", "slug")
		if ok {
			t.Error("slug still present after rollback")
		}

		// Step mode gives each migration its own batch.
		_, err = m.Run(ctx, migrate.RunOptions{Step: true})
		must(t, err)
		status, _ = m.Status(ctx)
		if status[2].Batch != 2 {
			t.Errorf("step batch = %d", status[2].Batch)
		}
		done, _ = m.Rollback(ctx, migrate.RollbackOptions{})
		if len(done) != 1 {
			t.Errorf("rollback last batch = %v", done)
		}

		pending, _ := m.Pending(ctx)
		if len(pending) != 1 {
			t.Errorf("pending = %v", pending)
		}

		// Pretend prints SQL without touching the database.
		var pretendSQL []string
		pm := migrate.New(db, testMigrations, migrate.OnEvent(func(ev migrate.Event) { pretendSQL = append(pretendSQL, ev.SQL...) }))
		_, err = pm.Run(ctx, migrate.RunOptions{Pretend: true})
		must(t, err)
		if len(pretendSQL) == 0 || !strings.Contains(pretendSQL[0], "slug") {
			t.Errorf("pretend sql = %v", pretendSQL)
		}
		ok, _ = s.HasColumn("posts", "slug")
		if ok {
			t.Error("pretend ran the migration")
		}

		done, err = m.Reset(ctx, false)
		must(t, err)
		tables, _ := s.Tables()
		if len(done) != 2 || len(tables) != 1 || tables[0] != "migrations" {
			t.Errorf("reset: done=%v tables=%v", done, tables)
		}

		must(t, s.Create("stray", func(t *schema.Blueprint) { t.ID() }))
		ran, err = m.Fresh(ctx)
		must(t, err)
		ok, _ = s.HasTable("stray")
		if len(ran) != 3 || ok {
			t.Errorf("fresh: ran=%v stray=%v", ran, ok)
		}
		if len(events) == 0 {
			t.Error("no events reported")
		}
	})
}

func TestMigratorValidation(t *testing.T) {
	db := conns(t)["sqlite"]
	m := migrate.New(db, []migrate.Entry{{Name: "a", Migration: createUsers{}}, {Name: "a", Migration: createPosts{}}})
	if _, err := m.Run(context.Background(), migrate.RunOptions{}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("err = %v", err)
	}
}

func TestMigratorLock(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		if db.Driver() == database.SQLite {
			t.Skip("SQLite serializes writers itself")
		}
		fresh(t, ctx, db)
		var wg sync.WaitGroup
		results := make([][]string, 4)
		errs := make([]error, 4)
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i], errs[i] = migrate.New(db, testMigrations).Run(ctx, migrate.RunOptions{})
			}()
		}
		wg.Wait()
		total := 0
		for i := range results {
			must(t, errs[i])
			total += len(results[i])
		}
		if total != 3 {
			t.Errorf("concurrent migrators ran %d migrations in total, want 3", total)
		}
	})
}

type userSeeder struct{}

func (userSeeder) Run(ctx context.Context, db *database.DB) error {
	n, err := db.Table("users").Count(ctx)
	if err != nil {
		return err
	}
	return db.Table("users").Insert(ctx, database.Map{"name": "Seeded", "email": fmt.Sprintf("seed%d@example.com", n)})
}

type DatabaseSeeder struct{}

func (DatabaseSeeder) Run(ctx context.Context, db *database.DB) error {
	return seed.Call(ctx, db, userSeeder{})
}

func TestCommands(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		fresh(t, ctx, db)
		production := false
		run := func(args ...string) (string, int) {
			app := console.NewApplication("test", "1")
			app.Add(migrate.Commands(migrate.CommandOptions{
				DB:         func() (*database.DB, error) { return db, nil },
				Migrations: testMigrations,
				Seeders:    []seed.Seeder{DatabaseSeeder{}, userSeeder{}},
				Production: func() bool { return production },
			})...)
			var out bytes.Buffer
			app.SetIO(strings.NewReader(""), &out, &out)
			code := app.Run(ctx, args)
			return out.String(), code
		}

		out, code := run("migrate", "--seed")
		if code != 0 || !strings.Contains(out, "create_users_table") || !strings.Contains(out, "DONE") || !strings.Contains(out, "userSeeder") {
			t.Fatalf("migrate --seed (%d):\n%s", code, out)
		}
		n, _ := db.Table("users").Count(ctx)
		if n != 1 {
			t.Errorf("seeded users = %d", n)
		}
		out, _ = run("migrate:status")
		if strings.Count(out, "Ran") != 3 {
			t.Errorf("status:\n%s", out)
		}
		out, code = run("db:seed", "userSeeder")
		if code != 0 {
			t.Errorf("db:seed userSeeder (%d):\n%s", code, out)
		}
		out, code = run("db:seed", "Nope")
		if code == 0 || !strings.Contains(out, "not found") {
			t.Errorf("db:seed Nope (%d):\n%s", code, out)
		}
		out, code = run("db:show", "--counts")
		if code != 0 || !strings.Contains(out, "users") {
			t.Errorf("db:show (%d):\n%s", code, out)
		}

		production = true
		out, code = run("migrate:fresh")
		if code == 0 || !strings.Contains(out, "--force") {
			t.Errorf("fresh in production without --force (%d):\n%s", code, out)
		}
		out, code = run("migrate:fresh", "--force", "--seed")
		if code != 0 {
			t.Errorf("fresh --force (%d):\n%s", code, out)
		}
		out, code = run("migrate:rollback", "--force")
		if code != 0 || !strings.Contains(out, "add_slug") {
			t.Errorf("rollback (%d):\n%s", code, out)
		}
		out, code = run("migrate", "--pretend", "--force")
		if code != 0 || !strings.Contains(out, "⇂") {
			t.Errorf("pretend (%d):\n%s", code, out)
		}
		out, code = run("db:wipe", "--force")
		if code != 0 {
			t.Errorf("wipe (%d):\n%s", code, out)
		}
	})
}
