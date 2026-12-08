# Blog example

A blog built with Cogwheel: users, posts, comments and tags, as server-rendered
pages and a JSON API. It shows typed ORM queries, eager loading, soft deletes,
offset and cursor pagination, a transaction around creating a post with its
tags, forms with validation, translations, and authentication: accounts from
`cogwheel make:auth`, a policy that lets only authors change their posts, and API
tokens for writing through the API. New users get a welcome email from the
queue, and the scheduler emails a daily report. Administrators get an admin
area (`/admin`) to publish, unpublish and delete any post and to manage
accounts, behind an `admin` gate. It runs unchanged on SQLite, PostgreSQL and
MySQL.

It was generated with the CLI:

```bash
cogwheel new blog
cogwheel make:model Post -m -f
cogwheel make:model Comment -m -f
cogwheel make:model Tag -m
cogwheel make:migration create_post_tag_table
cogwheel make:controller Api/PostController --api
cogwheel make:controller Api/CommentController
cogwheel make:auth
cogwheel make:policy PostPolicy
cogwheel make:event UserRegistered
cogwheel make:listener SendWelcomeEmail --event=UserRegistered --queued
cogwheel make:command DailyReport --command=blog:report
cogwheel make:notification DailyReport
cogwheel make:migration add_is_admin_to_users_table
cogwheel make:command MakeAdmin
```

## Run it

```bash
cp .env.example .env
cogwheel key:generate
cogwheel migrate --seed
cogwheel dev
```

Open http://localhost:8000/posts and log in as `demo@example.com` with the
password `password` (an administrator: see http://localhost:8000/admin), or
register. `cogwheel blog:make-admin you@example.com` makes any account an
administrator. Emails (the verification link, the welcome
email sent from the queue) show up at http://localhost:8000/_cogwheel/mail;
`cogwheel dev` runs the queue worker and the scheduler for you.

```bash
cogwheel blog:report --to=you@example.com   # the report the scheduler sends at 08:00
cogwheel schedule:list
```

Reading the API is public; writing needs a token:

```bash
cogwheel token:create demo@example.com --ability=posts:write
TOKEN='1|...'   # the token it printed

curl 'localhost:8000/api/posts?tag=go&search=lorem'
curl 'localhost:8000/api/posts?cursor_mode=1&per_page=5'
curl -X POST localhost:8000/api/posts -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"title":"Hello","body":"First post","published":true,"tags":["go"]}'
curl -X PATCH localhost:8000/api/posts/1 -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{"title":"Edited"}'
curl -X POST localhost:8000/api/posts/1/comments -H 'Content-Type: application/json' \
  -d '{"author_name":"Ann","body":"Nice!"}'
curl -X DELETE localhost:8000/api/posts/1 -H "Authorization: Bearer $TOKEN"
```

To use PostgreSQL or MySQL, set `DB_CONNECTION` and the `DB_*` settings (or
`DB_URL`) in `.env`; all three drivers are imported in `bootstrap/database.go`.

## Where to look

| File | Shows |
|---|---|
| `app/models/*.go` | models and relations; `*_gen.go` is generated |
| `app/http/controllers/api/post_controller.go` | typed queries, filters, pagination, transactions |
| `app/http/controllers/post_controller.go`, `resources/views/` | server-rendered pages and forms |
| `routes/web.go`, `routes/api.go`, `routes/auth.go` | public reads, writes behind login or API tokens |
| `app/policies/post_policy.go` | only authors may change their posts |
| `app/console/commands/create_token.go` | issuing API tokens |
| `app/events/`, `app/listeners/send_welcome_email.go` | a queued listener sending the welcome email |
| `app/console/commands/daily_report.go`, `app/notifications/daily_report.go`, `routes/console.go` | the scheduled daily report |
| `resources/views/emails/` | email templates |
| `database/migrations/` | the schema |
| `database/seeders/blog_seeder.go`, `database/factories/` | seeding with factories |
| `tests/` | the pages, the API, the queued email and the report, on every database |

## Tests

```bash
go test ./...                     # SQLite
COGWHEEL_TEST_POSTGRES='postgres://...' COGWHEEL_TEST_MYSQL='user:pass@tcp(host:3306)/db?parseTime=true' go test ./...
```
