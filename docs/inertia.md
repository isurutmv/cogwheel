# Inertia.js

[Inertia](https://inertiajs.com) lets you build a React, Vue or Svelte frontend
with server-side routing and controllers: handlers return a page component and
its props, and Inertia renders them, with no API to design. The
`cogwheel new --stack=react` and `--stack=vue` starter kits are built on it.

```go
func (ctl *PostController) Index(c *http.Context) error {
	posts, err := models.Posts.Query().Latest().Get(c)
	if err != nil {
		return err
	}
	return inertia.Render(c, "Posts/Index", inertia.Props{"posts": posts})
}
```

```jsx
// resources/js/Pages/Posts/Index.jsx
export default function Index({ posts }) {
  return <ul>{posts.map((p) => <li key={p.id}>{p.title}</li>)}</ul>;
}
```

Cogwheel implements the Inertia protocol (v2): first visits get the root HTML page,
later visits get JSON, and links and forms work through Inertia's router.

## Setup

The starter kits do this for you:

```go
adapter := inertia.New(inertia.Config{
	RootView:    "app",                                   // resources/views/app.html
	VersionFunc: inertia.ManifestVersion(resources.Public()), // a new version per frontend build
})
adapter.Share(inertia.SharedErrors) // validation errors as the errors prop
adapter.Share(func(c *http.Context) (inertia.Props, error) {
	return inertia.Props{"auth": map[string]any{"user": auth.Current(c)}}, nil
})
inertia.Use(adapter)
app.UseWeb(adapter.Middleware()) // after the session middleware
```

The root view renders the page object and the Vite tags:

```html
<!DOCTYPE html>
<html>
<head>
  <meta name="csrf-token" content="{{.csrf_token}}">
  {{viteReactRefresh}} <!-- React only: fast refresh with the dev server -->
  {{vite "resources/js/app.jsx"}}
</head>
<body>
  <div id="app" data-page="{{.page}}"></div>
</body>
</html>
```

## Props

```go
inertia.Render(c, "Dashboard", inertia.Props{
	"stats":    stats,                                   // a value
	"greeting": func() any { return hello(user) },       // computed when sent
	"activity": inertia.Optional(loadActivity),          // only when a reload asks for it
	"chart":    inertia.Defer(loadChart, "charts"),      // fetched by the client after the page shows
	"user":     inertia.Always(user),                    // kept in every partial reload
	"feed":     inertia.Merge(nextPage),                 // appended to what the client has
})
```

- **Partial reloads** (`router.reload({ only: ["activity"] })`) send only the props
  asked for (plus `Always` ones). Props that cost something should be functions,
  so they aren't computed when they aren't sent.
- **Optional** props are left out of normal visits entirely.
- **Deferred** props are listed in the page's `deferredProps`; the client requests
  them right after rendering, by group.
- **Merge** props are appended (arrays) or merged (objects) on reloads, for "load
  more" lists; the client can reset them.

Share props with every page using `adapter.Share(fn)`, or with one request (from
middleware) using `inertia.With(c, props)`.

## Forms and validation

Submit with Inertia's `useForm`/`router.post`. When `c.Validate` fails, the
browser is redirected back and the errors arrive as the `errors` prop (`{field:
"first message"}`), as Inertia expects; Inertia's requests are XHRs, but the
middleware makes them get the redirect rather than a 422 JSON response. Use
`errorBag` on the client to keep several forms' errors apart.

After `PUT`, `PATCH` and `DELETE`, redirects are sent as 303 so the browser
follows with a GET.

## Redirects and asset versions

```go
return c.Redirect("/posts")                       // an Inertia visit to /posts
return inertia.Location(c, "https://stripe.test") // a full page load (another site, a file)
inertia.ClearHistory(c)                           // after logging out, with encrypted history
```

When you deploy a new frontend build, `ManifestVersion` changes; clients with
the old version get a full page load on their next visit, picking up the new
assets.
