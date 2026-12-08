// Package console is Cogwheel's command-line framework, used both by the `cogwheel`
// CLI and by every application's own binary (the Artisan equivalent).
//
// A command declares its interface with a Laravel-style signature:
//
//	type SendEmails struct{}
//
//	func (SendEmails) Signature() string {
//		return `mail:send {user : The ID of the user} {--queue=default : The queue to use}`
//	}
//
//	func (SendEmails) Description() string { return "Send the welcome email to a user" }
//
//	func (SendEmails) Handle(c *console.Context) error {
//		c.Info("Sending to user %s on %s", c.Argument("user"), c.Option("queue"))
//		return nil
//	}
//
// Running it: `./app mail:send 42 --queue=high`.
package console

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/isurutmv/cogwheel/container"
)

// Command is a console command.
type Command interface {
	// Signature declares the name, arguments and options. See the package docs.
	Signature() string
	// Description is a one-line summary shown in command lists.
	Description() string
	// Handle runs the command. Returning an error prints it and exits with status 1.
	Handle(c *Context) error
}

// Hidden can be implemented by commands that should not appear in `list`.
type Hidden interface {
	Hidden() bool
}

// Func builds a command from a function, for small commands that don't need a type.
func Func(signature, description string, handle func(c *Context) error) Command {
	return funcCommand{signature, description, handle}
}

type funcCommand struct {
	sig, desc string
	handle    func(c *Context) error
}

func (f funcCommand) Signature() string       { return f.sig }
func (f funcCommand) Description() string     { return f.desc }
func (f funcCommand) Handle(c *Context) error { return f.handle(c) }

// ExitError ends a command with a specific exit status, without printing anything.
type ExitError struct{ Code int }

func (e ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// Exit returns an error that makes the command exit with code.
func Exit(code int) error { return ExitError{Code: code} }

// Application holds commands and dispatches command lines to them.
type Application struct {
	Name    string
	Version string
	// Fallback runs when no command matches. It reports whether it handled args.
	Fallback func(ctx context.Context, args []string) (code int, handled bool)
	// Before runs before every command except list and help. Applications use it
	// to boot lazily.
	Before func(cmd Command) error

	in        io.Reader
	out       *Output
	errOut    *Output
	container *container.Container
	commands  map[string]*entry
}

type entry struct {
	cmd Command
	sig *signature
}

// NewApplication returns an application writing to stdout/stderr and reading stdin.
func NewApplication(name, version string) *Application {
	return &Application{
		Name:     name,
		Version:  version,
		in:       os.Stdin,
		out:      NewOutput(os.Stdout),
		errOut:   NewOutput(os.Stderr),
		commands: map[string]*entry{},
	}
}

// SetIO replaces stdin, stdout and stderr (useful in tests).
func (a *Application) SetIO(in io.Reader, out, errOut io.Writer) {
	a.in, a.out, a.errOut = in, NewOutput(out), NewOutput(errOut)
}

// SetContainer makes a service container available to commands via Context.Container.
func (a *Application) SetContainer(c *container.Container) { a.container = c }

// Add registers commands. Invalid signatures and duplicate names panic, so mistakes
// surface immediately.
func (a *Application) Add(cmds ...Command) {
	for _, cmd := range cmds {
		sig, err := parseSignature(cmd.Signature())
		if err != nil {
			panic("console: " + err.Error())
		}
		if _, dup := a.commands[sig.name]; dup {
			panic(fmt.Sprintf("console: command %q is already registered", sig.name))
		}
		a.commands[sig.name] = &entry{cmd: cmd, sig: sig}
	}
}

// Has reports whether a command is registered.
func (a *Application) Has(name string) bool {
	_, ok := a.commands[name]
	return ok
}

// Run dispatches args (without the program name) and returns the exit status.
func (a *Application) Run(ctx context.Context, args []string) int {
	args, noAnsi := extractFlag(args, "--no-ansi")
	args, noInteraction := extractFlag(args, "--no-interaction", "-n")
	if noAnsi {
		a.out.SetColor(false)
		a.errOut.SetColor(false)
	}

	if len(args) == 0 || args[0] == "list" {
		namespace := ""
		if len(args) > 1 {
			namespace = args[1]
		}
		a.printList(namespace)
		return 0
	}
	switch args[0] {
	case "--version", "-V":
		a.out.Println("%s %s", a.Name, a.Version)
		return 0
	case "help", "--help", "-h":
		if len(args) > 1 {
			if e, ok := a.commands[args[1]]; ok {
				a.printHelp(e)
				return 0
			}
			return a.notFound(args[1])
		}
		a.printList("")
		return 0
	}

	e, ok := a.commands[args[0]]
	if !ok {
		if a.Fallback != nil {
			if code, handled := a.Fallback(ctx, args); handled {
				return code
			}
		}
		return a.notFound(args[0])
	}

	in, err := e.sig.parse(args[1:])
	if err != nil {
		a.errOut.Error("%s", capitalize(err.Error())+".")
		a.errOut.Println("  %s %s", a.errOut.Dim("Usage:"), e.sig.synopsis())
		return 1
	}
	if in.help {
		a.printHelp(e)
		return 0
	}
	if a.Before != nil {
		if err := a.Before(e.cmd); err != nil {
			a.errOut.Error("%v", err)
			return 1
		}
	}

	c := &Context{
		ctx:           ctx,
		app:           a,
		in:            in,
		Output:        a.out,
		stderr:        a.errOut,
		reader:        bufio.NewReader(a.in),
		noInteraction: noInteraction,
	}
	if err := e.cmd.Handle(c); err != nil {
		var exit ExitError
		if errors.As(err, &exit) {
			return exit.Code
		}
		if errors.Is(err, context.Canceled) {
			return 130
		}
		a.errOut.Error("%v", err)
		return 1
	}
	return 0
}

func extractFlag(args []string, names ...string) ([]string, bool) {
	found := false
	out := args[:0:0]
	for i, arg := range args {
		if arg == "--" {
			out = append(out, args[i:]...)
			break
		}
		if slices.Contains(names, arg) {
			found = true
			continue
		}
		out = append(out, arg)
	}
	return out, found
}

func (a *Application) notFound(name string) int {
	a.errOut.Error("Command %q is not defined.", name)
	if s := a.suggest(name); len(s) > 0 {
		a.errOut.Println("  Did you mean one of these?")
		for _, n := range s {
			a.errOut.Println("    %s", a.errOut.Green(n))
		}
	}
	return 1
}

func (a *Application) suggest(name string) []string {
	var out []string
	for n := range a.commands {
		if strings.HasPrefix(n, name) || strings.Contains(n, name) || levenshtein(n, name) <= 2 {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func (a *Application) visible() []*entry {
	var list []*entry
	for _, e := range a.commands {
		if h, ok := e.cmd.(Hidden); ok && h.Hidden() {
			continue
		}
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool {
		ni, nj := list[i].sig.name, list[j].sig.name
		gi, gj := strings.Contains(ni, ":"), strings.Contains(nj, ":")
		if gi != gj {
			return !gi // un-namespaced commands first, like Artisan
		}
		return ni < nj
	})
	return list
}

func (a *Application) printList(namespace string) {
	o := a.out
	o.Println("%s %s", a.Name, o.Green(a.Version))
	o.Println("")
	o.Println("%s", o.Yellow("Usage:"))
	o.Println("  command [options] [arguments]")
	o.Println("")
	o.Println("%s", o.Yellow("Options:"))
	o.Println("  %s       Display help for the given command", o.Green("-h, --help"))
	o.Println("  %s    Display the application version", o.Green("-V, --version"))
	o.Println("  %s        Disable colored output", o.Green("--no-ansi"))
	o.Println("  %s  Do not ask any interactive question", o.Green("-n, --no-interaction"))
	o.Println("")
	if namespace == "" {
		o.Println("%s", o.Yellow("Available commands:"))
	} else {
		o.Println("%s", o.Yellow("Available commands for the \""+namespace+"\" namespace:"))
	}

	cmds := a.visible()
	width := 0
	for _, e := range cmds {
		width = max(width, len(e.sig.name))
	}
	group := ""
	for _, e := range cmds {
		ns, _, hasNS := strings.Cut(e.sig.name, ":")
		if namespace != "" && ns != namespace {
			continue
		}
		if hasNS && ns != group && namespace == "" {
			group = ns
			o.Println(" %s", o.Yellow(ns))
		}
		o.Println("  %s%s  %s", o.Green(e.sig.name), strings.Repeat(" ", width-len(e.sig.name)), e.cmd.Description())
	}
}

func (a *Application) printHelp(e *entry) {
	o := a.out
	o.Println("%s", o.Yellow("Description:"))
	o.Println("  %s", e.cmd.Description())
	o.Println("")
	o.Println("%s", o.Yellow("Usage:"))
	o.Println("  %s", e.sig.synopsis())

	type row struct{ left, desc string }
	var args, opts []row
	for _, ar := range e.sig.args {
		desc := ar.description
		if ar.def != "" {
			desc += o.Yellow(fmt.Sprintf(" [default: %q]", ar.def))
		}
		args = append(args, row{ar.name, desc})
	}
	for _, op := range e.sig.opts {
		left := "    --" + op.name
		if op.short != "" {
			left = "-" + op.short + ", --" + op.name
		}
		if op.takesValue {
			left += "=" + strings.ToUpper(strings.ReplaceAll(op.name, "-", "_"))
		}
		desc := op.description
		if op.def != "" {
			desc += o.Yellow(fmt.Sprintf(" [default: %q]", op.def))
		}
		if op.array {
			desc += o.Yellow(" (multiple values allowed)")
		}
		opts = append(opts, row{left, desc})
	}
	opts = append(opts, row{"-h, --help", "Display help for this command"})

	width := 0
	for _, r := range append(slices.Clone(args), opts...) {
		width = max(width, len(r.left))
	}
	if len(args) > 0 {
		o.Println("")
		o.Println("%s", o.Yellow("Arguments:"))
		for _, r := range args {
			o.Println("  %s%s  %s", o.Green(r.left), strings.Repeat(" ", width-len(r.left)), r.desc)
		}
	}
	o.Println("")
	o.Println("%s", o.Yellow("Options:"))
	for _, r := range opts {
		o.Println("  %s%s  %s", o.Green(r.left), strings.Repeat(" ", width-len(r.left)), r.desc)
	}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
