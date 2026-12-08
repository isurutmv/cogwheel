package integration

import (
	"context"
	"os"
	"testing"

	"github.com/isurutmv/cogwheel/apptest"
	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/migrate"
	"github.com/isurutmv/cogwheel/database/schema"
	"github.com/isurutmv/cogwheel/database/seed"
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
)

type createTodos struct{}

func (createTodos) Up(s *schema.Builder) error {
	return s.Create("todos", func(t *schema.Blueprint) {
		t.ID()
		t.String("title")
		t.String("note").Nullable()
	})
}
func (createTodos) Down(s *schema.Builder) error { return s.DropIfExists("todos") }

var todoMigrations = []migrate.Entry{{Name: "2026_01_01_000000_create_todos", Migration: createTodos{}}}

type dbProvider struct{}

var todoDB *database.Manager

func (dbProvider) Register(app *foundation.Application) error {
	m := database.NewManager(database.Config{Default: "main", Connections: map[string]database.Connection{
		"main": {Driver: env.String("DB_CONNECTION", "sqlite"), Database: env.String("DB_DATABASE", ""), URL: env.String("DB_URL", "")},
	}})
	container.Instance(app.Container(), m)
	todoDB = m
	app.OnShutdown(func(context.Context) error { return m.Close() })
	return nil
}

func todoRoutes(r *http.Router) {
	r.Post("/todos", func(c *http.Context) error {
		db, err := todoDB.Connection("")
		if err != nil {
			return err
		}
		if err := db.Table("todos").Insert(c, database.Map{"title": c.Form("title")}); err != nil {
			return err
		}
		return c.NoContent(201)
	})
}

// TestAppTestDatabase checks RefreshDatabase, Seed and the database assertions
// on every database under test.
func TestAppTestDatabase(t *testing.T) {
	dbs := map[string][]apptest.Option{"sqlite": nil}
	if dsn := os.Getenv("COGWHEEL_TEST_POSTGRES"); dsn != "" {
		dbs["postgres"] = []apptest.Option{apptest.Env("DB_CONNECTION", "postgres"), apptest.Env("DB_URL", dsn)}
	}
	if dsn := os.Getenv("COGWHEEL_TEST_MYSQL"); dsn != "" {
		dbs["mysql"] = []apptest.Option{apptest.Env("DB_CONNECTION", "mysql"), apptest.Env("DB_URL", dsn)}
	}
	for name, opts := range dbs {
		t.Run(name, func(t *testing.T) {
			boot := func() *foundation.Application {
				return foundation.New(foundation.Config{Name: "Todos"}).
					WithProviders(dbProvider{}).
					WithRouting(foundation.Routing{API: todoRoutes})
			}
			app := apptest.New(t, boot, opts...).RefreshDatabase(todoMigrations...)
			app.AssertDatabaseEmpty("todos")

			app.Post("/api/todos", apptest.Form{"title": "Buy milk"}).AssertCreated()
			app.AssertDatabaseHas("todos", apptest.Row{"title": "Buy milk", "note": nil}).
				AssertDatabaseMissing("todos", apptest.Row{"title": "Walk the dog"}).
				AssertDatabaseCount("todos", 1)

			app.Seed(seed.Func(func(ctx context.Context, db *database.DB) error {
				return db.Table("todos").Insert(ctx, database.Map{"title": "Seeded", "note": "x"})
			}))
			app.AssertDatabaseHas("todos", apptest.Row{"title": "Seeded", "note": "x"}).AssertDatabaseCount("todos", 2)

			// A fresh app starts from an empty schema again.
			apptest.New(t, boot, opts...).RefreshDatabase(todoMigrations...).AssertDatabaseEmpty("todos")
		})
	}
}
