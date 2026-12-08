package integration

import (
	"context"
	"slices"
	"testing"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/schema"
)

// fresh drops every table so each test starts clean.
func fresh(t *testing.T, ctx context.Context, db *database.DB) *schema.Builder {
	t.Helper()
	s := schema.New(ctx, db)
	if err := s.DropAllTables(); err != nil {
		t.Fatalf("drop all: %v", err)
	}
	return s
}

func createBlog(t *testing.T, s *schema.Builder) {
	t.Helper()
	must(t, s.Create("users", func(t *schema.Blueprint) {
		t.ID()
		t.String("name")
		t.String("email").Unique()
		t.Integer("votes").Default(0)
		t.Boolean("active").Default(true)
		t.Timestamps()
	}))
	must(t, s.Create("posts", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("user_id").Constrained().CascadeOnDelete()
		t.String("title")
		t.Text("body").Nullable()
		t.Enum("status", "draft", "live").Default("draft")
		t.Decimal("price", 8, 2).Default(0)
		t.JSON("meta").Nullable()
		t.Timestamps()
		t.SoftDeletes()
	}))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestSchema(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		s := fresh(t, ctx, db)
		createBlog(t, s)

		tables, err := s.Tables()
		must(t, err)
		if !slices.Equal(tables, []string{"posts", "users"}) {
			t.Errorf("tables = %v", tables)
		}
		ok, err := s.HasTable("posts")
		if err != nil || !ok {
			t.Errorf("HasTable(posts) = %v, %v", ok, err)
		}
		ok, _ = s.HasTable("nope")
		if ok {
			t.Error("HasTable(nope) = true")
		}
		cols, err := s.Columns("posts")
		must(t, err)
		if len(cols) != 10 || cols[0] != "id" || cols[9] != "deleted_at" {
			t.Errorf("columns = %v", cols)
		}

		// Enum, unique and foreign key constraints are enforced.
		uid, err := db.Table("users").InsertGetID(ctx, database.Map{"name": "Ann", "email": "ann@example.com"})
		must(t, err)
		if err := db.Table("users").Insert(ctx, database.Map{"name": "Dup", "email": "ann@example.com"}); err == nil {
			t.Error("duplicate email accepted")
		}
		if err := db.Table("posts").Insert(ctx, database.Map{"user_id": 999, "title": "orphan"}); err == nil {
			t.Error("orphan post accepted (foreign key not enforced)")
		}
		if err := db.Table("posts").Insert(ctx, database.Map{"user_id": uid, "title": "x", "status": "weird"}); err == nil {
			t.Error("invalid enum value accepted")
		}
		must(t, db.Table("posts").Insert(ctx, database.Map{"user_id": uid, "title": "Hello"}))
		row, err := db.Table("posts").First(ctx)
		must(t, err)
		if row["status"] != "draft" || row["created_at"] == nil {
			t.Errorf("defaults not applied: %v", row)
		}

		// Alter: add, rename, index, drop.
		must(t, s.Table("posts", func(t *schema.Blueprint) {
			t.String("subtitle").Nullable()
			t.Integer("views").Default(0)
		}))
		must(t, s.Table("posts", func(t *schema.Blueprint) {
			t.RenameColumn("subtitle", "summary")
			t.Index("title")
		}))
		ok, _ = s.HasColumns("posts", "summary", "views")
		if !ok {
			t.Error("added columns missing")
		}
		must(t, s.Table("posts", func(t *schema.Blueprint) {
			t.DropIndex("title")
			t.DropColumn("views")
		}))
		ok, _ = s.HasColumn("posts", "views")
		if ok {
			t.Error("views not dropped")
		}
		if db.Driver() != database.SQLite {
			must(t, s.Table("posts", func(t *schema.Blueprint) {
				t.String("title", 500).Change()
				t.DropForeign("user_id")
			}))
		}

		// Cascading delete through the foreign key (SQLite needs foreign_keys=on).
		if db.Driver() == database.SQLite {
			n, err := db.Table("users").Where("id", uid).Delete(ctx)
			must(t, err)
			left, _ := db.Table("posts").Count(ctx)
			if n != 1 || left != 0 {
				t.Errorf("cascade: deleted %d users, %d posts left", n, left)
			}
		}

		must(t, s.Rename("posts", "articles"))
		ok, _ = s.HasTable("articles")
		if !ok {
			t.Error("rename failed")
		}
		must(t, s.DropAllTables())
		tables, _ = s.Tables()
		if len(tables) != 0 {
			t.Errorf("tables left after DropAllTables: %v", tables)
		}
	})
}

func TestSchemaPretend(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		s := fresh(t, ctx, db).Pretend()
		must(t, s.Create("things", func(t *schema.Blueprint) { t.ID(); t.String("name") }))
		if len(s.Statements()) != 1 {
			t.Errorf("statements = %v", s.Statements())
		}
		ok, _ := s.HasTable("things")
		if ok {
			t.Error("pretend mode created the table")
		}
	})
}
