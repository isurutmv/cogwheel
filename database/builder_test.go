package database

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var (
	pg  = &DB{name: "pg", g: postgresGrammar}
	my  = &DB{name: "my", g: mysqlGrammar}
	lit = &DB{name: "lite", g: sqliteGrammar}
)

func sqlOf(t *testing.T, b *Builder) (string, []any) {
	t.Helper()
	q, args, err := b.ToSQL()
	if err != nil {
		t.Fatalf("ToSQL: %v", err)
	}
	return q, args
}

func expect(t *testing.T, gotSQL string, gotArgs []any, wantSQL string, wantArgs ...any) {
	t.Helper()
	if gotSQL != wantSQL {
		t.Errorf("sql:\n got: %s\nwant: %s", gotSQL, wantSQL)
	}
	if len(wantArgs) == 0 && len(gotArgs) == 0 {
		return
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Errorf("args: got %#v, want %#v", gotArgs, wantArgs)
	}
}

func TestQuote(t *testing.T) {
	cases := map[string]string{
		"users":                 `"users"`,
		"users.id":              `"users"."id"`,
		"users.*":               `"users".*`,
		"*":                     `*`,
		"users.name as author":  `"users"."name" AS "author"`,
		"users AS u":            `"users" AS "u"`,
		`we"ird`:                `"we""ird"`,
		"x; drop table users--": `"x; drop table users--"`,
	}
	for in, want := range cases {
		if got := pg.g.Quote(in); got != want {
			t.Errorf("Quote(%q) = %s, want %s", in, got, want)
		}
	}
	if got := my.g.Quote("a`b.c"); got != "`a``b`.`c`" {
		t.Errorf("mysql quote = %s", got)
	}
}

func TestRebind(t *testing.T) {
	cases := []struct{ in, want string }{
		{"a = ? and b = ?", "a = $1 and b = $2"},
		{"a = '?' and b = ?", "a = '?' and b = $1"},
		{`"we?ird" = ?`, `"we?ird" = $1`},
		{"a = 'it''s ?' or b = ?", "a = 'it''s ?' or b = $1"},
		{"data ?? 'key' and x = ?", "data ? 'key' and x = $1"},
		{"x = ? -- why?\nand y = ?", "x = $1 -- why?\nand y = $2"},
		{"x = ? /* ? */ and y = ?", "x = $1 /* ? */ and y = $2"},
	}
	for _, c := range cases {
		if got := postgresGrammar.Rebind(c.in); got != c.want {
			t.Errorf("Rebind(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := mysqlGrammar.Rebind("a = ? and b ?? c"); got != "a = ? and b ? c" {
		t.Errorf("mysql rebind = %q", got)
	}
}

func TestSelect(t *testing.T) {
	q, args := sqlOf(t, pg.Table("users").
		Select("id", "name as n").
		Where("active", true).
		Where("votes", ">", 100).
		OrWhere("name", "ilike", "%jo%").
		OrderByDesc("created_at").
		Limit(10).Offset(20))
	expect(t, q, args,
		`SELECT "id", "name" AS "n" FROM "users" WHERE "active" = $1 AND "votes" > $2 OR "name" ILIKE $3 ORDER BY "created_at" DESC LIMIT 10 OFFSET 20`,
		true, 100, "%jo%")

	q, args = sqlOf(t, my.Table("users").Where("name", "ilike", "%jo%").Offset(5))
	expect(t, q, args, "SELECT * FROM `users` WHERE `name` LIKE ? LIMIT 18446744073709551615 OFFSET 5", "%jo%")

	q, _ = sqlOf(t, lit.Table("users").Offset(5))
	expect(t, q, nil, `SELECT * FROM "users" LIMIT -1 OFFSET 5`)
}

func TestWhereForms(t *testing.T) {
	q, args := sqlOf(t, pg.Table("posts").
		Where("deleted_at", nil).
		Where("author_id", "!=", nil).
		Where(Map{"b": 2, "a": 1}).
		Where(func(q *Builder) { q.Where("x", 1).OrWhere("y", 2) }).
		WhereIn("id", []int64{1, 2, 3}).
		WhereNotIn("status", []string{}).
		WhereIn("tag", []string{}).
		WhereBetween("score", 1, 5).
		WhereColumn("updated_at", ">", "created_at").
		WhereRaw("lower(title) = ?", "hi").
		Where(Raw("length(body)"), ">", 3))
	expect(t, q, args,
		`SELECT * FROM "posts" WHERE "deleted_at" IS NULL AND "author_id" IS NOT NULL AND ("a" = $1 AND "b" = $2) AND ("x" = $3 OR "y" = $4) AND "id" IN ($5, $6, $7) AND 1 = 1 AND 0 = 1 AND "score" BETWEEN $8 AND $9 AND "updated_at" > "created_at" AND (lower(title) = $10) AND length(body) > $11`,
		1, 2, 1, 2, int64(1), int64(2), int64(3), 1, 5, "hi", 3)
}

func TestConditions(t *testing.T) {
	q, args := sqlOf(t, pg.Table("posts").Where(
		Eq("published", true),
		Or(IsNull("archived_at"), Cmp("archived_at", ">", "2020-01-01")),
		Not(In("id", 1, []int{2, 3})),
	))
	expect(t, q, args,
		`SELECT * FROM "posts" WHERE "published" = $1 AND ("archived_at" IS NULL OR "archived_at" > $2) AND "id" NOT IN ($3, $4, $5)`,
		true, "2020-01-01", 1, 2, 3)

	q, args = sqlOf(t, pg.Table("users").WhereNot("status", "banned"))
	expect(t, q, args, `SELECT * FROM "users" WHERE NOT ("status" = $1)`, "banned")
}

func TestSubqueries(t *testing.T) {
	sub := From("posts").Select("user_id").Where("published", true)
	q, args := sqlOf(t, pg.Table("users").WhereIn("id", sub).Where("role", "admin"))
	expect(t, q, args,
		`SELECT * FROM "users" WHERE "id" IN (SELECT "user_id" FROM "posts" WHERE "published" = $1) AND "role" = $2`,
		true, "admin")

	exists := From("orders").WhereColumn("orders.user_id", "=", "users.id").Where("total", ">", 10)
	q, args = sqlOf(t, my.Table("users").WhereExists(exists))
	expect(t, q, args,
		"SELECT * FROM `users` WHERE EXISTS (SELECT * FROM `orders` WHERE `orders`.`user_id` = `users`.`id` AND `total` > ?)", 10)
}

func TestJoinsGroups(t *testing.T) {
	q, args := sqlOf(t, pg.Table("users").
		Select("users.name", Raw("count(*) as total")).
		Join("posts", "posts.user_id", "=", "users.id").
		LeftJoinOn("comments", func(j *JoinClause) {
			j.On("comments.post_id", "=", "posts.id").Where("comments.approved", "=", true)
		}).
		GroupBy("users.name").
		Having("total", ">", 5).
		OrderBy("users.name"))
	expect(t, q, args,
		`SELECT "users"."name", count(*) as total FROM "users" INNER JOIN "posts" ON "posts"."user_id" = "users"."id" LEFT JOIN "comments" ON "comments"."post_id" = "posts"."id" AND "comments"."approved" = $1 GROUP BY "users"."name" HAVING "total" > $2 ORDER BY "users"."name" ASC`,
		true, 5)
}

func TestLocksAndRandom(t *testing.T) {
	q, _ := sqlOf(t, pg.Table("a").LockForUpdate())
	expect(t, q, nil, `SELECT * FROM "a" FOR UPDATE`)
	q, _ = sqlOf(t, my.Table("a").SharedLock().InRandomOrder())
	expect(t, q, nil, "SELECT * FROM `a` ORDER BY RAND() LOCK IN SHARE MODE")
	q, _ = sqlOf(t, lit.Table("a").LockForUpdate().InRandomOrder())
	expect(t, q, nil, `SELECT * FROM "a" ORDER BY RANDOM()`)
	q, _ = sqlOf(t, pg.Table("jobs").OrderBy("id").Limit(1).SkipLocked())
	expect(t, q, nil, `SELECT * FROM "jobs" ORDER BY "id" ASC LIMIT 1 FOR UPDATE SKIP LOCKED`)
	q, _ = sqlOf(t, lit.Table("jobs").SkipLocked())
	expect(t, q, nil, `SELECT * FROM "jobs"`)
}

func TestAggregates(t *testing.T) {
	q, args, _ := pg.Table("users").Where("active", true).OrderBy("id").compileAggregate("COUNT", "*")
	expect(t, q, args, `SELECT COUNT(*) AS aggregate FROM "users" WHERE "active" = $1`, true)

	q, _, _ = pg.Table("users").Distinct().compileAggregate("COUNT", "email")
	expect(t, q, nil, `SELECT COUNT(DISTINCT "email") AS aggregate FROM "users"`)

	q, _, _ = pg.Table("posts").Select("user_id").GroupBy("user_id").compileAggregate("COUNT", "*")
	expect(t, q, nil, `SELECT COUNT(*) AS aggregate FROM (SELECT "user_id" FROM "posts" GROUP BY "user_id") AS cogwheel_aggregate`)

	q, args, _ = pg.Table("users").Where("id", 1).compileExists()
	expect(t, q, args, `SELECT EXISTS(SELECT * FROM "users" WHERE "id" = $1) AS "exists"`, 1)
}

func TestInserts(t *testing.T) {
	cols, rows, err := rowsToColumns([]Map{{"name": "a", "age": 1}, {"age": 2, "name": "b"}})
	if err != nil {
		t.Fatal(err)
	}
	q, args, _ := pg.Table("users").compileInsert(cols, rows, insertPlain, nil, nil, "id")
	expect(t, q, args, `INSERT INTO "users" ("age", "name") VALUES ($1, $2), ($3, $4) RETURNING "id"`, 1, "a", 2, "b")

	q, _, _ = my.Table("users").compileInsert(cols, rows, insertIgnore, nil, nil, "")
	expect(t, q, nil, "INSERT IGNORE INTO `users` (`age`, `name`) VALUES (?, ?), (?, ?)")
	q, _, _ = lit.Table("users").compileInsert(cols, rows, insertIgnore, nil, nil, "")
	expect(t, q, nil, `INSERT OR IGNORE INTO "users" ("age", "name") VALUES (?, ?), (?, ?)`)
	q, _, _ = pg.Table("users").compileInsert(cols, rows, insertIgnore, nil, nil, "")
	expect(t, q, nil, `INSERT INTO "users" ("age", "name") VALUES ($1, $2), ($3, $4) ON CONFLICT DO NOTHING`)

	q, _, _ = pg.Table("users").compileInsert(cols, rows, insertUpsert, []string{"name"}, []string{"age"}, "")
	expect(t, q, nil, `INSERT INTO "users" ("age", "name") VALUES ($1, $2), ($3, $4) ON CONFLICT ("name") DO UPDATE SET "age" = "excluded"."age"`)
	q, _, _ = my.Table("users").compileInsert(cols, rows, insertUpsert, []string{"name"}, []string{"age"}, "")
	expect(t, q, nil, "INSERT INTO `users` (`age`, `name`) VALUES (?, ?), (?, ?) ON DUPLICATE KEY UPDATE `age` = VALUES(`age`)")

	q, _, _ = pg.Table("t").compileInsert(nil, nil, insertPlain, nil, nil, "")
	expect(t, q, nil, `INSERT INTO "t" DEFAULT VALUES`)
	q, _, _ = my.Table("t").compileInsert(nil, nil, insertPlain, nil, nil, "")
	expect(t, q, nil, "INSERT INTO `t` () VALUES ()")

	if _, _, err := rowsToColumns([]Map{{"a": 1}, {"b": 2}}); err == nil {
		t.Error("mismatched rows should fail")
	}
}

func TestUpdateDelete(t *testing.T) {
	q, args, _ := pg.Table("posts").Where("id", 7).compileUpdate([]Assignment{
		Set("title", "x"), Set("views", Raw(`"views" + ?`, 1)),
	})
	expect(t, q, args, `UPDATE "posts" SET "title" = $1, "views" = "views" + $2 WHERE "id" = $3`, "x", 1, 7)

	q, args, _ = my.Table("posts").Where("draft", true).OrderBy("id").Limit(10).compileDelete()
	expect(t, q, args, "DELETE FROM `posts` WHERE `draft` = ? ORDER BY `id` ASC LIMIT 10", true)

	if _, _, err := pg.Table("posts").Limit(1).compileDelete(); err == nil {
		t.Error("delete with limit on postgres must fail rather than delete every row")
	}
	if _, _, err := lit.Table("posts").Join("x", "a", "=", "b").compileUpdate([]Assignment{Set("a", 1)}); err == nil {
		t.Error("update with join must fail")
	}
}

func TestBuilderErrors(t *testing.T) {
	_, _, err := pg.Table("users").Where("id", "= 1; drop table users; --", 1).ToSQL()
	if err == nil || !strings.Contains(err.Error(), "invalid operator") {
		t.Errorf("err = %v", err)
	}
	if err := pg.Table("users").Where("name").Err(); err == nil {
		t.Error("Where with only a column should fail")
	}
	if err := pg.Table("users").OrderBy("name", "sideways").Err(); err == nil {
		t.Error("bad direction should fail")
	}
	_, err = From("users").Get(context.Background())
	if err == nil {
		t.Error("unbound builder should fail to run")
	}
}

func TestClone(t *testing.T) {
	base := pg.Table("users").Where("active", true)
	a := base.Clone().Where("role", "admin")
	q, _ := sqlOf(t, base)
	expect(t, q, nil, `SELECT * FROM "users" WHERE "active" = $1`)
	q, _ = sqlOf(t, a)
	expect(t, q, nil, `SELECT * FROM "users" WHERE "active" = $1 AND "role" = $2`)
}

func TestErrNotFound(t *testing.T) {
	if !errors.Is(ErrNotFound, ErrNotFound) {
		t.Fatal("ErrNotFound should match itself")
	}
	var sc interface{ StatusCode() int }
	if !errors.As(ErrNotFound, &sc) || sc.StatusCode() != 404 {
		t.Error("ErrNotFound should carry status 404")
	}
}

func TestPage(t *testing.T) {
	p := NewPage([]int{4, 5, 6}, 10, 2, 3)
	if p.LastPage != 4 || p.From() != 4 || p.To() != 6 || !p.HasMore() {
		t.Errorf("page = %+v from=%d to=%d", p, p.From(), p.To())
	}
	b, _ := p.MarshalJSON()
	want := `{"data":[4,5,6],"meta":{"current_page":2,"per_page":3,"total":10,"last_page":4,"from":4,"to":6}}`
	if string(b) != want {
		t.Errorf("json = %s", b)
	}
	empty := NewPage[int](nil, 0, 1, 15)
	b, _ = empty.MarshalJSON()
	if !strings.HasPrefix(string(b), `{"data":[]`) {
		t.Errorf("empty json = %s", b)
	}
}

func TestDSN(t *testing.T) {
	c := Connection{Host: "db", Port: 5433, Database: "app", Username: "u", Password: "p@ss word", Options: map[string]string{"sslmode": "disable"}}
	got, _ := c.dsn(Postgres, "", "")
	if got != "postgres://u:p%40ss%20word@db:5433/app?sslmode=disable" {
		t.Errorf("postgres dsn = %s", got)
	}
	got, _ = c.dsn(MySQL, "replica", "")
	if !strings.HasPrefix(got, "u:p@ss word@tcp(replica:5433)/app?") || !strings.Contains(got, "parseTime=true") {
		t.Errorf("mysql dsn = %s", got)
	}
	got, _ = Connection{Database: "db/app.sqlite"}.dsn(SQLite, "", "/srv/app")
	if !strings.HasPrefix(got, filepath.Join("/srv/app", "db/app.sqlite")+"?") || !strings.Contains(got, "foreign_keys") {
		t.Errorf("sqlite dsn = %s", got)
	}
	got, _ = Connection{URL: "custom"}.dsn(SQLite, "", "")
	if got != "custom" {
		t.Errorf("url dsn = %s", got)
	}
}
