package integration

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/schema"
	"github.com/isurutmv/cogwheel/integration/models"
	"github.com/isurutmv/cogwheel/orm"
)

// benchDB returns a SQLite database with 100 users.
func benchDB(b *testing.B) *database.DB {
	b.Helper()
	db, err := database.Open(database.Connection{Driver: "sqlite", Database: filepath.Join(b.TempDir(), "bench.sqlite")})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { db.Close() })
	ctx := context.Background()
	s := schema.New(ctx, db)
	err = s.Create("users", func(t *schema.Blueprint) {
		t.ID()
		t.String("name")
		t.String("email")
		t.Boolean("active").Default(true)
		t.Integer("votes").Default(0)
		t.String("password").Default("")
		t.Timestamps()
	})
	if err != nil {
		b.Fatal(err)
	}
	rows := make([]database.Map, 100)
	for i := range rows {
		rows[i] = database.Map{"name": fmt.Sprint("user", i), "email": fmt.Sprint("u", i, "@x"), "votes": i}
	}
	if err := db.Table("users").Insert(ctx, rows...); err != nil {
		b.Fatal(err)
	}
	orm.UseDB(db)
	return db
}

// BenchmarkSelect100Raw is the hand-written database/sql baseline.
func BenchmarkSelect100Raw(b *testing.B) {
	db := benchDB(b)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		rows, err := db.SQL().QueryContext(ctx, `SELECT id, created_at, updated_at, name, email, active, votes, password FROM users WHERE active = ? ORDER BY id`, true)
		if err != nil {
			b.Fatal(err)
		}
		var out []*models.User
		for rows.Next() {
			u := new(models.User)
			var created, updated time.Time
			if err := rows.Scan(&u.ID, &created, &updated, &u.Name, &u.Email, &u.Active, &u.Votes, &u.Password); err != nil {
				b.Fatal(err)
			}
			u.CreatedAt, u.UpdatedAt = created, updated
			out = append(out, u)
		}
		rows.Close()
		if len(out) != 100 {
			b.Fatal(len(out))
		}
	}
}

// BenchmarkSelect100ORM loads the same rows through a typed ORM query.
func BenchmarkSelect100ORM(b *testing.B) {
	benchDB(b)
	ctx := context.Background()
	users := models.Users
	b.ReportAllocs()
	for b.Loop() {
		out, err := users.Where(users.Active.IsTrue()).OrderBy(users.ID.Asc()).Get(ctx)
		if err != nil || len(out) != 100 {
			b.Fatal(err, len(out))
		}
	}
}

// BenchmarkSelect100Builder loads the rows as maps through the query builder.
func BenchmarkSelect100Builder(b *testing.B) {
	db := benchDB(b)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		out, err := db.Table("users").Where("active", true).OrderBy("id").Get(ctx)
		if err != nil || len(out) != 100 {
			b.Fatal(err, len(out))
		}
	}
}

// BenchmarkFindORM fetches one row by primary key.
func BenchmarkFindORM(b *testing.B) {
	benchDB(b)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := models.Users.Find(ctx, 50); err != nil {
			b.Fatal(err)
		}
	}
}
