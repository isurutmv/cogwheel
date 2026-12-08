package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/database"
)

func seedUsers(t *testing.T, ctx context.Context, db *database.DB) {
	t.Helper()
	rows := []database.Map{}
	for i, name := range []string{"Ann", "Bob", "Cid", "Dee", "Eve"} {
		rows = append(rows, database.Map{"name": name, "email": name + "@example.com", "votes": (i + 1) * 10, "active": i%2 == 0})
	}
	must(t, db.Table("users").Insert(ctx, rows...))
}

func TestQueryBuilder(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		s := fresh(t, ctx, db)
		createBlog(t, s)
		seedUsers(t, ctx, db)
		users := func() *database.Builder { return db.Table("users") }

		n, err := users().Where("active", true).Count(ctx)
		if err != nil || n != 3 {
			t.Errorf("count active = %d, %v", n, err)
		}
		rows, err := users().Where("votes", ">=", 30).OrderByDesc("votes").Get(ctx)
		must(t, err)
		if len(rows) != 3 || rows[0]["name"] != "Eve" {
			t.Errorf("rows = %v", rows)
		}
		names, _ := users().WhereIn("name", []string{"Ann", "Eve", "Zed"}).OrderBy("name").Pluck(ctx, "name")
		if len(names) != 2 || names[0] != "Ann" {
			t.Errorf("pluck = %v", names)
		}
		grouped, err := users().Where(func(q *database.Builder) {
			q.Where("name", "Ann").OrWhere("name", "Bob")
		}).Where("active", true).Get(ctx)
		must(t, err)
		if len(grouped) != 1 {
			t.Errorf("grouped = %v", grouped)
		}
		like, _ := users().Where("email", "ilike", "%EVE%").Count(ctx)
		if like != 1 {
			t.Errorf("ilike count = %d", like)
		}

		sum, _ := users().Sum(ctx, "votes")
		avg, _ := users().Avg(ctx, "votes")
		maxV, _ := users().Max(ctx, "votes")
		if sum != 150 || avg != 30 || toInt(maxV) != 50 {
			t.Errorf("sum=%v avg=%v max=%v", sum, avg, maxV)
		}
		ok, _ := users().Where("name", "Ann").Exists(ctx)
		if !ok {
			t.Error("exists = false")
		}
		if _, err := users().Where("name", "Nobody").First(ctx); !errors.Is(err, database.ErrNotFound) {
			t.Errorf("first missing = %v", err)
		}

		var list []struct {
			ID    int64
			Name  string
			Votes int
		}
		must(t, users().OrderBy("id").Scan(ctx, &list))
		if len(list) != 5 || list[4].Votes != 50 {
			t.Errorf("scan = %+v", list)
		}

		// Joins and aggregates over groups.
		ann, _ := users().Where("name", "Ann").Value(ctx, "id")
		for i := 0; i < 3; i++ {
			must(t, db.Table("posts").Insert(ctx, database.Map{"user_id": ann, "title": "post"}))
		}
		counts, err := users().
			Select("users.name", database.Raw("count(posts.id) as total")).
			LeftJoin("posts", "posts.user_id", "=", "users.id").
			GroupBy("users.name").
			Having(database.Raw("count(posts.id)"), ">", 0).
			Get(ctx)
		must(t, err)
		if len(counts) != 1 || toInt(counts[0]["total"]) != 3 {
			t.Errorf("join counts = %v", counts)
		}
		withPosts, _ := users().WhereIn("id", database.From("posts").Select("user_id")).Count(ctx)
		if withPosts != 1 {
			t.Errorf("subquery count = %d", withPosts)
		}

		// Writes.
		changed, err := users().Where("active", false).Update(ctx, database.Map{"votes": 0})
		if err != nil || changed != 2 {
			t.Errorf("update = %d, %v", changed, err)
		}
		_, err = users().Where("name", "Ann").Increment(ctx, "votes", 5)
		must(t, err)
		v, _ := users().Where("name", "Ann").Value(ctx, "votes")
		if toInt(v) != 15 {
			t.Errorf("after increment votes = %v", v)
		}
		ins, err := users().InsertOrIgnore(ctx, database.Map{"name": "Ann2", "email": "Ann@example.com", "votes": 1, "active": true})
		if err != nil || ins != 0 {
			t.Errorf("insert or ignore = %d, %v", ins, err)
		}
		_, err = users().Upsert(ctx, []database.Map{
			{"name": "Ann Updated", "email": "Ann@example.com", "votes": 99, "active": true},
			{"name": "Fay", "email": "Fay@example.com", "votes": 1, "active": true},
		}, []string{"email"}, "name", "votes")
		must(t, err)
		v, _ = users().Where("email", "Ann@example.com").Value(ctx, "name")
		total, _ := users().Count(ctx)
		if v != "Ann Updated" || total != 6 {
			t.Errorf("upsert: name=%v total=%d", v, total)
		}

		// Pagination, chunking, cursors.
		page, err := users().OrderBy("id").Paginate(ctx, 2, 4)
		must(t, err)
		if page.Total != 6 || len(page.Items) != 2 || page.LastPage != 2 {
			t.Errorf("page = %+v", page)
		}
		var seen int
		must(t, users().OrderBy("id").Chunk(ctx, 4, func(rows []database.Map) error {
			seen += len(rows)
			return nil
		}))
		var byID int
		must(t, users().ChunkByID(ctx, 2, "id", func(rows []database.Map) error {
			byID += len(rows)
			return nil
		}))
		var streamed int
		for _, err := range users().OrderBy("id").Cursor(ctx) {
			must(t, err)
			streamed++
		}
		if seen != 6 || byID != 6 || streamed != 6 {
			t.Errorf("chunk=%d chunkByID=%d cursor=%d", seen, byID, streamed)
		}

		deleted, err := users().Where("votes", 0).Delete(ctx)
		if err != nil || deleted != 2 {
			t.Errorf("delete = %d, %v", deleted, err)
		}
		must(t, db.Table("posts").Truncate(ctx))
	})
}

func TestTransactions(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		s := fresh(t, ctx, db)
		createBlog(t, s)
		users := func() *database.Builder { return db.Table("users") }
		boom := errors.New("boom")

		err := db.Transaction(ctx, func(ctx context.Context) error {
			must(t, users().Insert(ctx, database.Map{"name": "A", "email": "a@x"}))
			if !db.InTransaction(ctx) {
				t.Error("InTransaction = false")
			}
			// A nested transaction is a savepoint: its rollback keeps the outer work.
			err := db.Transaction(ctx, func(ctx context.Context) error {
				must(t, users().Insert(ctx, database.Map{"name": "B", "email": "b@x"}))
				return boom
			})
			if !errors.Is(err, boom) {
				t.Errorf("nested err = %v", err)
			}
			return nil
		})
		must(t, err)
		n, _ := users().Count(ctx)
		if n != 1 {
			t.Errorf("after savepoint rollback: %d users, want 1", n)
		}

		err = db.Transaction(ctx, func(ctx context.Context) error {
			must(t, users().Insert(ctx, database.Map{"name": "C", "email": "c@x"}))
			return boom
		})
		if !errors.Is(err, boom) {
			t.Errorf("err = %v", err)
		}
		n, _ = users().Count(ctx)
		if n != 1 {
			t.Errorf("after rollback: %d users, want 1", n)
		}

		func() {
			defer func() { recover() }()
			_ = db.Transaction(ctx, func(ctx context.Context) error {
				must(t, users().Insert(ctx, database.Map{"name": "D", "email": "d@x"}))
				panic("oops")
			})
		}()
		n, _ = users().Count(ctx)
		if n != 1 {
			t.Errorf("after panic: %d users, want 1", n)
		}

		tx, err := db.Begin(ctx)
		must(t, err)
		must(t, users().Insert(tx.Context(), database.Map{"name": "E", "email": "e@x", "created_at": time.Now().UTC()}))
		must(t, tx.Commit())
		n, _ = users().Count(ctx)
		if n != 2 {
			t.Errorf("after commit: %d users, want 2", n)
		}
	})
}

func toInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	case string:
		var n int64
		for _, r := range x {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int64(r-'0')
		}
		return n
	}
	return -1
}
