# Migrations, seeders and factories

## Migrations

A migration is a Go type with `Up` and `Down`. It is compiled into your binary,
so a deploy carries its own schema changes.

```bash
cogwheel make:migration create_posts_table
cogwheel make:migration add_slug_to_posts_table
cogwheel make:model Post -m                    # a model and its migration
```

```go
// database/migrations/2025_01_15_093000_create_posts_table.go
type CreatePostsTable struct{}

func (CreatePostsTable) Up(s *schema.Builder) error {
	return s.Create("posts", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("user_id").Constrained().CascadeOnDelete()
		t.String("title")
		t.String("slug").Unique()
		t.Text("body")
		t.Boolean("published").Default(false)
		t.Timestamps()
		t.SoftDeletes()
	})
}

func (CreatePostsTable) Down(s *schema.Builder) error {
	return s.DropIfExists("posts")
}
```

The generator registers each migration in `database/migrations/migrations.go`:

```go
func All() []migrate.Entry {
	return []migrate.Entry{
		{Name: "0001_01_01_000000_create_users_table", Migration: CreateUsersTable{}},
		{Name: "2025_01_15_093000_create_posts_table", Migration: CreatePostsTable{}},
		// cogwheel:migrations
	}
}
```

Migrations run in name order. The migrator records what ran in a `migrations`
table, runs each migration in a transaction on PostgreSQL and SQLite (MySQL can't
roll back DDL), and holds a database lock while it works, so two servers
deploying at once don't run the same migration twice.

A migration that must run outside a transaction, such as PostgreSQL's
`CREATE INDEX CONCURRENTLY`, implements `Transactional() bool` and returns false.

### Commands

| Command | Does |
|---|---|
| `cogwheel migrate` | Run pending migrations (`--step` gives each its own batch, `--seed` seeds afterwards, `--pretend` prints the SQL) |
| `cogwheel migrate:rollback` | Undo the last batch (`--step=3` undoes three migrations, `--batch=2` a specific batch) |
| `cogwheel migrate:reset` | Undo every migration |
| `cogwheel migrate:refresh` | Undo every migration, then run them all (`--seed`) |
| `cogwheel migrate:fresh` | Drop **all** tables, then run every migration (`--seed`) |
| `cogwheel migrate:status` | Show which migrations ran, and in which batch |
| `cogwheel db:seed [Name]` | Run `DatabaseSeeder` or the named seeder |
| `cogwheel db:wipe` | Drop all tables |
| `cogwheel db:show` | Show the driver, version and tables (`--counts` adds row counts) |

In production (`APP_ENV=production`) the commands that change data ask for
confirmation, and refuse when there is no terminal, unless you pass `--force`.

```text
$ cogwheel migrate
  INFO Running migrations.

  0001_01_01_000000_create_users_table ................................ 9ms DONE
  2025_01_15_093000_create_posts_table ................................ 6ms DONE
```

### Data changes in migrations

Use `s.Context()` for queries in a migration, so they share its transaction (and
are printed, not run, with `--pretend`):

```go
func (BackfillSlugs) Up(s *schema.Builder) error {
	_, err := s.DB().Table("posts").Where("slug", nil).
		Update(s.Context(), database.Map{"slug": database.Raw("lower(title)")})
	return err
}
```

`s.Exec(sql, args...)` runs raw statements.

## The schema builder

### Tables

```go
s.Create("posts", func(t *schema.Blueprint) { ... })
s.Table("posts", func(t *schema.Blueprint) { ... })  // change an existing table
s.Rename("posts", "articles")
s.Drop("posts")
s.DropIfExists("posts")
s.HasTable("posts")                 // (bool, error)
s.HasColumn("posts", "slug")
s.HasColumns("posts", "slug", "title")
s.Tables()                          // every table name
s.Columns("posts")                  // column names in order
s.DropAllTables()
s.WithoutForeignKeyConstraints(func(s *schema.Builder) error { ... })
```

### Column types

| Method | PostgreSQL / MySQL / SQLite |
|---|---|
| `ID()`, `BigIncrements(name)` | auto-incrementing big integer primary key |
| `Increments(name)`, `SmallIncrements(name)` | smaller auto-incrementing keys |
| `String(name, length...)` | `varchar(255)` by default |
| `Char(name, length...)` | `char` |
| `Text`, `MediumText`, `LongText` | text types |
| `Integer`, `TinyInteger`, `SmallInteger`, `BigInteger` | integers |
| `UnsignedInteger`, `UnsignedBigInteger` | unsigned on MySQL, signed elsewhere |
| `Float`, `Double`, `Decimal(name, precision, scale)` | numbers (`Decimal` defaults to 8, 2) |
| `Boolean` | `boolean` / `tinyint(1)` / `tinyint(1)` |
| `Date`, `DateTime`, `Time`, `Timestamp` | dates and times (second precision, UTC) |
| `Timestamps()` | `created_at` and `updated_at`, NOT NULL, default the current time |
| `NullableTimestamps()` | the same, nullable |
| `SoftDeletes(name...)` | nullable `deleted_at` |
| `JSON`, `JSONB` | `json`/`jsonb` on PostgreSQL, `json` on MySQL, `text` on SQLite |
| `Binary` | `bytea` / `blob` |
| `UUID`, `ULID` | `uuid` / `char(36)` / `varchar`; `char(26)` for ULIDs |
| `Enum(name, values...)` | `enum` on MySQL, a CHECK constraint elsewhere |
| `ForeignID(name)`, `ForeignUUID(name)` | key columns for foreign keys |
| `Morphs(name)`, `NullableMorphs(name)` | `{name}_type` and `{name}_id` with an index |
| `RememberToken()` | nullable `remember_token varchar(100)` |

### Column modifiers

```go
t.String("nickname").Nullable()
t.Integer("votes").Default(0).Unsigned()
t.String("email").Unique()
t.String("title").Index()
t.UUID("id").Primary()
t.Timestamp("seen_at").UseCurrent()             // default CURRENT_TIMESTAMP
t.String("subtitle").After("title")             // MySQL only
t.String("name").Comment("Display name")       // MySQL and PostgreSQL
t.String("title", 500).Change()                 // modify an existing column (not SQLite)
t.Text("note").Default(database.Raw("''"))       // raw default expression
```

### Indexes and foreign keys

```go
t.Index("user_id", "created_at")
t.Unique("email").Name("users_email_address_unique")
t.Primary("post_id", "tag_id")

t.ForeignID("user_id").Constrained()            // references users(id)
t.ForeignID("author_id").Constrained("users").NullOnDelete()
t.Foreign("team_id").References("id").On("teams").CascadeOnDelete().CascadeOnUpdate()

t.DropIndex("title")                            // by columns or by full name
t.DropUnique("users_email_unique")
t.DropForeign("user_id")
t.DropPrimary()
t.DropColumn("legacy", "old")
t.RenameColumn("body", "content")
t.DropTimestamps()
t.DropSoftDeletes()
t.DropConstrainedForeignID("user_id")
```

Indexes and constraints get conventional names: `{table}_{columns}_{index|unique|foreign}`.

On MySQL, `Blueprint.Engine`, `Charset` and `Collation` set table options
(defaults: InnoDB, utf8mb4, utf8mb4_unicode_ci).

### SQLite limits

SQLite can add, rename and drop columns, but it can't change a column, add a
primary key, or add or drop a foreign key on an existing table. The builder
returns an error explaining this rather than producing broken SQL; create a new
table and copy the data instead. New columns can carry a foreign key
(`t.ForeignID("editor_id").Nullable().Constrained("users")`).

## Seeders

```go
// database/seeders/database_seeder.go
type DatabaseSeeder struct{}

func (DatabaseSeeder) Run(ctx context.Context, db *database.DB) error {
	return seed.Call(ctx, db, UserSeeder{}, PostSeeder{})
}
```

`cogwheel make:seeder PostSeeder` creates a seeder and lists it in
`database/seeders/seeders.go`, which makes it runnable by name:
`cogwheel db:seed PostSeeder`.

## Factories

Factories build models filled with fake data, for seeders and tests:

```go
// database/factories/post_factory.go
func Post() *factory.Factory[models.Post] {
	return factory.New(models.Posts.Table, func(f *fake.Faker) models.Post {
		return models.Post{
			Title:     f.Title(),
			Body:      f.Text(3),
			Published: f.Chance(80),
		}
	})
}
```

```go
post, err := factories.Post().Create(ctx)
posts, err := factories.Post().CreateMany(ctx, 10)
draft := factories.Post().State(func(p *models.Post) { p.Published = false }).Make() // not saved
factories.Post().
	Sequence(func(p *models.Post) { p.Title = "A" }, func(p *models.Post) { p.Title = "B" }).
	AfterCreating(func(ctx context.Context, p *models.Post) error {
		_, err := factories.Comment().State(func(c *models.Comment) { c.PostID = p.ID }).CreateMany(ctx, 3)
		return err
	}).
	CreateMany(ctx, 4)
```

`MakeMany`, `MustCreate` and `WithFaker(fake.Seeded(1))` (repeatable data) are
also available.

### Fake data

The `fake` package generates realistic values. Emails use reserved example
domains and phone numbers the reserved 555-01xx range, so seeded data never
reaches a real person.

```go
f := fake.New()       // or fake.Seeded(42) for the same values every run
f.Name()              // "Maya Okafor"
f.Email()             // "maya.okafor42@example.com"
f.Unique(f.Email)     // never returns the same value twice
f.Sentence()          // lorem ipsum sentence
f.Paragraph(); f.Text(3); f.Title(); f.Slug()
f.Int(1, 10); f.Float(0, 1); f.Bool(); f.Chance(25)
f.Past(); f.Future(30 * 24 * time.Hour); f.Time(from, to)
f.Company(); f.JobTitle(); f.Street(); f.City(); f.Country(); f.Phone()
f.URL(); f.IPv4(); f.UUID(); f.HexColor(); f.Password()
fake.Pick(f, "draft", "live", "archived")
```
