package openapi

import (
	"os"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/http"
)

// Commands returns openapi:export, which writes the document for the routes
// of r.
func Commands(r *http.Router, cfg Config) []console.Command {
	return []console.Command{&exportCommand{r: r, cfg: cfg}}
}

type exportCommand struct {
	r   *http.Router
	cfg Config
}

func (*exportCommand) Signature() string {
	return `openapi:export
		{--output= : Write to this file instead of standard output}`
}

func (*exportCommand) Description() string {
	return "Write the OpenAPI description of the API routes"
}

func (cmd *exportCommand) Handle(c *console.Context) error {
	raw, err := Generate(cmd.r, cmd.cfg).JSON()
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if out := c.Option("output"); out != "" {
		if err := os.WriteFile(out, raw, 0o644); err != nil { //nolint:gosec // a file the developer named
			return err
		}
		c.Info("OpenAPI document written to %s.", c.Bold(out))
		return nil
	}
	_, err = c.Writer().Write(raw)
	return err
}
