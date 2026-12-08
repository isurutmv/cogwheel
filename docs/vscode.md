# VS Code

The Cogwheel extension for VS Code lives in
[`editors/vscode`](../editors/vscode). It adds:

- **Cogwheel: Go to Route**: search the routes by path, name or handler and jump
  to the handler. The list comes from `route:list --json`, so groups, prefixes
  and versions are as your code registers them.
- **Links** from names to files: view names in `c.View`, `c.ViewStatus`,
  `c.ViewBlock`, `htmx.View`, mail `View:`, `{{template}}` and `{{extends}}`;
  Inertia page names in `inertia.Render`; route names in `c.RedirectRoute`,
  `router.URL` and `{{route}}` (to the handler).
- **Hovers** on route names with their method and path.
- **Cogwheel: Open Dashboard** for the [dev dashboard](dashboard.md).
- **Snippets** for actions, requests, routes, migrations, jobs and tests in Go,
  and pages, forms and loops in templates.

Install it from a checkout:

```bash
cd editors/vscode
npx @vscode/vsce package
code --install-extension cogwheel-0.1.0.vsix
```

`route:list --json` includes each handler's `File` and `Line` for editor
tooling; handlers given as method values (`ctl.Index`) have none, as Go
generates their wrapper, so the extension finds them by name.
