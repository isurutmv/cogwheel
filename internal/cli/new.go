package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/isurutmv/torque/console"
	"github.com/isurutmv/torque/foundation"
	"github.com/isurutmv/torque/internal/ormgen"
	"github.com/isurutmv/torque/skeleton"
)

const goVersion = "1.25"

// appKeyLine matches an empty APP_KEY line, with LF or CRLF endings.
var appKeyLine = regexp.MustCompile(`(?m)^APP_KEY=$`)

type newCommand struct{}

func (*newCommand) Signature() string {
	return `new
		{name : Directory to create; its name is also the default module path}
		{--module= : Go module path, e.g. github.com/you/blog}
		{--database=sqlite : Default database: sqlite, postgres or mysql}
		{--framework= : Path to a local Torque checkout to use instead of a published version}
		{--no-git : Do not initialize a git repository}
		{--force : Create the project even if the directory is not empty}`
}

func (*newCommand) Description() string { return "Create a new Torque application" }

func (*newCommand) Handle(c *console.Context) error {
	start := time.Now()
	name := c.Argument("name")
	dir, err := filepath.Abs(name)
	if err != nil {
		return err
	}
	base := filepath.Base(dir)

	module := c.Option("module")
	if module == "" {
		module = strings.ToLower(strings.ReplaceAll(base, " ", "-"))
	}
	if !validModulePath(module) {
		return fmt.Errorf("%q is not a valid Go module path; pass one with --module=github.com/you/%s", module, kebab(base))
	}

	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 && !c.Flag("force") {
		return fmt.Errorf("%s already exists and is not empty (use --force to create the project anyway)", dir)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	db := strings.ToLower(c.Option("database"))
	switch db {
	case "", "sqlite", "sqlite3":
		db = "sqlite"
	case "postgres", "postgresql", "pgsql", "pg":
		db = "postgres"
	case "mysql", "mariadb":
		db = "mysql"
	default:
		return fmt.Errorf("unsupported database %q (use sqlite, postgres or mysql)", c.Option("database"))
	}

	framework, err := resolveFramework(c.Option("framework"))
	if err != nil {
		return err
	}

	data := skeleton.Data{
		Name:          title(base),
		Module:        module,
		Package:       packageName(filepath.Base(module)),
		GoVersion:     goVersion,
		TorqueVersion: foundation.Version,
		Database:      db,
	}

	c.Println("")
	c.Info("Creating a Torque application in %s", c.Bold(dir))
	c.Println("")

	width := min(console.TerminalWidth(), 80)
	step := func(label string, fn func() error) error {
		t := time.Now()
		if err := fn(); err != nil {
			c.Dotted(label, c.Red("FAIL"), width)
			return err
		}
		c.Dotted(label, c.Dim(time.Since(t).Round(time.Millisecond).String())+" "+c.Green("DONE"), width)
		return nil
	}

	if err := step("Copying application skeleton", func() error {
		if _, err := skeleton.Render(dir, data); err != nil {
			return err
		}
		_, err := ormgen.Generate(filepath.Join(dir, "app", "models"))
		return err
	}); err != nil {
		return err
	}

	if err := step("Writing go.mod", func() error {
		goMod := fmt.Sprintf("module %s\n\ngo %s\n", module, goVersion)
		// A local checkout is wired in with a replace directive. Otherwise pin the
		// version this CLI came from, or leave it to `go mod tidy` to pick the latest.
		if require := frameworkVersion(); framework != "" || require != "" {
			if framework != "" {
				require = "v0.0.0"
			}
			goMod += fmt.Sprintf("\nrequire %s %s\n", frameworkModule, require)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
			return err
		}
		if framework != "" {
			return run(dir, "go", "mod", "edit", "-replace="+frameworkModule+"="+framework)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := step("Resolving dependencies (go mod tidy)", func() error {
		return run(dir, "go", "mod", "tidy")
	}); err != nil {
		if framework == "" {
			return fmt.Errorf("%w\n\nCould not download %s. Check your network connection, or use a local checkout:\n  torque new %s --framework=/path/to/torque", err, frameworkModule, name)
		}
		return err
	}

	if err := step("Creating .env with a fresh application key", func() error {
		example, err := os.ReadFile(filepath.Join(dir, ".env.example"))
		if err != nil {
			return err
		}
		env := appKeyLine.ReplaceAllString(string(example), "APP_KEY="+foundation.GenerateKey())
		return os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600) //nolint:gosec // dir is the developer's own argument
	}); err != nil {
		return err
	}

	if !c.Flag("no-git") {
		if _, err := exec.LookPath("git"); err == nil {
			if err := step("Initializing git repository", func() error {
				if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
					return nil
				}
				return run(dir, "git", "init", "-q")
			}); err != nil {
				return err
			}
		}
	}

	c.Println("")
	if framework != "" {
		c.Println("  %s %s", c.Dim("Using the local framework at"), framework)
	}
	c.Success("Application ready in %s. Build something great!", time.Since(start).Round(10*time.Millisecond))
	c.Println("")
	rel, err := filepath.Rel(mustGetwd(), dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = dir
	}
	c.Println("  %s", c.Dim("Next steps:"))
	c.Println("")
	c.Println("    cd %s", quoteIfNeeded(rel))
	if db != "sqlite" {
		c.Println("    %s", c.Dim("# create the database and set DB_* in .env"))
	}
	c.Println("    torque migrate")
	c.Println("    torque dev")
	c.Println("")
	return nil
}

// resolveFramework returns an absolute path to a local framework checkout, or ""
// to use the published module.
func resolveFramework(flag string) (string, error) {
	if flag != "" {
		abs, err := filepath.Abs(flag)
		if err != nil {
			return "", err
		}
		if !isFrameworkCheckout(abs) {
			return "", fmt.Errorf("%s is not a Torque checkout (no go.mod for %s)", abs, frameworkModule)
		}
		return abs, nil
	}
	return frameworkSourceRoot(), nil
}

// run executes a command in dir, returning its output as the error on failure.
func run(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...) //nolint:noctx // short setup commands; Ctrl+C reaches them directly
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func mustGetwd() string {
	wd, _ := os.Getwd()
	return wd
}

func quoteIfNeeded(s string) string {
	if strings.ContainsAny(s, " \t'\"") {
		return fmt.Sprintf("%q", s)
	}
	return s
}
