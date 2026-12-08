package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/internal/ormgen"
)

// generateModels runs the ORM code generator when the project has app/models.
func (p *project) generateModels() (*ormgen.Result, error) {
	dir := p.path("app", "models")
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil // no models in this project
	}
	return ormgen.Generate(dir)
}

// ---- generate -------------------------------------------------------------------

type generateCommand struct{}

func (*generateCommand) Signature() string {
	return `generate
		{--dir= : The models directory (default app/models)}`
}
func (*generateCommand) Description() string {
	return "Generate typed ORM code for the models in app/models"
}

func (*generateCommand) Handle(c *console.Context) error {
	dir := c.Option("dir")
	if dir == "" {
		p, err := findProject(mustGetwd())
		if err != nil {
			return err
		}
		dir = p.path("app", "models")
	}
	res, err := ormgen.Generate(dir)
	if err != nil {
		return err
	}
	reportGenerated(c, res)
	return nil
}

func reportGenerated(c *console.Context, res *ormgen.Result) {
	if res == nil {
		return
	}
	for _, f := range res.Written {
		c.Println("  %s %s", c.Green("✓"), c.Dim(relToCwd(f)))
	}
	for _, f := range res.Removed {
		c.Println("  %s %s", c.Yellow("✗"), c.Dim(relToCwd(f)+" (removed)"))
	}
	switch {
	case len(res.Models) == 0:
		c.Info("No models found.")
	case len(res.Written) == 0 && len(res.Removed) == 0:
		c.Info("Typed code for %d models is up to date.", len(res.Models))
	default:
		c.Info("Generated typed code for %d models.", len(res.Models))
	}
}

func relToCwd(path string) string {
	if rel, err := filepath.Rel(mustGetwd(), path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}

// ---- make:model -------------------------------------------------------------------

type makeModelCommand struct{}

func (*makeModelCommand) Signature() string {
	return `make:model
		{name : Model name, e.g. Post}
		{--m|migration : Create a migration for the table}
		{--c|controller : Create a controller}
		{--r|resource : Make the controller a resource controller}
		{--api : Make the controller an API resource controller}
		{--f|factory : Create a factory}
		{--s|seeder : Create a seeder}
		{--a|all : Create a migration, factory, seeder and resource controller}
		{--force : Overwrite files that exist}`
}
func (*makeModelCommand) Description() string { return "Create a new model" }

func (*makeModelCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	all := c.Flag("all")
	name, err := generateNamed(c, genSpec{
		kind: "Model", dir: "app/models", stub: "model",
		extra: func(name string) map[string]any { return map[string]any{"Table": snake(plural(name))} },
	}, c.Argument("name"))
	if err != nil {
		return err
	}
	if res, err := p.generateModels(); err != nil {
		c.Warn("The model was created, but generating typed code failed:\n%v", err)
	} else {
		reportGenerated(c, res)
	}
	table := snake(plural(name))
	if all || c.Flag("migration") {
		if err := makeMigration(c, "create_"+table+"_table", table, ""); err != nil {
			return err
		}
	}
	if all || c.Flag("factory") {
		if _, err := generateNamed(c, factorySpec(name), name+"Factory"); err != nil {
			return err
		}
	}
	if all || c.Flag("seeder") {
		if _, err := generateNamed(c, seederSpec(), name+"Seeder"); err != nil {
			return err
		}
	}
	if all || c.Flag("controller") || c.Flag("resource") || c.Flag("api") {
		stub := "controller"
		switch {
		case c.Flag("api"):
			stub = "controller.api"
		case all || c.Flag("resource"):
			stub = "controller.resource"
		}
		_, err := generateNamed(c, genSpec{
			kind: "Controller", dir: "app/http/controllers", suffix: "Controller", nested: true, stub: stub,
			extra: func(n string) map[string]any {
				res, param := resourceNames(n)
				return map[string]any{"Resource": res, "Param": param}
			},
		}, name+"Controller")
		if err != nil {
			return err
		}
	}
	return nil
}

// ---- make:migration -------------------------------------------------------------------

type makeMigrationCommand struct{}

func (*makeMigrationCommand) Signature() string {
	return `make:migration
		{name : Migration name, e.g. create_posts_table or add_slug_to_posts_table}
		{--create= : The table to create}
		{--table= : The table to change}`
}
func (*makeMigrationCommand) Description() string { return "Create a new migration" }

func (*makeMigrationCommand) Handle(c *console.Context) error {
	return makeMigration(c, c.Argument("name"), c.Option("create"), c.Option("table"))
}

var (
	createRe = regexp.MustCompile(`^create_(\w+?)(?:_table)?$`)
	changeRe = regexp.MustCompile(`_(?:to|from|in|on)_(\w+?)(?:_table)?$`)
)

// ---- make:session-table ---------------------------------------------------------

type makeSessionTableCommand struct{}

func (*makeSessionTableCommand) Signature() string { return "make:session-table" }
func (*makeSessionTableCommand) Description() string {
	return "Create a migration for the database session driver"
}
func (*makeSessionTableCommand) Handle(c *console.Context) error {
	return makeMigrationWith(c, "create_sessions_table", "", "", "migration.sessions")
}

// ---- make:cache-table -----------------------------------------------------------

type makeCacheTableCommand struct{}

func (*makeCacheTableCommand) Signature() string { return "make:cache-table" }
func (*makeCacheTableCommand) Description() string {
	return "Create a migration for the database cache driver"
}
func (*makeCacheTableCommand) Handle(c *console.Context) error {
	return makeMigrationWith(c, "create_cache_table", "", "", "migration.cache")
}

// ---- make:queue-table -----------------------------------------------------------

type makeQueueTableCommand struct{}

func (*makeQueueTableCommand) Signature() string { return "make:queue-table" }
func (*makeQueueTableCommand) Description() string {
	return "Create a migration for the database queue driver (jobs, batches, failed jobs)"
}
func (*makeQueueTableCommand) Handle(c *console.Context) error {
	return makeMigrationWith(c, "create_jobs_table", "", "", "migration.queue")
}

// ---- make:notifications-table -----------------------------------------------------

type makeNotificationsTableCommand struct{}

func (*makeNotificationsTableCommand) Signature() string { return "make:notifications-table" }
func (*makeNotificationsTableCommand) Description() string {
	return "Create a migration for the database notification channel"
}
func (*makeNotificationsTableCommand) Handle(c *console.Context) error {
	return makeMigrationWith(c, "create_notifications_table", "", "", "migration.notifications")
}

func makeMigration(c *console.Context, rawName, create, table string) error {
	return makeMigrationWith(c, rawName, create, table, "")
}

func makeMigrationWith(c *console.Context, rawName, create, table, forceStub string) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	name := snake(rawName)
	if name == "" {
		return fmt.Errorf("%q is not a valid migration name", rawName)
	}
	if create == "" && table == "" {
		if m := createRe.FindStringSubmatch(name); m != nil {
			create = m[1]
		} else if m := changeRe.FindStringSubmatch(name); m != nil {
			table = m[1]
		}
	}
	entries, _ := os.ReadDir(p.path("database", "migrations"))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "_"+name+".go") {
			return fmt.Errorf("a migration named %s already exists: %s", name, e.Name())
		}
	}
	stub := "migration.blank"
	switch {
	case forceStub != "":
		stub = forceStub
	case create != "":
		stub = "migration.create"
	case table != "":
		stub = "migration.update"
	}
	// Keep creation order: never reuse or precede an existing timestamp, so
	// migrations generated in the same second still run in the order made.
	at := time.Now()
	for _, e := range entries {
		if len(e.Name()) > 17 {
			if t, err := time.ParseInLocation("2006_01_02_150405", e.Name()[:17], time.Local); err == nil && !t.Before(at.Truncate(time.Second)) {
				at = t.Add(time.Second)
			}
		}
	}
	stamp := at.Format("2006_01_02_150405")
	_, err = generateNamed(c, genSpec{
		kind: "Migration", dir: "database/migrations", stub: stub,
		fileName: func(string) string { return stamp + "_" + name },
		extra: func(string) map[string]any {
			t := create
			if t == "" {
				t = table
			}
			return map[string]any{"Table": t, "Migration": stamp + "_" + name}
		},
		register: &registration{file: "database/migrations/migrations.go", marker: "// cogwheel:migrations",
			lineFn: func(typeName, fileBase string) string {
				return fmt.Sprintf("{Name: %q, Migration: %s{}},", fileBase, typeName)
			}},
	}, name)
	return err
}

// ---- make:seeder / make:factory -----------------------------------------------------------

func seederSpec() genSpec {
	return genSpec{
		kind: "Seeder", dir: "database/seeders", suffix: "Seeder", stub: "seeder",
		register: &registration{file: "database/seeders/seeders.go", marker: "// cogwheel:seeders", line: "%s{},"},
	}
}

func factorySpec(model string) genSpec {
	return genSpec{
		kind: "Factory", dir: "database/factories", suffix: "Factory", stub: "factory",
		extra: func(name string) map[string]any {
			m := model
			if m == "" {
				m = strings.TrimSuffix(name, "Factory")
			}
			return map[string]any{"Model": m}
		},
	}
}

type makeSeederCommand struct{}

func (*makeSeederCommand) Signature() string {
	return `make:seeder
		{name : Seeder name, e.g. PostSeeder}
		{--force : Overwrite the file if it exists}`
}
func (*makeSeederCommand) Description() string { return "Create a new seeder" }
func (*makeSeederCommand) Handle(c *console.Context) error {
	return generate(c, seederSpec())
}

type makeFactoryCommand struct{}

func (*makeFactoryCommand) Signature() string {
	return `make:factory
		{name : Factory name, e.g. PostFactory}
		{--model= : The model it builds (default: the name without "Factory")}
		{--force : Overwrite the file if it exists}`
}
func (*makeFactoryCommand) Description() string { return "Create a new model factory" }
func (*makeFactoryCommand) Handle(c *console.Context) error {
	return generate(c, factorySpec(studly(c.Option("model"))))
}
