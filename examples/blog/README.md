# Blog example

A CRUD blog API built with Torque: users, posts, comments and tags, with typed ORM
queries, eager loading, soft deletes, offset and cursor pagination, and a
transaction around creating a post with its tags. It runs unchanged on SQLite,
PostgreSQL and MySQL.

It was generated with the CLI:

```bash
torque new blog
torque make:model Post -m -f
torque make:model Comment -m -f
torque make:model Tag -m
torque make:migration create_post_tag_table
torque make:controller Api/PostController --api
torque make:controller Api/CommentController
```

## Run it

```bash
cp .env.example .env
torque migrate --seed
torque dev
```

```bash
curl 'localhost:8000/api/posts?tag=go&search=lorem'
curl 'localhost:8000/api/posts?cursor_mode=1&per_page=5'
curl -X POST localhost:8000/api/posts -H 'Content-Type: application/json' \
  -d '{"user_id":1,"title":"Hello","body":"First post","published":true,"tags":["go"]}'
curl -X PATCH localhost:8000/api/posts/1 -H 'Content-Type: application/json' -d '{"title":"Edited"}'
curl -X POST localhost:8000/api/posts/1/comments -H 'Content-Type: application/json' \
  -d '{"author_name":"Ann","body":"Nice!"}'
curl -X DELETE localhost:8000/api/posts/1
```

To use PostgreSQL or MySQL, set `DB_CONNECTION` and the `DB_*` settings (or
`DB_URL`) in `.env`; all three drivers are imported in `bootstrap/database.go`.

## Where to look

| File | Shows |
|---|---|
| `app/models/*.go` | models and relations; `*_gen.go` is generated |
| `app/http/controllers/api/post_controller.go` | typed queries, filters, pagination, transactions |
| `database/migrations/` | the schema |
| `database/seeders/blog_seeder.go`, `database/factories/` | seeding with factories |
| `tests/api_test.go` | the API exercised against every database |

## Tests

```bash
go test ./...                     # SQLite
TORQUE_TEST_POSTGRES='postgres://...' TORQUE_TEST_MYSQL='user:pass@tcp(host:3306)/db?parseTime=true' go test ./...
```
