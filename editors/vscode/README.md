# Cogwheel for VS Code

Navigation and snippets for [Cogwheel](https://github.com/isurutmv/cogwheel)
applications.

## Features

- **Cogwheel: Go to Route** (command palette): search the app's routes by path,
  name or handler, and jump to the handler. It runs `route:list --json`, so it
  sees the routes your code actually registers, groups and prefixes included.
- **Links**: Ctrl/Cmd-click a view name (`c.View("posts/index")`,
  `htmx.View`, mail `View:`, `{{template "partials/nav"}}`, `{{extends}}`) to
  open the template, an Inertia page (`inertia.Render(c, "Auth/Login")`) to
  open its component, or a route name (`c.RedirectRoute("posts.show")`,
  `{{route "posts.index"}}`) to open its handler.
- **Hovers** on route names show their method and path.
- **Cogwheel: Open Dashboard** opens the dev dashboard.
- **Snippets**: `taction`, `tjson`, `tvalidate`, `troute`, `trequest`,
  `tcreate`, `tjob` and `ttest` in Go; `tpage`, `tform`, `trange` and `tlink`
  in templates.

The extension activates in workspaces with a `cmd/app/main.go`.

## Settings

| Setting | Default |
|---|---|
| `cogwheel.routeListCommand` | `go run ./cmd/app route:list --json` |
| `cogwheel.appURL` | `http://localhost:8000` |

## Installing

From a checkout of the framework:

```bash
cd editors/vscode
npx @vscode/vsce package
code --install-extension cogwheel-0.1.0.vsix
```

## Developing

The logic that doesn't need VS Code is in `lib.js`, tested with
`npm test` (Node's built-in test runner). Open this folder in VS Code and press
F5 to try the extension in a development host.
