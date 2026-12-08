package console

import (
	"bufio"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/isurutmv/cogwheel/container"
)

// Context is passed to a command's Handle method. It gives access to arguments and
// options, output helpers (embedded *Output) and interactive prompts.
type Context struct {
	*Output
	ctx           context.Context
	app           *Application
	in            *input
	stderr        *Output
	reader        *bufio.Reader
	noInteraction bool
}

// Context returns a context that is cancelled on Ctrl+C or SIGTERM.
func (c *Context) Context() context.Context { return c.ctx }

// Container returns the application's service container (nil when none was set).
func (c *Context) Container() *container.Container { return c.app.container }

// Stderr returns the error output.
func (c *Context) Stderr() *Output { return c.stderr }

// Argument returns an argument's value ("" when an optional argument is absent).
// For array arguments it returns the first value.
func (c *Context) Argument(name string) string {
	if v := c.in.args[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// Arguments returns all values of an array argument.
func (c *Context) Arguments(name string) []string { return c.in.args[name] }

// Option returns an option's value, its default, or "".
func (c *Context) Option(name string) string {
	if v := c.in.opts[name]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}

// Options returns all values of a repeatable option.
func (c *Context) Options(name string) []string { return c.in.opts[name] }

// Flag reports whether a boolean option was given.
func (c *Context) Flag(name string) bool {
	return c.Option(name) == "true"
}

// OptionInt returns an option parsed as an int, or def.
func (c *Context) OptionInt(name string, def int) int {
	if n, err := strconv.Atoi(c.Option(name)); err == nil {
		return n
	}
	return def
}

// Interactive reports whether prompts will ask the user (false with --no-interaction).
func (c *Context) Interactive() bool { return !c.noInteraction }

func (c *Context) readLine() (string, bool) {
	if c.noInteraction {
		return "", false
	}
	line, err := c.reader.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	return strings.TrimSpace(line), true
}

// Ask prompts for a line of text, returning def when the answer is empty or input
// is not available.
func (c *Context) Ask(question, def string) string {
	prompt := " " + c.Green(question)
	if def != "" {
		prompt += c.Yellow(" [" + def + "]")
	}
	c.Printf("%s\n > ", prompt)
	answer, ok := c.readLine()
	if !ok {
		c.Println("")
	}
	if answer == "" {
		return def
	}
	return answer
}

// Confirm asks a yes/no question.
func (c *Context) Confirm(question string, def bool) bool {
	hint := "yes/no"
	defText := "no"
	if def {
		defText = "yes"
	}
	for {
		c.Printf(" %s %s %s\n > ", c.Green(question), c.Dim("("+hint+")"), c.Yellow("["+defText+"]"))
		answer, ok := c.readLine()
		if !ok {
			c.Println("")
			return def
		}
		switch strings.ToLower(answer) {
		case "":
			return def
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
		c.Println("  %s", c.Red("Please answer yes or no."))
	}
}

// Choice asks the user to pick one of options and returns it. def is the index of
// the default option.
func (c *Context) Choice(question string, options []string, def int) string {
	if len(options) == 0 {
		return ""
	}
	if def < 0 || def >= len(options) {
		def = 0
	}
	for {
		c.Printf(" %s %s\n", c.Green(question), c.Yellow("["+options[def]+"]"))
		for i, opt := range options {
			c.Println("  [%s] %s", c.Yellow(strconv.Itoa(i)), opt)
		}
		c.Printf(" > ")
		answer, ok := c.readLine()
		if !ok {
			c.Println("")
			return options[def]
		}
		if answer == "" {
			return options[def]
		}
		if n, err := strconv.Atoi(answer); err == nil && n >= 0 && n < len(options) {
			return options[n]
		}
		for _, opt := range options {
			if strings.EqualFold(opt, answer) {
				return opt
			}
		}
		c.Println("  %s", c.Red(fmt.Sprintf("Value %q is invalid.", answer)))
	}
}
