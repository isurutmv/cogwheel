# Console commands

Every Cogwheel application is also a command-line tool: `./app <command>` (or
`cogwheel <command>` inside the project). Commands are Go types with a Laravel-style
signature.

```bash
cogwheel make:command SendReports
```

```go
package commands

import "github.com/isurutmv/cogwheel/console"

type SendReports struct{}

func (*SendReports) Signature() string {
	return `reports:send
		{period : daily or weekly}
		{recipients* : Email addresses}
		{--Q|queue=default : Queue to use}
		{--dry-run : Show what would be sent}`
}

func (*SendReports) Description() string { return "Email the latest reports" }

func (*SendReports) Handle(c *console.Context) error {
	if c.Flag("dry-run") {
		c.Warn("Dry run: nothing will be sent.")
	}
	for _, to := range c.Arguments("recipients") {
		c.Info("Sending %s report to %s on %s", c.Argument("period"), to, c.Option("queue"))
	}
	return nil
}
```

```bash
./app reports:send weekly ada@example.com grace@example.com -Q high --dry-run
./app reports:send --help
```

Register commands in `bootstrap/commands.go` (`make:command` does it for you), or
with `app.WithCommands(...)`.

## Signatures

The first word is the command name. Then:

| Syntax | Meaning |
|---|---|
| `{user}` | required argument |
| `{user?}` | optional argument |
| `{user=guest}` | optional argument with a default |
| `{users*}` | one or more values (must be last) |
| `{users?*}` | zero or more values |
| `{--force}` | boolean option |
| `{--queue=}` | option that takes a value |
| `{--queue=default}` | option with a default |
| `{--id=*}` | option that can be repeated: `--id=1 --id=2` |
| `{--Q\|queue=}` | option with a one-letter shortcut: `-Q high` |
| `{--f\|force}` | flag with a shortcut; shortcuts of flags combine: `-mfc` is `-m -f -c` |
| `{user : The user ID}` | description, shown in `--help` |

Options accept `--queue=high`, `--queue high`, `-Q high` and `-Q=high`. `--` ends
option parsing. Invalid signatures panic when the command is registered.

## Reading input

| Method | Returns |
|---|---|
| `c.Argument("user")` | an argument (first value for array arguments) |
| `c.Arguments("users")` | all values of an array argument |
| `c.Option("queue")` | an option's value or default |
| `c.Options("id")` | all values of a repeatable option |
| `c.Flag("force")` | whether a boolean option was given |
| `c.OptionInt("limit", 10)` | an option as an int |

## Output

`c` embeds an output writer. Colors appear only on a terminal, and `--no-ansi` or
`NO_COLOR` turns them off.

```go
c.Info("Imported %d users", n)        //  INFO  Imported 3 users
c.Success("All done")                 //  DONE  All done
c.Warn("Disk almost full")            //  WARN  ...
c.Error("Something failed")           //  ERROR ...
c.Println("plain %s", "text")
c.Println("%s and %s", c.Green("green"), c.Bold("bold"))
c.Table([]string{"ID", "Email"}, [][]string{{"1", "ada@example.com"}})
c.Dotted("Cache", c.Green("OK"), 60)  // Cache ....................... OK
```

## Prompts

```go
name := c.Ask("What is your name?", "guest")
if c.Confirm("Delete all reports?", false) { ... }
env := c.Choice("Environment?", []string{"local", "staging", "production"}, 0)
```

With `--no-interaction` (`-n`), or when there is no input, prompts return their
defaults, so commands also work in scripts and CI.

## Errors and exit codes

Returning an error prints it and exits with status 1. `return console.Exit(3)` exits
with a specific status without printing anything. When the user presses Ctrl+C,
`c.Context()` is cancelled; pass it to long-running work.

## Services in commands

The application boots (providers registered and booted) before your command runs,
so services are available from the container:

```go
func (*SendReports) Handle(c *console.Context) error {
	mailer := container.MustMake[*mail.Mailer](c.Container())
	...
}
```

## Small commands without a type

```go
app.WithCommands(console.Func("cache:warm", "Warm the cache", func(c *console.Context) error {
	return warm(c.Context())
}))
```
