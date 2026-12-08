package config

import (
	"time"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/env"
)

// Database returns the database connections. DB_CONNECTION picks the default;
// each connection needs its database/sql driver imported in bootstrap/database.go.
func Database() database.Config {
	return database.Config{
		Default: env.String("DB_CONNECTION", "sqlite"),
		Connections: map[string]database.Connection{
			"sqlite": {
				Driver:   "sqlite",
				URL:      env.String("DB_URL", ""),
				Database: env.String("DB_DATABASE", "database/database.sqlite"),
			},
			"postgres": {
				Driver:   "postgres",
				URL:      env.String("DB_URL", ""),
				Host:     env.String("DB_HOST", "127.0.0.1"),
				Port:     env.Int("DB_PORT", 5432),
				Database: env.String("DB_DATABASE", "blog"),
				Username: env.String("DB_USERNAME", "postgres"),
				Password: env.String("DB_PASSWORD", ""),
				Options:  map[string]string{"sslmode": env.String("DB_SSLMODE", "prefer")},
			},
			"mysql": {
				Driver:   "mysql",
				URL:      env.String("DB_URL", ""),
				Host:     env.String("DB_HOST", "127.0.0.1"),
				Port:     env.Int("DB_PORT", 3306),
				Database: env.String("DB_DATABASE", "blog"),
				Username: env.String("DB_USERNAME", "root"),
				Password: env.String("DB_PASSWORD", ""),
			},
		},
		LogQueries:         env.Bool("DB_LOG_QUERIES", false),
		SlowQueryThreshold: env.Duration("DB_SLOW_QUERY", time.Second),
	}
}
