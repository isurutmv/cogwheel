// Command cogwheel is the Cogwheel framework CLI.
//
//	go install github.com/isurutmv/cogwheel/cmd/cogwheel@latest
//
//	cogwheel new blog        # create an application
//	cogwheel dev             # run it with hot reload
//	cogwheel make:controller PostController --resource
//	cogwheel build           # production binary
package main

import (
	"os"

	"github.com/isurutmv/cogwheel/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
