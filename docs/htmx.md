# htmx

[htmx](https://htmx.org) updates parts of a page with HTML from the server:
the server renders, the browser swaps. The `htmx` package helps handlers answer
its requests. The `cogwheel new --stack=htmx` starter kit is built on it.

## Rendering part of a page

Give the part htmx swaps its own block in the page:

```html
<!-- resources/views/posts/index.html -->
{{extends "layouts/app"}}
{{define "content"}}
  <input type="search" name="q" hx-get="/posts" hx-trigger="input changed delay:300ms" hx-target="#post-list">
  {{block "post-list" .}}
    <ul id="post-list">{{range .posts}}<li>{{.Title}}</li>{{end}}</ul>
  {{end}}
{{end}}
```

and render the whole page normally, but only the block for htmx:

```go
func (ctl *PostController) Index(c *http.Context) error {
	posts, err := search(c, c.Query("q"))
	if err != nil {
		return err
	}
	return htmx.View(c, "posts/index", "post-list", http.Map{"posts": posts})
}
```

Boosted requests (`hx-boost`) and history restores still get the whole page, and
responses vary on `HX-Request` so caches keep both versions apart.
`c.ViewBlock(200, page, block, data)` renders a block directly.

With [templ](views.md#templ), pick between two components:

```go
return c.Render(200, htmx.Pick(c, components.PostList(posts), pages.Posts(posts)))
```

## Reading the request

| Function | Header | |
|---|---|---|
| `htmx.IsRequest(c)` | `HX-Request` | made by htmx |
| `htmx.IsBoosted(c)` | `HX-Boosted` | from an `hx-boost` link or form |
| `htmx.IsPartial(c)` | | htmx, not boosted, not a history restore |
| `htmx.Target(c)` | `HX-Target` | id of the element being swapped |
| `htmx.Trigger(c)`, `htmx.TriggerName(c)` | `HX-Trigger`, `HX-Trigger-Name` | the element that triggered it |
| `htmx.CurrentURL(c)` | `HX-Current-URL` | the browser's URL |
| `htmx.Prompt(c)` | `HX-Prompt` | the answer to `hx-prompt` |

## Steering the response

```go
return htmx.Redirect(c, "/posts")   // full page load (HX-Redirect); a 303 for non-htmx requests
return htmx.Location(c, "/posts")   // load like a boosted link (HX-Location)
return htmx.Refresh(c)              // reload the page
return htmx.StopPolling(c)          // 286 stops hx-trigger="every 2s"

htmx.PushURL(c, "/posts?page=2")    // add to history
htmx.ReplaceURL(c, "/posts")
htmx.Retarget(c, "#errors")         // swap somewhere else
htmx.Reswap(c, "outerHTML")
htmx.Reselect(c, "#main")
htmx.TriggerEvent(c, "post-saved", map[string]any{"id": post.ID}) // fires in the browser
htmx.TriggerAfterSwap(c, "flash", "Saved!")
htmx.TriggerAfterSettle(c, "focus-title", nil)
```

## CSRF and forms

htmx requests that change data need the CSRF token. Send it with every request
from the layout:

```html
<body hx-headers='{"X-CSRF-TOKEN": "{{.csrf_token}}"}'>
```

Forms that might fail validation work best boosted (`hx-boost="true"`): the
failed submission redirects back to the form, which htmx loads like a normal
page, with the errors and old input.
