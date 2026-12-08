# Starter kits

`cogwheel new --stack=...` creates a project with login, registration, password
reset and email verification already built, plus a small demo: a dashboard of
notes that updates live in every open tab, through [broadcasting](broadcasting.md).
Each kit ships with tests for all of it (`go test ./tests`).

```bash
cogwheel new blog                  # web: server-rendered templates, no auth pages
cogwheel new blog --auth           # web, with the auth pages (as `cogwheel make:auth` adds them)
cogwheel new blog --stack=htmx     # templ components and htmx
cogwheel new blog --stack=react    # React pages through Inertia
cogwheel new blog --stack=vue      # Vue pages through Inertia
cogwheel new blog --stack=api      # a JSON API with token authentication
```

All the code is yours: the kits write ordinary controllers, routes and views
into the project, with nothing hidden in the framework.

| Kit | Pages | Forms and updates | Build step |
|---|---|---|---|
| `web --auth` | `html/template` views in `resources/views` | full page loads | none |
| `htmx` | templ components in `views/` | htmx swaps, `hx-boost` | `templ generate` (run for you by `cogwheel dev` and `cogwheel build`) |
| `react`, `vue` | components in `resources/js/Pages` | Inertia visits | Vite (`cogwheel dev` runs it) |
| `api` | none: JSON under `/api` | bearer tokens | none |

## web

The default skeleton. `--auth` adds the same files as running
`cogwheel make:auth` in a new project: controllers in `app/http/controllers`,
form requests in `app/http/requests`, routes in `routes/auth.go`, views in
`resources/views/auth` and tests in `tests/`.

## htmx

Pages are [templ](https://templ.guide) components in `views/`: `layout.templ`
(the page shell, which sends the CSRF token with every htmx request),
`auth.templ` and `dashboard.templ`. The project lists templ as a tool in
`go.mod`, so `go tool templ generate` works without installing anything, and
`cogwheel dev` regenerates the components when you edit them.

`hx-boost` on the body turns links and forms into page swaps without full
reloads. The dashboard adds and deletes notes with `hx-post` and `hx-delete`,
and the server answers with the new list ([htmx helpers](htmx.md)). htmx itself
is served from `public/assets/htmx.min.js`, with no npm step.

## React and Vue

Controllers return pages with `inertia.Render(c, "Auth/Login", props)`, and
[Inertia](inertia.md) renders `resources/js/Pages/Auth/Login.jsx` (or `.vue`).
`app/providers/inertia_service_provider.go` sets up the adapter and shares
props with every page: the logged-in user (`auth.user`), the flash message,
validation errors and the broadcasting key. The root HTML page is
`resources/views/app.html`.

`cogwheel new` runs `npm install` (skip it with `--no-npm`). `cogwheel dev` starts
Vite next to the Go server, with hot module replacement; `npm run build`
writes the production assets to `public/build`, which `cogwheel build` embeds.

## API

Routes are in `routes/api.go`, controllers in `app/http/controllers/api`:

| Request | |
|---|---|
| `POST /api/register` | `name`, `email`, `password`, `password_confirmation`; answers 201 with `{token, user}` |
| `POST /api/login` | `email`, `password`; answers `{token, user}` (throttled: five failures a minute) |
| `POST /api/logout` | revokes the token used |
| `GET /api/user` | the logged-in user |
| `POST /api/forgot-password` | emails a reset link |
| `POST /api/reset-password` | `token`, `email`, `password`, `password_confirmation`; revokes the user's tokens |
| `POST /api/email/verification-notification` | sends a new verification link |
| `GET/POST /api/notes`, `DELETE /api/notes/{id}` | the demo, for verified users |

Send the token as `Authorization: Bearer <token>`. An `X-Device-Name` header on
register and login names the token (`auth.Default().Tokens(ctx, user)` lists
them).

The links in password reset and verification emails open in a browser, without
a token. Set `FRONTEND_URL` and they send the browser on to your frontend
(`/reset-password/{token}?email=...`, and `/?verified=1` once verified);
without it they answer with JSON. The verification link is signed and names
the user, so it works without logging in (`auth.Manager.VerifyLink`).

## The live notes demo

Adding or deleting a note publishes `NotesChanged` on the private channel
`private-users.{id}`, which `routes/channels.go` lets only that user join. The
dashboards listen with the JavaScript client from `/broadcasting/client.js` and
reload their list. Open the dashboard in two tabs to see it. The API kit
publishes the same event, for clients of your own.

Remove the demo by deleting `app/models/note.go`, the notes migration (and its
line in `database/migrations/migrations.go`), the notes controller and its
routes.
