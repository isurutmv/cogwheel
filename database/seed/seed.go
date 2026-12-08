// Package seed fills the database with data, for development and tests.
//
//	type DatabaseSeeder struct{}
//
//	func (DatabaseSeeder) Run(ctx context.Context, db *database.DB) error {
//		return seed.Call(ctx, db, UserSeeder{}, PostSeeder{})
//	}
//
// `./app db:seed` runs DatabaseSeeder; `./app db:seed UserSeeder` runs one seeder.
package seed

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/database"
)

// Seeder inserts data.
type Seeder interface {
	Run(ctx context.Context, db *database.DB) error
}

// Func adapts a function to a Seeder. Its name is "seed.Func"; prefer a named
// type for seeders you want to run by name.
type Func func(ctx context.Context, db *database.DB) error

// Run calls f.
func (f Func) Run(ctx context.Context, db *database.DB) error { return f(ctx, db) }

// Name returns a seeder's type name without its package: "UserSeeder".
func Name(s Seeder) string {
	t := reflect.TypeOf(s)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Name()
}

// Find returns the seeder whose Name matches (case-insensitively), or nil.
func Find(seeders []Seeder, name string) Seeder {
	for _, s := range seeders {
		if strings.EqualFold(Name(s), name) {
			return s
		}
	}
	return nil
}

type reporterKey struct{}

// Reporter receives progress from Call: once before a seeder runs (done false)
// and once after (done true).
type Reporter func(name string, done bool, d time.Duration, err error)

// WithReporter returns a context whose Call invocations report progress to fn.
// The db:seed command uses it to print each seeder.
func WithReporter(ctx context.Context, fn Reporter) context.Context {
	return context.WithValue(ctx, reporterKey{}, fn)
}

// Call runs seeders in order and stops at the first error.
func Call(ctx context.Context, db *database.DB, seeders ...Seeder) error {
	report, _ := ctx.Value(reporterKey{}).(Reporter)
	for _, s := range seeders {
		name := Name(s)
		if report != nil {
			report(name, false, 0, nil)
		}
		start := time.Now()
		err := s.Run(ctx, db)
		if report != nil {
			report(name, true, time.Since(start), err)
		}
		if err != nil {
			return fmt.Errorf("seed %s: %w", name, err)
		}
	}
	return nil
}
