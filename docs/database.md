# Database and query builder

Cogwheel talks to **PostgreSQL**, **MySQL/MariaDB** and **SQLite** through
`database/sql`. The `database` package adds connections, transactions and a fluent
query builder; [the ORM](orm.md) builds typed models on top of it, and
[migrations](migrations.md) manage the schema.

## Configuration

`config/database.go` lists the connections and `DB_CONNECTION` picks the default:

```go
func Database() database.Config {
	return database.Config{
		Default: env.String("DB_CONNECTION", "sqlite"),
		Connections: map[string]database.Connection{
			"sqlite": {Driver: "sqlite", Database: env.String("DB_DATABASE", "database/database.sqlite")},
			"postgres": {
				Driver:   "postgres",
				Host:     env.String("DB_HOST", "127.0.0.1"),
				Port:     env.Int("DB_PORT", 5432),
				Database: env.String("DB_DATABASE", "blog"),
				Username: env.String("DB_USERNAME", "postgres"),
				Password: env.String("DB_PASSWORD", ""),
				Options:  map[string]string{"sslmode": env.String("DB_SSLMODE", "prefer")},
			},
		},
	}
}
```

| `Connection` field | Meaning |
|---|---|
| `Driver` | `sqlite`, `postgres` (or `pgsql`), `mysql` (or `mariadb`) |
| `URL` | A complete DSN or URL (`DB_URL`). Overrides the fields below |
| `Host`, `Port`, `Database`, `Username`, `Password` | Connection details. For SQLite, `Database` is the file path (relative paths are resolved from the project root) or `:memory:` |
| `Options` | Extra driver parameters, such as `sslmode` |
| `ReadHosts` / `ReadURLs` | Read replicas (see below) |
| `MaxOpenConns`, `MaxIdleConns`, `ConnMaxLifetime`, `ConnMaxIdleTime` | Pool settings. Defaults: 25, 10, 30 minutes, 5 minutes |
| `SQLDriver` | The `database/sql` driver name, if not the usual one |

Cogwheel applies safe defaults per driver: SQLite gets foreign keys, WAL mode, a
5-second busy timeout and immediate transactions; MySQL gets `parseTime`, UTC,
`utf8mb4` and a `+00:00` session time zone. Times are stored in UTC.

### Drivers

The framework itself has no dependencies. Your project imports the drivers it uses
in `bootstrap/database.go` (`cogwheel new --database=...` writes the right one):

```go
import (
	_ "github.com/jackc/pgx/v5/stdlib" // postgres
	_ "github.com/go-sql-driver/mysql" // mysql, mariadb
	_ "modernc.org/sqlite"             // sqlite, pure Go, so builds stay CGO_ENABLED=0
)
```

Using a connection without its driver gives an error naming the import to add.

## Getting a connection

The `DatabaseServiceProvider` (in every new project) creates a
`*database.Manager` at boot and binds it in the container. Connections open on
first use.

```go
manager := container.MustMake[*database.Manager](app.Container())
db, err := manager.Connection("")        // the default connection
reports, err := manager.Connection("reports")

db, err := orm.DB()                      // the same, from anywhere
```

Outside an application: `database.Open(database.Connection{...})`, or
`database.Wrap("postgres", sqlDB)` around an existing `*sql.DB`.

## The query builder

```go
users, err := db.Table("users").
	Select("id", "name", "email").
	Where("active", true).
	Where("votes", ">", 100).
	OrWhere("role", "admin").
	OrderByDesc("created_at").
	Limit(10).
	Get(ctx) // []database.Map
```

`database.Map` is `map[string]any` (the same type as `http.Map`), so rows can be
returned from a handler as JSON.

### Where clauses

```go
q.Where("votes", 100)                       // votes = 100
q.Where("votes", ">=", 100)                 // =, <, >, <=, >=, <>, !=, like, not like, ilike, ...
q.Where("deleted_at", nil)                  // deleted_at IS NULL
q.Where(database.Map{"status": "draft", "user_id": 7})
q.Where(func(q *database.Builder) {         // (a = 1 OR b = 2)
	q.Where("a", 1).OrWhere("b", 2)
})
q.WhereNot("status", "banned")
q.WhereIn("id", []int64{1, 2, 3})           // an empty slice matches nothing
q.WhereNotIn("status", statuses)
q.WhereNull("published_at").WhereNotNull("author_id")
q.WhereBetween("votes", 1, 100)
q.WhereColumn("updated_at", ">", "created_at")
q.WhereRaw("lower(email) = ?", email)
q.WhereExists(database.From("orders").WhereColumn("orders.user_id", "=", "users.id"))
q.WhereIn("id", database.From("posts").Select("user_id"))  // subquery
q.Where(database.Raw("length(name)"), ">", 3)                // expression as the column
q.When(search != "", func(q *database.Builder) { q.Where("title", "like", "%"+search+"%") })
```

Conditions are also values you can combine and pass around:

```go
q.Where(
	database.Eq("published", true),
	database.Or(database.IsNull("archived_at"), database.Cmp("archived_at", ">", cutoff)),
	database.Not(database.In("id", hidden)),
)
```

`ilike` is case-insensitive everywhere (it becomes `LIKE` on MySQL and SQLite,
which already compare that way). Operators are checked against a whitelist and
identifiers are always quoted, so column names and operators can't inject SQL.
Values are always bindings.

### Joins, grouping, ordering

```go
db.Table("users").
	Select("users.name", database.Raw("count(posts.id) as total")).
	LeftJoin("posts", "posts.user_id", "=", "users.id").
	JoinOn("teams", func(j *database.JoinClause) {
		j.On("teams.id", "=", "users.team_id").Where("teams.active", "=", true)
	}).
	GroupBy("users.name").
	Having(database.Raw("count(posts.id)"), ">", 5).
	OrderBy("users.name").
	Get(ctx)
```

Also: `RightJoin`, `CrossJoin`, `Distinct`, `AddSelect`, `SelectRaw`, `OrderByRaw`,
`Latest()`/`Oldest()` (by `created_at`), `InRandomOrder`, `Reorder`, `Offset`,
`ForPage(page, perPage)`, `LockForUpdate`, `SharedLock`.

### Reading results

| Method | Returns |
|---|---|
| `Get(ctx)` | every row as `[]database.Map` |
| `First(ctx)` | the first row, or `database.ErrNotFound` |
| `Find(ctx, id)` | the row with that `id` |
| `Value(ctx, "email")` | one column of the first row |
| `Pluck(ctx, "email")` | one column of every row |
| `Scan(ctx, &dest)` | rows scanned into structs (see below) |
| `Count`, `Sum`, `Avg`, `Min`, `Max` | aggregates |
| `Exists`, `DoesntExist` | booleans |
| `Paginate(ctx, page, perPage)` | a `*database.Page[database.Map]` |
| `Rows(ctx)` | the raw `*sql.Rows` |

`database.ErrNotFound` renders as a 404 when a handler returns it.

`Scan` fills structs by column name: a field's `db` tag, or its snake_case name
(`UserID` → `user_id`). It accepts a pointer to a struct, a slice of structs or
struct pointers, a slice of scalars, or a scalar:

```go
var users []struct {
	ID    int64
	Name  string
	Votes int `db:"vote_count"`
}
err := db.Table("users").Select("id", "name", "votes as vote_count").Scan(ctx, &users)
```

### Writing

```go
err := db.Table("users").Insert(ctx, database.Map{"name": "Ann", "email": "ann@example.com"})
err  = db.Table("users").Insert(ctx, row1, row2, row3)           // one statement
id, err := db.Table("users").InsertGetID(ctx, database.Map{...})
n, err := db.Table("users").InsertOrIgnore(ctx, rows...)       // skips unique violations
n, err  = db.Table("users").Upsert(ctx, rows, []string{"email"}, "name", "votes")

n, err  = db.Table("users").Where("id", 1).Update(ctx, database.Map{"votes": 5})
n, err  = db.Table("posts").Where("id", 1).Update(ctx, database.Map{"views": database.Raw("views + 1")})
n, err  = db.Table("users").Where("id", 1).Increment(ctx, "votes", 1)
n, err  = db.Table("users").Where("votes", "<", 10).Delete(ctx)
err     = db.Table("sessions").Truncate(ctx)
```

`Update` and `Delete` refuse joins, and refuse `Limit`/`OrderBy` except on MySQL,
rather than silently affecting every row.

### Large result sets

```go
// Pages ordered by id; safe even if fn updates the rows it gets.
err := db.Table("users").ChunkByID(ctx, 500, "id", func(rows []database.Map) error {
	return process(rows) // return database.ErrStop to stop early
})

// One row at a time, without loading everything.
for row, err := range db.Table("events").OrderBy("id").Cursor(ctx) {
	if err != nil {
		return err
	}
	handle(row)
}
```

`Chunk(ctx, size, fn)` pages by offset and requires an `OrderBy`.

## Pagination

```go
page, err := db.Table("posts").OrderByDesc("id").Paginate(ctx, c.QueryInt("page", 1), 15)
return c.JSON(http.StatusOK, page)
```

```json
{"data": [...], "meta": {"current_page": 1, "per_page": 15, "total": 42, "last_page": 3, "from": 1, "to": 15}}
```

The ORM adds [cursor pagination](orm.md#pagination).

## Raw SQL

```go
rows, err := db.Select(ctx, "select * from users where votes > ?", 100) // []database.Map
err = db.Scan(ctx, &users, "select id, name from users where team_id = ?", teamID)
res, err := db.Exec(ctx, "update users set votes = votes + 1 where id = ?", id)
row := db.QueryRow(ctx, "select count(*) from users")
```

Write `?` placeholders on every driver; Cogwheel rewrites them to `$1, $2...` for
PostgreSQL (question marks inside quoted strings and comments are left alone). Use
`??` for a literal `?`, such as PostgreSQL's JSON operator.

## Transactions

Transactions travel in the context. Every query made with the context passed to
the callback, including ORM calls deep inside helpers, runs in the transaction:

```go
err := db.Transaction(ctx, func(ctx context.Context) error {
	if _, err := db.Table("accounts").Where("id", from).Decrement(ctx, "balance", amount); err != nil {
		return err // rolls back
	}
	_, err := db.Table("accounts").Where("id", to).Increment(ctx, "balance", amount)
	return err // nil commits
})
```

- A panic rolls back and re-panics.
- Calling `Transaction` again with a transaction context creates a **savepoint**,
  so a helper can use a transaction without knowing whether its caller already did.
- `orm.Transaction(ctx, fn)` does the same on the default connection.
- `tx, err := db.Begin(ctx)` gives manual control: run queries with
  `tx.Context()`, then `tx.Commit()` or `tx.Rollback()`.
- `db.WithConn(ctx, fn)` pins one connection, for session settings.

## Read replicas

```go
"postgres": {
	Driver:    "postgres",
	Host:      "primary.db.internal",
	ReadHosts: []string{"replica-1.db.internal", "replica-2.db.internal"},
	...
}
```

SELECTs made outside a transaction are spread over the replicas round-robin.
Writes, locking reads and everything inside a transaction use the primary; call
`UseWriter()` on a query to read from the primary.

## Query logging

`DB_LOG_QUERIES=true` logs every query with its bindings and duration at debug
level, which is useful in development. Queries slower than `DB_SLOW_QUERY`
(default 1 second) are logged as warnings. For your own tooling:

```go
manager.Listen(func(e database.QueryEvent) {
	metrics.Observe(e.Connection, e.Duration)
})
```
