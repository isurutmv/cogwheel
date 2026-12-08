package bootstrap

import (
	"github.com/isurutmv/torque/console"

	"github.com/isurutmv/torque/examples/blog/app/console/commands"
)

// Commands lists the application's console commands, run as `./app <name>`.
// `torque make:command` adds new commands here.
func Commands() []console.Command {
	return []console.Command{
		&commands.Inspire{},
		&commands.CreateToken{},
		&commands.DailyReport{},
		&commands.MakeAdmin{},
		// torque:commands
	}
}
