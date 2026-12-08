package migrate

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/schema"
	"github.com/isurutmv/cogwheel/database/seed"
)

// CommandOptions wires the database console commands to an application.
type CommandOptions struct {
	// DB returns the connection to work on. It is called when a command runs,
	// after the application has booted.
	DB func() (*database.DB, error)
	// Migrations to run.
	Migrations []Entry
	// Seeders available to db:seed. DatabaseSeeder runs by default.
	Seeders []seed.Seeder
	// Production reports whether destructive commands need --force.
	Production func() bool
	// Table records which migrations ran (default "migrations").
	Table string
}

// Commands returns migrate, migrate:rollback, migrate:reset, migrate:refresh,
// migrate:fresh, migrate:status, db:seed, db:wipe and db:show.
func Commands(o CommandOptions) []console.Command {
	return []console.Command{
		&migrateCmd{o}, &rollbackCmd{o}, &resetCmd{o}, &refreshCmd{o}, &freshCmd{o},
		&statusCmd{o}, &seedCmd{o}, &wipeCmd{o}, &showCmd{o},
	}
}

func (o CommandOptions) migrator(c *console.Context) (*Migrator, *database.DB, error) {
	if o.DB == nil {
		return nil, nil, errors.New("migrate: no database configured")
	}
	db, err := o.DB()
	if err != nil {
		return nil, nil, err
	}
	opts := []Option{OnEvent(func(ev Event) { printEvent(c, ev) })}
	if o.Table != "" {
		opts = append(opts, WithTable(o.Table))
	}
	return New(db, o.Migrations, opts...), db, nil
}

// confirm guards destructive commands in production.
func (o CommandOptions) confirm(c *console.Context) error {
	if o.Production == nil || !o.Production() || c.Flag("force") {
		return nil
	}
	c.Warn("The application is in production.")
	if !c.Interactive() || !c.Confirm("Are you sure you want to run this command?", false) {
		return errors.New("command cancelled (pass --force to run it in production)")
	}
	return nil
}

func printEvent(c *console.Context, ev Event) {
	if ev.SQL != nil {
		c.Println("  %s", c.Bold(ev.Name))
		for _, s := range ev.SQL {
			c.Println("  %s", c.Dim("⇂ "+s))
		}
		return
	}
	c.Dotted(ev.Name, c.Dim(formatDuration(ev.Duration))+" "+c.Green("DONE"), 80)
}

func formatDuration(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 2, 64) + "ms"
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
	}
	return d.Round(10 * time.Millisecond).String()
}

func (o CommandOptions) runSeeder(c *console.Context, db *database.DB, name string) error {
	s := seed.Find(o.Seeders, name)
	if s == nil {
		if name == "DatabaseSeeder" && len(o.Seeders) == 0 {
			return errors.New("no seeders registered (see database/seeders/seeders.go)")
		}
		return fmt.Errorf("seeder %q not found", name)
	}
	c.Info("Seeding database.")
	ctx := seed.WithReporter(c.Context(), func(n string, done bool, d time.Duration, err error) {
		if !done {
			return
		}
		status := c.Green("DONE")
		if err != nil {
			status = c.Red("FAIL")
		}
		c.Dotted(n, c.Dim(formatDuration(d))+" "+status, 80)
	})
	if err := seed.Call(ctx, db, s); err != nil {
		return err
	}
	c.Println("")
	return nil
}

func reportRan(c *console.Context, ran []string, none string) {
	if len(ran) == 0 {
		c.Info("%s", none)
	}
	c.Println("")
}

// ---- migrate ------------------------------------------------------------------

type migrateCmd struct{ o CommandOptions }

func (*migrateCmd) Signature() string {
	return `migrate
		{--step : Give each migration its own batch}
		{--pretend : Print the SQL instead of running it}
		{--seed : Run the database seeder afterwards}
		{--force : Run in production without asking}`
}
func (*migrateCmd) Description() string { return "Run the database migrations" }

func (cmd *migrateCmd) Handle(c *console.Context) error {
	if err := cmd.o.confirm(c); err != nil {
		return err
	}
	m, db, err := cmd.o.migrator(c)
	if err != nil {
		return err
	}
	pretend := c.Flag("pretend")
	pending, err := m.Pending(c.Context())
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		c.Info("Running migrations.")
		c.Println("")
	}
	ran, err := m.Run(c.Context(), RunOptions{Step: c.Flag("step"), Pretend: pretend})
	if err != nil {
		return err
	}
	reportRan(c, ran, "Nothing to migrate.")
	if c.Flag("seed") && !pretend {
		return cmd.o.runSeeder(c, db, "DatabaseSeeder")
	}
	return nil
}

// ---- migrate:rollback -----------------------------------------------------------

type rollbackCmd struct{ o CommandOptions }

func (*rollbackCmd) Signature() string {
	return `migrate:rollback
		{--step=0 : Roll back this many migrations}
		{--batch=0 : Roll back a specific batch}
		{--pretend : Print the SQL instead of running it}
		{--force : Run in production without asking}`
}
func (*rollbackCmd) Description() string { return "Roll back the last batch of migrations" }

func (cmd *rollbackCmd) Handle(c *console.Context) error {
	if err := cmd.o.confirm(c); err != nil {
		return err
	}
	m, _, err := cmd.o.migrator(c)
	if err != nil {
		return err
	}
	c.Info("Rolling back migrations.")
	c.Println("")
	done, err := m.Rollback(c.Context(), RollbackOptions{
		Steps: c.OptionInt("step", 0), Batch: c.OptionInt("batch", 0), Pretend: c.Flag("pretend"),
	})
	if err != nil {
		return err
	}
	reportRan(c, done, "Nothing to roll back.")
	return nil
}

// ---- migrate:reset ----------------------------------------------------------------

type resetCmd struct{ o CommandOptions }

func (*resetCmd) Signature() string {
	return `migrate:reset
		{--pretend : Print the SQL instead of running it}
		{--force : Run in production without asking}`
}
func (*resetCmd) Description() string { return "Roll back all database migrations" }

func (cmd *resetCmd) Handle(c *console.Context) error {
	if err := cmd.o.confirm(c); err != nil {
		return err
	}
	m, _, err := cmd.o.migrator(c)
	if err != nil {
		return err
	}
	c.Info("Rolling back all migrations.")
	c.Println("")
	done, err := m.Reset(c.Context(), c.Flag("pretend"))
	if err != nil {
		return err
	}
	reportRan(c, done, "Nothing to roll back.")
	return nil
}

// ---- migrate:refresh ----------------------------------------------------------------

type refreshCmd struct{ o CommandOptions }

func (*refreshCmd) Signature() string {
	return `migrate:refresh
		{--seed : Run the database seeder afterwards}
		{--force : Run in production without asking}`
}
func (*refreshCmd) Description() string { return "Roll back and re-run all migrations" }

func (cmd *refreshCmd) Handle(c *console.Context) error {
	if err := cmd.o.confirm(c); err != nil {
		return err
	}
	m, db, err := cmd.o.migrator(c)
	if err != nil {
		return err
	}
	c.Info("Rolling back all migrations.")
	c.Println("")
	if _, err := m.Reset(c.Context(), false); err != nil {
		return err
	}
	c.Println("")
	c.Info("Running migrations.")
	c.Println("")
	if _, err := m.Run(c.Context(), RunOptions{}); err != nil {
		return err
	}
	c.Println("")
	if c.Flag("seed") {
		return cmd.o.runSeeder(c, db, "DatabaseSeeder")
	}
	return nil
}

// ---- migrate:fresh ----------------------------------------------------------------

type freshCmd struct{ o CommandOptions }

func (*freshCmd) Signature() string {
	return `migrate:fresh
		{--seed : Run the database seeder afterwards}
		{--force : Run in production without asking}`
}
func (*freshCmd) Description() string { return "Drop all tables and re-run all migrations" }

func (cmd *freshCmd) Handle(c *console.Context) error {
	if err := cmd.o.confirm(c); err != nil {
		return err
	}
	m, db, err := cmd.o.migrator(c)
	if err != nil {
		return err
	}
	c.Info("Dropping all tables.")
	c.Info("Running migrations.")
	c.Println("")
	if _, err := m.Fresh(c.Context()); err != nil {
		return err
	}
	c.Println("")
	if c.Flag("seed") {
		return cmd.o.runSeeder(c, db, "DatabaseSeeder")
	}
	return nil
}

// ---- migrate:status ----------------------------------------------------------------

type statusCmd struct{ o CommandOptions }

func (*statusCmd) Signature() string   { return "migrate:status" }
func (*statusCmd) Description() string { return "Show the status of each migration" }

func (cmd *statusCmd) Handle(c *console.Context) error {
	m, _, err := cmd.o.migrator(c)
	if err != nil {
		return err
	}
	list, err := m.Status(c.Context())
	if err != nil {
		return err
	}
	if len(list) == 0 {
		c.Info("No migrations found.")
		return nil
	}
	c.Println("")
	c.Dotted(c.Dim("Migration name"), c.Dim("Batch / Status"), 80)
	for _, s := range list {
		status := c.Yellow("Pending")
		switch {
		case s.Missing:
			status = c.Dim(fmt.Sprintf("[%d] ", s.Batch)) + c.Red("Missing")
		case s.Ran:
			status = c.Dim(fmt.Sprintf("[%d] ", s.Batch)) + c.Green("Ran")
		}
		c.Dotted(s.Name, status, 80)
	}
	c.Println("")
	return nil
}

// ---- db:seed ------------------------------------------------------------------------

type seedCmd struct{ o CommandOptions }

func (*seedCmd) Signature() string {
	return `db:seed
		{class? : The seeder to run (default DatabaseSeeder)}
		{--class= : The seeder to run}
		{--force : Run in production without asking}`
}
func (*seedCmd) Description() string { return "Seed the database with records" }

func (cmd *seedCmd) Handle(c *console.Context) error {
	if err := cmd.o.confirm(c); err != nil {
		return err
	}
	if cmd.o.DB == nil {
		return errors.New("no database configured")
	}
	db, err := cmd.o.DB()
	if err != nil {
		return err
	}
	name := c.Argument("class")
	if name == "" {
		name = c.Option("class")
	}
	if name == "" {
		name = "DatabaseSeeder"
	}
	return cmd.o.runSeeder(c, db, name)
}

// ---- db:wipe ------------------------------------------------------------------------

type wipeCmd struct{ o CommandOptions }

func (*wipeCmd) Signature() string {
	return "db:wipe {--force : Run in production without asking}"
}
func (*wipeCmd) Description() string { return "Drop all tables" }

func (cmd *wipeCmd) Handle(c *console.Context) error {
	if err := cmd.o.confirm(c); err != nil {
		return err
	}
	if cmd.o.DB == nil {
		return errors.New("no database configured")
	}
	db, err := cmd.o.DB()
	if err != nil {
		return err
	}
	if err := schema.New(c.Context(), db).DropAllTables(); err != nil {
		return err
	}
	c.Info("Dropped all tables.")
	return nil
}

// ---- db:show ------------------------------------------------------------------------

type showCmd struct{ o CommandOptions }

func (*showCmd) Signature() string {
	return "db:show {--counts : Count the rows of each table}"
}
func (*showCmd) Description() string { return "Display information about the database" }

func (cmd *showCmd) Handle(c *console.Context) error {
	if cmd.o.DB == nil {
		return errors.New("no database configured")
	}
	db, err := cmd.o.DB()
	if err != nil {
		return err
	}
	ctx := c.Context()
	version, _ := serverVersion(ctx, db)
	tables, err := schema.New(ctx, db).Tables()
	if err != nil {
		return err
	}
	c.Println("")
	c.Dotted(c.Bold(c.Green(db.Driver())), version, 60)
	c.Dotted("Connection", db.Name(), 60)
	c.Dotted("Tables", strconv.Itoa(len(tables)), 60)
	if len(tables) > 0 {
		c.Println("")
		rows := make([][]string, len(tables))
		for i, t := range tables {
			rows[i] = []string{t}
			if c.Flag("counts") {
				n, err := db.Table(t).Count(ctx)
				if err != nil {
					return err
				}
				rows[i] = append(rows[i], strconv.FormatInt(n, 10))
			}
		}
		headers := []string{"Table"}
		if c.Flag("counts") {
			headers = append(headers, "Rows")
		}
		c.Table(headers, rows)
	}
	c.Println("")
	return nil
}

func serverVersion(ctx context.Context, db *database.DB) (string, error) {
	query := "select version()"
	if db.Driver() == database.SQLite {
		query = "select sqlite_version()"
	}
	var v string
	err := db.QueryRow(ctx, query).Scan(&v)
	if i := strings.Index(v, " on "); i > 0 {
		v = v[:i]
	}
	return v, err
}
