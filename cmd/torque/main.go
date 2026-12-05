// Command torque is the Torque framework CLI.
//
//	go install github.com/isurutmv/torque/cmd/torque@latest
//
//	torque new blog        # create an application
//	torque dev             # run it with hot reload
//	torque make:controller PostController --resource
//	torque build           # production binary
package main

import (
	"os"

	"github.com/isurutmv/torque/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
