// Package commands holds the application's console commands.
package commands

import (
	"math/rand/v2"

	"github.com/isurutmv/cogwheel/console"
)

// Inspire prints a quote: ./app inspire
type Inspire struct{}

// Signature declares the command name, arguments and options.
func (*Inspire) Signature() string { return "inspire" }

// Description is shown in `./app list`.
func (*Inspire) Description() string { return "Display an inspiring quote" }

// Handle runs the command.
func (*Inspire) Handle(c *console.Context) error {
	q := quotes[rand.IntN(len(quotes))] //nolint:gosec // picking a quote, not a secret
	c.Println("")
	c.Println("  %s", c.Bold(q[0]))
	c.Println("  %s", c.Dim("— "+q[1]))
	c.Println("")
	return nil
}

var quotes = [][2]string{
	{"Clear is better than clever.", "Go Proverbs"},
	{"A little copying is better than a little dependency.", "Go Proverbs"},
	{"Errors are values.", "Go Proverbs"},
	{"Make the zero value useful.", "Go Proverbs"},
	{"Simplicity is prerequisite for reliability.", "Edsger W. Dijkstra"},
	{"Make it work, make it right, make it fast.", "Kent Beck"},
}
