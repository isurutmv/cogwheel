// Command app is the entry point of Blog. The same binary serves HTTP and
// runs console commands:
//
//	go run ./cmd/app serve
//	go run ./cmd/app route:list
//	go run ./cmd/app list
package main

import (
	"os"

	"github.com/isurutmv/torque/env"

	"github.com/isurutmv/torque/examples/blog/bootstrap"
)

func main() {
	_ = env.Load() // .env is optional; real environment variables always win
	os.Exit(bootstrap.App().Execute(os.Args[1:]))
}
