package bootstrap

import (
	"github.com/isurutmv/cogwheel/console"

	"github.com/isurutmv/cogwheel/examples/blog/app/console/commands"
)

// Commands lists the application's console commands, run as `./app <name>`.
// `cogwheel make:command` adds new commands here.
func Commands() []console.Command {
	return []console.Command{
		&commands.Inspire{},
		&commands.CreateToken{},
		&commands.DailyReport{},
		&commands.MakeAdmin{},
		// cogwheel:commands
	}
}
