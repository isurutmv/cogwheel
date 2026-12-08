package schema

import (
	"strings"
	"testing"

	"github.com/isurutmv/cogwheel/database"
)

func compileFor(t *testing.T, driver string, create bool, table string, fn func(*Blueprint)) []string {
	t.Helper()
	g, err := database.GrammarFor(driver)
	if err != nil {
		t.Fatal(err)
	}
	bp := &Blueprint{table: table, create: create}
	fn(bp)
	d := &ddl{g: g, driver: g.Driver(), bp: bp}
	var stmts []string
	if create {
		stmts, err = d.createStatements()
	} else {
		stmts, err = d.alterStatements()
	}
	if err != nil {
		t.Fatalf("%s: %v", driver, err)
	}
	return stmts
}

func posts(t *Blueprint) {
	t.ID()
	t.ForeignID("user_id").Constrained().CascadeOnDelete()
	t.String("title")
	t.String("slug", 100).Unique()
	t.Text("body").Nullable()
	t.Boolean("published").Default(false)
	t.Enum("status", "draft", "live").Default("draft")
	t.Decimal("price", 10, 2).Default(0)
	t.Timestamps()
	t.SoftDeletes()
}

func TestCreatePostgres(t *testing.T) {
	got := compileFor(t, database.Postgres, true, "posts", posts)
	want := []string{
		`create table "posts" ("id" bigserial primary key, "user_id" bigint not null, "title" varchar(255) not null, "slug" varchar(100) not null, "body" text null, "published" boolean not null default false, "status" varchar(255) check ("status" in ('draft', 'live')) not null default 'draft', "price" decimal(10, 2) not null default 0, "created_at" timestamp(0) without time zone not null default CURRENT_TIMESTAMP, "updated_at" timestamp(0) without time zone not null default CURRENT_TIMESTAMP, "deleted_at" timestamp(0) without time zone null, constraint "posts_user_id_foreign" foreign key ("user_id") references "users" ("id") on delete cascade)`,
		`create unique index "posts_slug_unique" on "posts" ("slug")`,
	}
	assertStmts(t, got, want)
}

func TestCreateMySQL(t *testing.T) {
	got := compileFor(t, database.MySQL, true, "posts", posts)
	if !strings.HasPrefix(got[0], "create table `posts` (`id` bigint unsigned not null auto_increment primary key, `user_id` bigint unsigned not null,") {
		t.Errorf("mysql create = %s", got[0])
	}
	for _, frag := range []string{"`published` tinyint(1) not null default 0", "`status` enum('draft', 'live') not null default 'draft'", "engine = InnoDB default character set utf8mb4 collate utf8mb4_unicode_ci"} {
		if !strings.Contains(got[0], frag) {
			t.Errorf("mysql create lacks %q:\n%s", frag, got[0])
		}
	}
}

func TestCreateSQLite(t *testing.T) {
	got := compileFor(t, database.SQLite, true, "posts", posts)
	for _, frag := range []string{`"id" integer primary key autoincrement not null`, `"user_id" integer not null`, `"created_at" datetime not null default CURRENT_TIMESTAMP`, `constraint "posts_user_id_foreign" foreign key ("user_id") references "users" ("id") on delete cascade`} {
		if !strings.Contains(got[0], frag) {
			t.Errorf("sqlite create lacks %q:\n%s", frag, got[0])
		}
	}
}

func TestCompositePrimaryAndMorphs(t *testing.T) {
	got := compileFor(t, database.Postgres, true, "post_tag", func(t *Blueprint) {
		t.ForeignID("post_id")
		t.ForeignID("tag_id")
		t.Primary("post_id", "tag_id")
		t.Morphs("taggable")
	})
	if !strings.Contains(got[0], `primary key ("post_id", "tag_id")`) {
		t.Errorf("create = %s", got[0])
	}
	if got[1] != `create index "post_tag_taggable_type_taggable_id_index" on "post_tag" ("taggable_type", "taggable_id")` {
		t.Errorf("index = %s", got[1])
	}
}

func TestAlter(t *testing.T) {
	alter := func(t *Blueprint) {
		t.String("subtitle").Nullable().After("title")
		t.RenameColumn("body", "content")
		t.DropColumn("legacy", "old")
		t.Index("title")
		t.DropForeign("user_id")
		t.DropIndex("posts_slug_unique")
	}
	assertStmts(t, compileFor(t, database.MySQL, false, "posts", alter), []string{
		"alter table `posts` add `subtitle` varchar(255) null after `title`",
		"alter table `posts` rename column `body` to `content`",
		"alter table `posts` drop column `legacy`, drop column `old`",
		"create index `posts_title_index` on `posts` (`title`)",
		"alter table `posts` drop foreign key `posts_user_id_foreign`",
		"alter table `posts` drop index `posts_slug_unique`",
	})
	assertStmts(t, compileFor(t, database.Postgres, false, "posts", func(t *Blueprint) {
		t.String("title", 500).Nullable().Change()
		t.DropForeign("user_id")
	}), []string{
		`alter table "posts" alter column "title" type varchar(500) using "title"::varchar(500), alter column "title" drop not null, alter column "title" drop default`,
		`alter table "posts" drop constraint "posts_user_id_foreign"`,
	})
}

func TestSQLiteAlterLimits(t *testing.T) {
	got := compileFor(t, database.SQLite, false, "posts", func(t *Blueprint) {
		t.ForeignID("editor_id").Nullable().Constrained("users").NullOnDelete()
		t.DropColumn("a", "b")
	})
	assertStmts(t, got, []string{
		`alter table "posts" add column "editor_id" integer null references "users" ("id") on delete set null`,
		`alter table "posts" drop column "a"`,
		`alter table "posts" drop column "b"`,
	})

	g, _ := database.GrammarFor("sqlite")
	for name, fn := range map[string]func(*Blueprint){
		"change":      func(t *Blueprint) { t.String("x").Change() },
		"foreign":     func(t *Blueprint) { t.Foreign("user_id").On("users") },
		"dropForeign": func(t *Blueprint) { t.DropForeign("user_id") },
	} {
		bp := &Blueprint{table: "posts"}
		fn(bp)
		if _, err := (&ddl{g: g, driver: "sqlite", bp: bp}).alterStatements(); err == nil {
			t.Errorf("%s should fail on sqlite", name)
		}
	}
}

func TestBlueprintErrors(t *testing.T) {
	g, _ := database.GrammarFor("postgres")
	bp := &Blueprint{table: "x", create: true}
	bp.ID()
	bp.Foreign("user_id").OnDelete("explode").On("users")
	if _, err := (&ddl{g: g, driver: "postgres", bp: bp}).createStatements(); err == nil {
		t.Error("invalid action should fail")
	}
	empty := &Blueprint{table: "x", create: true}
	if _, err := (&ddl{g: g, driver: "postgres", bp: empty}).createStatements(); err == nil {
		t.Error("empty table should fail")
	}
}

func assertStmts(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d statements, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("statement %d:\n got: %s\nwant: %s", i, got[i], want[i])
		}
	}
}
