// Package config builds the application's configuration from environment
// variables (and the .env file in development).
package config

import (
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/foundation"
)

// App returns the application configuration.
func App() foundation.Config {
	return foundation.Config{
		Name:  env.String("APP_NAME", "Blog"),
		Env:   env.String("APP_ENV", "production"),
		Debug: env.Bool("APP_DEBUG", false),
		URL:   env.String("APP_URL", "http://localhost:8000"),
		Key:   env.String("APP_KEY", ""),
		Server: foundation.ServerConfig{
			Addr:       env.String("APP_ADDR", ":8000"),
			TrustProxy: env.Bool("TRUST_PROXY", false),
		},
		Log: Logging(),
	}
}
