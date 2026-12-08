# The ORM

Cogwheel's models are plain Go structs. `cogwheel generate` reads them and writes a
typed table for each one, so queries are checked by the compiler and rows are
scanned by generated code, without reflection. In benchmarks, loading 100 rows
through the ORM costs about the same as hand-written `database/sql` scanning.

```go
posts := models.Posts
page, err := posts.Query().
	Where(posts.Published.IsTrue(), posts.CreatedAt.After(lastWeek)).
	With(posts.Author, posts.Comments).
	OrderBy(posts.CreatedAt.Desc()).
	Paginate(ctx, c.QueryInt("page", 1), 15)
```

`posts.Title.Eq(42)` doesn't compile: `Title` is a string column.

## Models

```bash
cogwheel make:model Post -m       # app/models/post.go plus a migration
```

```go
// app/models/post.go
type Post struct {
	orm.Model                                 // ID int64, CreatedAt, UpdatedAt
	UserID    int64      `json:"user_id"`
	Title     string     `json:"title"`
	Body      *string    `json:"body"`        // pointer: the column is nullable
	Published bool       `json:"published"`
	Meta      orm.JSON[PostMeta] `json:"meta"` // stored as JSON
	Author    *User      `json:"author,omitempty"   orm:"belongsTo,foreignKey:user_id"`
	Comments  []*Comment `json:"comments,omitempty" orm:"hasMany"`
	orm.SoftDeletes                           // DeletedAt *time.Time
}
```

- A struct is a model when it embeds `orm.Model` or `orm.UUIDModel`, or has a
  `//cogwheel:model` comment.
- The table is the snake_case plural of the type (`BlogPost` → `blog_posts`).
  Override it, the key or the connection with a comment:
  `//cogwheel:model table=blog_entries key=uuid connection=analytics`.
- Columns are the exported fields, in snake_case (`UserID` → `user_id`). Use
  `db:"name"` to choose a column name and `db:"-"` to skip a field.
- Nullable columns need a pointer (`*string`, `*time.Time`) or a `sql.Null[T]`.
- Slices and maps can't be columns; wrap them: `orm.JSON[[]string]`. Any type that
  implements `sql.Scanner` and `driver.Valuer` works.
- JSON field names come from your `json` tags, as usual. Hide fields with
  `json:"-"`.

### Generated code

For `Post`, the generator writes `app/models/post_gen.go` with:

- `models.Posts`, a `PostTable`, which is the entry point for queries and writes;
- a typed column for each field: `Posts.Title` (`orm.StringColumn`), `Posts.ID`
  (`orm.Column[int64]`), `Posts.Published` (`orm.BoolColumn`),
  `Posts.CreatedAt` (`orm.TimeColumn`)...;
- a field for each relation: `Posts.Author`, `Posts.Comments`.

Assign the table to a local for queries that read like SQL:
`posts := models.Posts; posts.Query().Where(posts.Title.Contains("go"))`.

`cogwheel dev`, `cogwheel build` and project commands regenerate the code when models
change; run `cogwheel generate` (or `go generate ./...`) yourself any other time.
Commit the generated files. Problems in a model are reported with file and line:

```text
app/models/post.go:12:2: Post.Author refers to model User; add an orm tag such as `orm:"belongsTo"`
```

If a column would hide one of the table's methods (a field named `Count`, `Delete`
or `Table`, say), its typed column gets a `Column` suffix: `Stats.CountColumn`.

## Creating, updating and deleting

```go
post, err := models.Posts.Create(ctx, models.Post{UserID: user.ID, Title: "Hello"})
// post.ID, post.CreatedAt and post.UpdatedAt are set

post.Title = "Hello again"
err = models.Posts.Save(ctx, post)                      // updates every column
err = models.Posts.Save(ctx, post, models.Posts.Title)  // only title (and updated_at)

err = models.Posts.Delete(ctx, post)       // soft delete: sets deleted_at
err = models.Posts.Restore(ctx, post)
err = models.Posts.ForceDelete(ctx, post)  // removes the row

err = models.Posts.Insert(ctx, &p1, &p2)   // insert existing values
err = models.Posts.Refresh(ctx, post)      // reload from the database

tag, err := models.Tags.FirstOrCreate(ctx, models.Tag{Name: "go"}, models.Tags.Name)
user, err := models.Users.UpdateOrCreate(ctx, models.User{Email: e, Name: n}, models.Users.Email)
```

- `Save` inserts a model whose auto-increment key is zero and updates otherwise.
- `orm.UUIDModel` keys are generated on create (time-ordered UUIDv7) when empty.
  Insert models with keys you set yourself with `Create`.
- Timestamps are set for you, in UTC and truncated to the second so the value in
  memory matches the stored one.

### Hooks

Implement any of these methods on the model's pointer type:

```go
func (p *Post) BeforeSave(ctx context.Context) error {
	p.Slug = slugify(p.Title)
	return nil
}
```

`BeforeCreate`, `AfterCreate`, `BeforeUpdate`, `AfterUpdate`, `BeforeSave`,
`AfterSave`, `BeforeDelete` and `AfterDelete` run around `Create`, `Insert`,
`Save`, `Delete` and `ForceDelete`. An error from a Before hook cancels the
operation. Bulk `Query.Update` and `Query.Delete` don't run hooks.

## Querying

```go
post, err := models.Posts.Find(ctx, id)           // orm.ErrNotFound (a 404 in handlers)
all, err := models.Posts.All(ctx)
n, err := models.Posts.Count(ctx)

posts := models.Posts
list, err := posts.Query().
	Where(posts.UserID.Eq(user.ID), posts.Title.Contains("go")).
	OrWhere(posts.Published.IsFalse()).
	OrderBy(posts.CreatedAt.Desc(), posts.ID.Desc()).
	Limit(10).
	Get(ctx)
```

| Column method | SQL |
|---|---|
| `Eq`, `Neq`, `Gt`, `Gte`, `Lt`, `Lte` | `=`, `<>`, `>`, `>=`, `<`, `<=` |
| `In(vs...)`, `NotIn(vs...)` | `IN`, `NOT IN` (empty `In` matches nothing) |
| `Between(lo, hi)` | `BETWEEN` |
| `IsNull()`, `IsNotNull()` | `IS NULL`, `IS NOT NULL` |
| `EqColumn(other)` | compares two columns |
| `Asc()`, `Desc()` | `ORDER BY` terms |
| `Set(v)`, `SetNull()`, `SetRaw(sql, args...)` | assignments for `Update` |
| String: `Like`, `NotLike`, `ILike`, `Contains`, `StartsWith`, `EndsWith` | pattern matching; `Contains` & co. are case-insensitive and treat `%` and `_` in the input literally |
| Bool: `IsTrue()`, `IsFalse()` | |
| Time: `Before(t)`, `After(t)` | |

Conditions from `database` mix in freely:
`Where(database.Or(posts.Title.Contains(q), posts.Body.Contains(q)))`.

More on `Query`: `First`, `FindMany(ids...)`, `WhereKey(ids...)`, `Exists`,
`Latest()`, `Oldest()`, `Offset`, `When(cond, fn)`, `LockForUpdate`, `ToSQL`, and
`Tap(func(b *database.Builder))` to reach the [query builder](database.md) for
joins and anything else. Typed single-column reads:

```go
titles, err := orm.Pluck(ctx, posts.Query().Where(posts.Published.IsTrue()), posts.Title) // []string
```

### Bulk updates and deletes

```go
n, err := posts.Where(posts.UserID.Eq(id)).Update(ctx, posts.Published.Set(false))
n, err  = posts.Where(posts.CreatedAt.Before(cutoff)).Delete(ctx)  // soft delete
n, err  = posts.Query().OnlyTrashed().Restore(ctx)
n, err  = posts.Query().OnlyTrashed().ForceDelete(ctx)
```

### Scopes

A scope is a function; apply it with `Scope`:

```go
func Published(q *orm.Query[Post]) { q.Where(Posts.Published.IsTrue()) }

models.Posts.Query().Scope(models.Published).Get(ctx)
```

Scopes on every query: `models.Posts.AddGlobalScope(fn)` at startup, skipped with
`WithoutGlobalScopes()`.

### Soft deletes

Models embedding `orm.SoftDeletes` hide deleted rows from every query.
`WithTrashed()` includes them, `OnlyTrashed()` returns only them, and
`post.Trashed()` tells you whether a model is deleted.

## Relations

Declare relations as fields with an `orm` tag. Conventions follow Laravel's;
options override them.

| Tag | Field type | Conventions (options) |
|---|---|---|
| `belongsTo` | `*User` | foreign key `{field}_id` or `{model}_id` on this table (`foreignKey:`, `ownerKey:`) |
| `hasOne` | `*Profile` | `{this_model}_id` on the related table (`foreignKey:`, `localKey:`) |
| `hasMany` | `[]*Comment` | `{this_model}_id` on the related table (`foreignKey:`, `localKey:`) |
| `manyToMany` | `[]*Tag` | pivot `post_tag` (sorted singular names) with `post_id`, `tag_id` (`pivot:`, `pivotForeignKey:`, `pivotRelatedKey:`, `relatedKey:`) |
| `morphMany:commentable` | `[]*Comment` | related has `commentable_id`, `commentable_type` = this table's name (`type:`) |
| `morphOne:imageable` | `*Image` | as above, one related model |
| `morphTo` | `any` | `{field}_id` and `{field}_type` here (`morph:`); targets are the models that declare the matching `morphMany`/`morphOne` |

```go
type Comment struct {
	orm.Model
	CommentableID   int64  `json:"commentable_id"`
	CommentableType string `json:"commentable_type"`
	Body            string `json:"body"`
	Commentable     any    `json:"commentable,omitempty" orm:"morphTo"` // *Post or *Video
}
```

### Eager loading

```go
list, err := posts.Query().
	With(
		posts.Author,
		posts.Tags,
		posts.Comments.With(models.Comments.User),              // nested
		posts.Comments.Where(models.Comments.Approved.IsTrue()), // constrained
		posts.Comments.Scope(func(q *orm.Query[models.Comment]) { q.Latest().Limit(50) }),
	).
	Get(ctx)

err = posts.Load(ctx, list, posts.Author) // on models you already have
```

Each relation costs one query for the whole result set, never one per row. Slice
relations are set to an empty slice (not nil) when nothing matches, so they encode
as `[]`.

### Querying relations

```go
comments, err := posts.Comments.Of(post).Latest().Get(ctx)
author, err := posts.Author.Get(ctx, post)

authors := models.Users.Where(models.Users.Posts.Has())                    // has at least one post
quiet := models.Users.Where(models.Users.Posts.DoesntHave())
hot := posts.Where(posts.Comments.Has(models.Comments.Approved.IsTrue()))  // EXISTS subquery
```

### Changing relations

```go
comment, err := posts.Comments.Create(ctx, post, models.Comment{Body: "Nice"}) // sets post_id
posts.Author.Associate(post, user)                                              // sets user_id; then Save

err = posts.Tags.Attach(ctx, post, tagID1, tagID2)
n, err := posts.Tags.Detach(ctx, post, tagID1) // no IDs: detach all
err = posts.Tags.Sync(ctx, post, tagIDs)        // exactly these, in a transaction
```

## Pagination

```go
page, err := posts.Query().Latest().Paginate(ctx, c.QueryInt("page", 1), 15)
return c.JSON(http.StatusOK, page)
// {"data": [...], "meta": {"current_page", "per_page", "total", "last_page", "from", "to"}}
```

**Cursor pagination** skips the count and stays fast and stable on large tables
that change while users page:

```go
page, err := posts.Query().OrderBy(posts.CreatedAt.Desc()).CursorPaginate(ctx, 20, c.Query("cursor"))
// {"data": [...], "meta": {"per_page": 20, "next_cursor": "...", "prev_cursor": "..."}}
```

It orders by your `OrderBy` columns plus the primary key, so ties don't repeat or
skip rows. Order columns must be the model's own, non-null columns. An invalid
cursor is a 400 error.

## Large result sets

```go
err := posts.Query().Chunk(ctx, 500, func(batch []*models.Post) error {
	return reindex(batch) // database.ErrStop stops early
})

for post, err := range posts.Query().Each(ctx) { // one row at a time
	...
}
```

`Chunk` pages by primary key, so it stays correct when the callback changes rows.

## Transactions

ORM calls join the transaction carried by their context:

```go
err := orm.Transaction(ctx, func(ctx context.Context) error {
	post, err := models.Posts.Create(ctx, models.Post{Title: t, UserID: id})
	if err != nil {
		return err
	}
	return models.Posts.Tags.Sync(ctx, post, tagIDs)
})
```

See [transactions](database.md#transactions) for savepoints and manual control.

## Connections

Tables use the default connection unless a model sets
`//cogwheel:model connection=name`. The `DatabaseServiceProvider` sets the resolver
with `orm.Use(manager)`; in a test or a small program, `orm.UseDB(db)` points every
table at one connection, and `models.Posts.On(db)` queries a specific one.

## Writing a schema by hand

The generated code is ordinary Go calling `orm.NewTable(orm.Schema[T]{...})`,
`orm.NewStringColumn(...)` and `orm.NewBelongsTo(...)`. You can write the same by
hand for structs outside `app/models`; see `go doc github.com/isurutmv/cogwheel/orm`.

## Not yet supported

- `Has` on self-referencing relations (a `Category` belonging to a parent `Category`).
- Pivot columns other than the two keys, and pivot timestamps.
- Dirty tracking: `Save` writes every column unless you list some.
