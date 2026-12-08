# Packages

A Cogwheel package is a Go module that ships a service provider, plus whatever it
wants to put in your project (configuration, migrations, environment keys).

## Using packages

```bash
cogwheel install github.com/acme/cogwheel-stripe        # latest version
cogwheel install github.com/acme/cogwheel-stripe@v1.4.0
cogwheel install ../cogwheel-stripe                      # a local checkout, while developing it
```

`install` adds the module to `go.mod`, registers its providers in
`bootstrap/providers.go`, copies the files it publishes (keeping yours unless
`--force`), publishes and registers its migrations, adds its environment keys to
`.env.example` and `.env`, and prints its notes. Run `cogwheel migrate` if it added
migrations.

```bash
cogwheel uninstall github.com/acme/cogwheel-stripe
```

unregisters its providers and removes it from `go.mod`. Files it published are
yours from then on, so they stay.

## Writing a package

A provider is a type with a `Register` method; it may also have `Boot`,
`Commands` and `Shutdown`:

```go
package stripe

type ServiceProvider struct{}

// Register binds services and registers routes.
func (ServiceProvider) Register(app *foundation.Application) error {
	client := NewClient(env.String("STRIPE_KEY", ""))
	container.Instance(app.Container(), client)
	app.Router().Post("/stripe/webhook", WebhookHandler(client)).Name("stripe.webhook")
	return nil
}

// Boot runs after every provider is registered (other services exist).
func (ServiceProvider) Boot(app *foundation.Application) error { return nil }

// Commands adds console commands.
func (ServiceProvider) Commands(app *foundation.Application) []console.Command {
	return []console.Command{&syncCommand{}}
}

// Shutdown runs when the app stops.
func (ServiceProvider) Shutdown(ctx context.Context) error { return nil }
```

Without a manifest, `cogwheel install` registers every exported type in the
module's root package whose name ends in `ServiceProvider` and that has a
`Register` method. To say more, add a `cogwheel.json` at the module root:

```json
{
  "providers": ["ServiceProvider", "webhooks.ServiceProvider"],
  "publish": {"stubs/config.go.tmpl": "config/stripe.go"},
  "migrations": ["stubs/create_charges_table.go.tmpl"],
  "env": {"STRIPE_KEY": "", "STRIPE_WEBHOOK_SECRET": ""},
  "notes": "Set STRIPE_KEY in .env, then run cogwheel migrate."
}
```

| Key | |
|---|---|
| `providers` | types in the root package, or `sub/package.Type` |
| `publish` | files to copy into the project; `.tmpl` files are templates with `[[.Module]]`, `[[.Name]]` and `[[.Package]]` |
| `migrations` | migration files for `database/migrations`: each gets a timestamp and is registered, once |
| `env` | environment keys and their defaults |
| `notes` | what to do next, printed after installing |

Publish configuration as a Go file in the project's `config` package, so users
can change it, and have your provider accept options rather than read files.

Test your package with [`apptest`](testing.md) and a small app built with
`foundation.New`, as the framework's own packages do. Version it with semver
tags, and follow the framework's [stability policy](stability.md) for your
own API.
