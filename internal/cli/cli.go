// Package cli implements the global `cogwheel` command: project scaffolding,
// generators, the development server and production builds. Commands it does not
// know are passed to the current project's own binary, so `cogwheel route:list`
// works like `php artisan route:list`.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/foundation"
)

// Main runs the CLI with args (without the program name) and returns the exit code.
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return newApp().Run(ctx, args)
}

func newApp() *console.Application {
	app := console.NewApplication("Cogwheel", foundation.Version)
	app.Add(
		&newCommand{},
		&devCommand{},
		&buildCommand{},
		&makeControllerCommand{},
		&makeMiddlewareCommand{},
		&makeRequestCommand{},
		&makeTestCommand{},
		&makeResourceCommand{},
		&makeDockerCommand{},
		&installCommand{},
		&uninstallCommand{},
		&makeSystemdCommand{},
		&makePolicyCommand{},
		&makeAuthCommand{},
		&makeProviderCommand{},
		&makeCommandCommand{},
		&makeJobCommand{},
		&makeEventCommand{},
		&makeListenerCommand{},
		&makeNotificationCommand{},
		&makeModelCommand{},
		&makeMigrationCommand{},
		&makeSeederCommand{},
		&makeFactoryCommand{},
		&makeSessionTableCommand{},
		&makeCacheTableCommand{},
		&makeQueueTableCommand{},
		&makeNotificationsTableCommand{},
		&makeViewCommand{},
		&generateCommand{},
	)
	app.Fallback = runProjectCommand
	return app
}

// runProjectCommand forwards unknown commands to the project in the current
// directory: it compiles ./cmd/app (cached by the Go toolchain) and runs it.
func runProjectCommand(ctx context.Context, args []string) (int, bool) {
	p, err := findProject(mustGetwd())
	if err != nil {
		return 0, false
	}
	if _, err := p.generateTempl(ctx); err != nil && !errors.Is(err, errNoTempl) {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1, true
	}
	if _, err := p.generateModels(); err != nil {
		fmt.Fprintf(os.Stderr, "cogwheel generate: %v\n", err)
		return 1, true
	}
	bin := p.devBin("console")
	if out, err := p.goBuild(ctx, bin); err != nil {
		os.Stderr.Write(out)
		return 1, true
	}
	cmd := exec.Command(bin, args...) //nolint:noctx // the child handles Ctrl+C itself
	cmd.Dir = p.root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), true
		}
		os.Stderr.WriteString(err.Error() + "\n")
		return 1, true
	}
	return 0, true
}
