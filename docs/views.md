# Views

Cogwheel renders HTML with Go's `html/template`, which escapes output by default,
and adds layouts, shared partials and components, form helpers and asset
helpers. [templ](https://templ.guide) components work too; see below.

```go
func (ctl *PostController) Index(c *http.Context) error {
	posts, err := models.Posts.Query().Latest().Get(c)
	if err != nil {
		return err
	}
	return c.View("posts/index", http.Map{"posts": posts})
}
```

`c.View(name, data)` renders `resources/views/posts/index.html` with status 200;
`c.ViewStatus(code, name, data)` picks the status, and
`c.ViewBlock(code, name, block, data)` renders one `{{define}}` block of the page
(see [htmx](htmx.md)). Names can use slashes or dots
(`posts.index`). The page renders into a buffer first, so a template error shows
a proper error page rather than half a page.

`cogwheel make:view posts.index` creates a page; `--partial` and `--component`
create shared templates.

## Layouts

A layout is a full page with `block`s that pages fill in:

```html
<!-- resources/views/layouts/app.html -->
<!doctype html>
<html>
<head>
	<title>{{block "title" .}}My App{{end}}</title>
	<link rel="stylesheet" href="{{asset "assets/app.css"}}">
</head>
<body>
	{{template "partials/nav" .}}
	{{with .flash.status}}<div class="flash">{{.}}</div>{{end}}
	<main>{{block "content" .}}{{end}}</main>
</body>
</html>
```

A page names its layout on its first line and defines the blocks:

```html
<!-- resources/views/posts/index.html -->
{{extends "layouts/app"}}

{{define "title"}}Posts{{end}}

{{define "content"}}
	{{range .posts}}
		{{template "components/post-card" .}}
	{{else}}
		<p>No posts yet.</p>
	{{end}}
{{end}}
```

Templates under `layouts/`, `partials/` and `components/` are **shared**: every
page can use them by path. Every other template is a page.

## Partials and components

```html
{{template "partials/nav" .}}
{{template "components/button" dict "label" "Save" "type" "submit"}}
```

`dict` builds a map to pass as a component's data. Inside a partial, `.` is
whatever you passed. Pass the page's data (`.` or `$`) when the partial needs the
request helpers below.

## Data available to every page

Besides the data you pass, pages get:

| Key | Contents |
|---|---|
| `.csrf_field` | the hidden `_token` input. Put it in every form |
| `.csrf_token` | the token itself, e.g. for `<meta name="csrf-token" content="{{.csrf_token}}">` |
| `.errors` | validation errors from a failed submission: `.errors.Has "title"`, `.errors.First "title"`, `.errors.Get "title"`, `.errors.All`, `.errors.Any` |
| `.old` | that submission's input: `.old.Get "title" .post.Title` (falls back to the second argument), `.old.Is "tags" "go"` for checkboxes, `.old.Any` |
| `.flash` | flashed values: `.flash.status` |
| `.request` | `.request.Path`, `.request.URL`, `.request.Query "q"`, `.request.Is "posts/*"`, `.request.RouteIs "posts.*"` (for active links) |

A form, with everything wired up:

```html
<form method="POST" action="{{route "posts.update" .post.ID}}">
	{{.csrf_field}}
	{{method_field "PUT"}}
	<label>Title
		<input name="title" value="{{.old.Get "title" .post.Title}}">
	</label>
	{{if .errors.Has "title"}}<p class="error">{{.errors.First "title"}}</p>{{end}}
	<button>Save</button>
</form>
```

Share values with every template at startup, or compute them per request:

```go
engine.Share("appName", cfg.Name)
engine.Composer(func(c *http.Context, data map[string]any) {
	data["unread"] = countUnread(c)
})
```

## Helpers

| Helper | Example | Result |
|---|---|---|
| `route` | `{{route "posts.show" .ID}}` | `/posts/7` |
| `url` | `{{url "/about"}}` | `APP_URL` + `/about` |
| `asset` | `{{asset "assets/app.css"}}` | `/assets/app.css?v=3f2a91bc` (content hash, for caching) |
| `vite` | `{{vite "resources/js/app.js"}}` | script and CSS tags for Vite (see below) |
| `method_field` | `{{method_field "DELETE"}}` | hidden `_method` input |
| `dict`, `list` | `{{dict "a" 1 "b" 2}}` | a map / a slice |
| `default` | `{{default "Untitled" .title}}` | `.title`, or the default when empty |
| `json` | `<script>var post = {{json .post}};</script>` | JSON, safe inside `<script>` |
| `truncate` | `{{.body \| truncate 120}}` | first 120 characters and `…` |
| `nl2br` | `{{nl2br .comment}}` | escaped text with line breaks |
| `plural` | `{{len .comments}} {{plural (len .comments) "comment"}}` | `comment` / `comments` |
| `date` | `{{.CreatedAt \| date "Jan 2, 2006"}}` | a Go time layout |
| `ago` | `{{ago .CreatedAt}}` | `3 hours ago` |
| `upper`, `lower`, `title`, `trim`, `join`, `contains`, `add`, `sub`, `now` | | |
| `raw` | `{{raw .trustedHTML}}` | unescaped HTML. Only for HTML you trust |

## Error pages

Create `resources/views/errors/404.html` (or `500.html`, `419.html`...) to
replace the built-in error pages. They receive `.status` and `.message`.
JSON clients still get JSON errors.

## Development and production

New projects read views from disk when `APP_ENV=local`. Edits show up on the next
request, and `cogwheel dev` reloads the browser. In production, views are embedded
in the binary and parsed once at startup, so a syntax error or a missing layout
stops the app from starting rather than failing on a request.

## Vite

For JavaScript and CSS built with [Vite](https://vite.dev), put the entry points
in the layout:

```html
{{vite "resources/css/app.css" "resources/js/app.js"}}
```

- In development, when `public/hot` exists (written by `laravel-vite-plugin`) or
  `VITE_DEV_SERVER_URL` is set, the tags point at the Vite dev server with hot
  module replacement. `cogwheel dev` starts `npm run dev` for you when the project
  has a `vite.config.js`.
- In production, the helper reads Vite's manifest (`public/build/.vite/manifest.json`,
  or `public/build/manifest.json` as `laravel-vite-plugin` writes it) and links the
  hashed files, their CSS and module preloads. `cogwheel build` runs
  `npm run build` first (skip with `--no-assets`). Serve `public/build` with
  `r.StaticFS("/build", ...)`.
- React apps put `{{viteReactRefresh}}` before `{{vite ...}}`: it adds the
  preamble `@vitejs/plugin-react` needs for fast refresh while the dev server
  runs, and nothing in production.

## templ

[templ](https://templ.guide) components can be rendered directly. Cogwheel only
needs their `Render(ctx, w)` method, so the framework doesn't depend on templ:

```go
return c.Render(http.StatusOK, pages.PostIndex(posts))
```

Components receive the request as `ctx`; the `view` package reads request data
from it:

```templ
templ PostForm(post models.Post) {
	<form method="POST" action="/posts">
		@templ.Raw(view.CSRFField(ctx))
		<input name="title" value={ view.Old(ctx, "title", post.Title) }/>
		if view.Errors(ctx).Has("title") {
			<p class="error">{ view.Errors(ctx).First("title") }</p>
		}
	</form>
}
```

Add templ to your project as a Go tool:

```bash
go get -tool github.com/a-h/templ/cmd/templ@latest
```

`cogwheel dev`, `cogwheel build` and project commands then run `templ generate`
whenever there are `.templ` files, and `cogwheel dev` rebuilds when one changes.
