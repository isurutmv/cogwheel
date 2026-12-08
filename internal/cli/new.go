package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/internal/ormgen"
	"github.com/isurutmv/cogwheel/skeleton"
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
		{--stack=web : Starter kit: web, htmx (templ + htmx), react or vue (Inertia), or api (JSON + tokens)}
		{--auth : Add login, registration and password reset pages to the web stack (the other stacks include them)}
		{--no-npm : Skip npm install for the react and vue stacks}
		{--framework= : Path to a local Cogwheel checkout to use instead of a published version}
		{--no-git : Do not initialize a git repository}
		{--force : Create the project even if the directory is not empty}`
}

func (*newCommand) Description() string { return "Create a new Cogwheel application" }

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

	stack := strings.ToLower(c.Option("stack"))
	if stack == "" {
		stack = "web"
	}
	if !slices.Contains(skeleton.Stacks, stack) {
		return fmt.Errorf("unknown stack %q (use %s)", c.Option("stack"), strings.Join(skeleton.Stacks, ", "))
	}
	withAuth := stack != "web" || c.Flag("auth")

	framework, err := resolveFramework(c.Option("framework"))
	if err != nil {
		return err
	}

	data := skeleton.Data{
		Name:            title(base),
		Module:          module,
		Package:         packageName(filepath.Base(module)),
		GoVersion:       goVersion,
		CogwheelVersion: foundation.Version,
		Database:        db,
		Stack:           stack,
	}

	c.Println("")
	c.Info("Creating a Cogwheel application in %s", c.Bold(dir))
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
		if withAuth {
			if err := composeStack(dir, module, stack, data); err != nil {
				return err
			}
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

	if stack == "htmx" {
		// templ is a tool of the project (go tool templ); its generated files must
		// exist before go mod tidy can see what the views import.
		if err := step("Adding templ and generating views", func() error {
			if err := run(dir, "go", "get", "-tool", "github.com/a-h/templ/cmd/templ@"+templVersion); err != nil {
				return err
			}
			return run(dir, "go", "tool", "templ", "generate")
		}); err != nil {
			return err
		}
	}

	if err := step("Resolving dependencies (go mod tidy)", func() error {
		return run(dir, "go", "mod", "tidy")
	}); err != nil {
		if framework == "" {
			return fmt.Errorf("%w\n\nCould not download %s. Check your network connection, or use a local checkout:\n  cogwheel new %s --framework=/path/to/cogwheel", err, frameworkModule, name)
		}
		return err
	}

	if err := step("Creating .env with a fresh application key", func() error {
		example, err := os.ReadFile(filepath.Join(dir, ".env.example"))
		if err != nil {
			return err
		}
		env := appKeyLine.ReplaceAllString(string(example), "APP_KEY="+foundation.GenerateKey())
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil { //nolint:gosec // dir is the developer's own argument
			return err
		}
		if db == "sqlite" {
			return nil // tests use a temporary SQLite file
		}
		return os.WriteFile(filepath.Join(dir, ".env.testing"), testingEnv(string(example)), 0o600) //nolint:gosec // the developer's own project
	}); err != nil {
		return err
	}

	npmSkipped := ""
	if stack == "react" || stack == "vue" {
		switch _, err := exec.LookPath("npm"); {
		case c.Flag("no-npm"):
			npmSkipped = "--no-npm"
		case err != nil:
			npmSkipped = "npm isn't installed"
		default:
			if err := step("Installing frontend packages (npm install)", func() error {
				return run(dir, "npm", "install", "--no-audit", "--no-fund")
			}); err != nil {
				return err
			}
		}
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
	if npmSkipped != "" {
		c.Println("    npm install %s", c.Dim("# skipped: "+npmSkipped))
	}
	if db != "sqlite" {
		c.Println("    %s", c.Dim("# create the database and set DB_* in .env"))
	}
	c.Println("    cogwheel migrate")
	c.Println("    cogwheel dev")
	c.Println("")
	switch {
	case stack == "api":
		c.Println("  %s", c.Dim("Then POST /api/register or /api/login for a token, and send it as \"Authorization: Bearer <token>\"."))
		c.Println("")
	case withAuth:
		c.Println("  %s", c.Dim("Then open /register. Verification links are written to the log until mail is set up."))
		c.Println("")
	}
	return nil
}

// templVersion is the templ release the htmx stack is generated and tested with.
const templVersion = "v0.3.1118"

// composeStack adds a starter kit to a freshly rendered skeleton: the parts of
// the make:auth kit it uses, the notes demo, and the stack's own overlay.
func composeStack(dir, module, stack string, data skeleton.Data) error {
	// The make:auth files each stack keeps; the overlays replace the rest.
	var include func(rel string) bool
	switch stack {
	case "htmx":
		include = func(rel string) bool {
			return strings.HasPrefix(rel, "app/http/requests/") || strings.HasPrefix(rel, "tests/") ||
				rel == "routes/auth.go" || rel == "resources/views/partials/auth-nav.html"
		}
	case "react", "vue":
		include = func(rel string) bool {
			return strings.HasPrefix(rel, "app/http/requests/") || rel == "routes/auth.go" ||
				rel == "resources/views/partials/auth-nav.html"
		}
	case "api":
		include = func(rel string) bool { return strings.HasPrefix(rel, "app/http/requests/") }
	}
	if _, _, err := writeAuthKit(dir, module, include, true); err != nil {
		return err
	}
	register := func(file, marker, line string) error {
		ok, err := insertAboveMarker(filepath.Join(dir, filepath.FromSlash(file)), marker, line)
		if err == nil && !ok {
			err = fmt.Errorf("could not register %s in %s", line, file)
		}
		return err
	}
	for _, reg := range authRegistrations {
		if stack == "api" && strings.HasSuffix(reg.file, ".html") {
			continue // no login pages to link to
		}
		if err := register(reg.file, reg.marker, reg.line); err != nil {
			return err
		}
	}
	if stack == "web" {
		return nil
	}

	if _, err := skeleton.RenderStack(dir, "demo", data); err != nil {
		return err
	}
	if err := register("database/migrations/migrations.go", "// cogwheel:migrations",
		`{Name: "2026_01_01_000000_create_notes_table", Migration: CreateNotesTable{}},`); err != nil {
		return err
	}
	if stack != "api" {
		if err := register("routes/web.go", "// cogwheel:routes", "Demo(r)"); err != nil {
			return err
		}
	}
	if stack == "react" || stack == "vue" {
		if _, err := skeleton.RenderStack(dir, "inertia", data); err != nil {
			return err
		}
		if err := register("bootstrap/providers.go", "// cogwheel:providers", "&providers.InertiaServiceProvider{},"); err != nil {
			return err
		}
	}
	_, err := skeleton.RenderStack(dir, stack, data)
	return err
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
			return "", fmt.Errorf("%s is not a Cogwheel checkout (no go.mod for %s)", abs, frameworkModule)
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

// testingEnv makes .env.testing for projects on PostgreSQL or MySQL: the same
// connection as .env.example, with a separate database for tests, which
// RefreshDatabase empties.
func testingEnv(example string) []byte {
	var b strings.Builder
	b.WriteString("# Settings for go test (see docs/testing.md). Tests empty this database:\n")
	b.WriteString("# create it, and never point it at real data.\n")
	for _, line := range strings.Split(example, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "DB_") {
			continue
		}
		if name, ok := strings.CutPrefix(line, "DB_DATABASE="); ok {
			line = "DB_DATABASE=" + name + "_test"
		}
		b.WriteString(line + "\n")
	}
	return []byte(b.String())
}
