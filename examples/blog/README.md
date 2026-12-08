# Blog example

A blog built with Torque: users, posts, comments and tags, as server-rendered
pages and a JSON API. It shows typed ORM queries, eager loading, soft deletes,
offset and cursor pagination, a transaction around creating a post with its
tags, forms with validation, translations, and authentication: accounts from
`torque make:auth`, a policy that lets only authors change their posts, and API
tokens for writing through the API. New users get a welcome email from the
queue, and the scheduler emails a daily report. Administrators get an admin
area (`/admin`) to publish, unpublish and delete any post and to manage
accounts, behind an `admin` gate. It runs unchanged on SQLite, PostgreSQL and
MySQL.

It was generated with the CLI:

```bash
torque new blog
torque make:model Post -m -f
torque make:model Comment -m -f
torque make:model Tag -m
torque make:migration create_post_tag_table
torque make:controller Api/PostController --api
torque make:controller Api/CommentController
torque make:auth
torque make:policy PostPolicy
torque make:event UserRegistered
torque make:listener SendWelcomeEmail --event=UserRegistered --queued
torque make:command DailyReport --command=blog:report
torque make:notification DailyReport
torque make:migration add_is_admin_to_users_table
torque make:command MakeAdmin
```

## Run it

```bash
cp .env.example .env
torque key:generate
torque migrate --seed
torque dev
```

Open http://localhost:8000/posts and log in as `demo@example.com` with the
password `password` (an administrator: see http://localhost:8000/admin), or
register. `torque blog:make-admin you@example.com` makes any account an
administrator. Emails (the verification link, the welcome
email sent from the queue) show up at http://localhost:8000/_torque/mail;
`torque dev` runs the queue worker and the scheduler for you.

```bash
torque blog:report --to=you@example.com   # the report the scheduler sends at 08:00
torque schedule:list
```

Reading the API is public; writing needs a token:

```bash
torque token:create demo@example.com --ability=posts:write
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
TORQUE_TEST_POSTGRES='postgres://...' TORQUE_TEST_MYSQL='user:pass@tcp(host:3306)/db?parseTime=true' go test ./...
```
