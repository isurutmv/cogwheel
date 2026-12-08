package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/isurutmv/cogwheel/database"
)

// conns returns one open connection per database under test.
func conns(t *testing.T) map[string]*database.DB {
	t.Helper()
	out := map[string]*database.DB{}
	lite, err := database.Open(database.Connection{Driver: "sqlite", Database: filepath.Join(t.TempDir(), "test.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	out["sqlite"] = lite
	if dsn := os.Getenv("COGWHEEL_TEST_POSTGRES"); dsn != "" {
		db, err := database.Open(database.Connection{Driver: "postgres", URL: dsn})
		if err != nil {
			t.Fatal(err)
		}
		out["postgres"] = db
	}
	if dsn := os.Getenv("COGWHEEL_TEST_MYSQL"); dsn != "" {
		db, err := database.Open(database.Connection{Driver: "mysql", URL: dsn})
		if err != nil {
			t.Fatal(err)
		}
		out["mysql"] = db
	}
	t.Cleanup(func() {
		for _, db := range out {
			db.Close()
		}
	})
	return out
}

// each runs fn as a subtest per database.
func each(t *testing.T, fn func(t *testing.T, ctx context.Context, db *database.DB)) {
	for name, db := range conns(t) {
		t.Run(name, func(t *testing.T) { fn(t, context.Background(), db) })
	}
}
