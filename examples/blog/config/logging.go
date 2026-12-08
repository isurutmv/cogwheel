package config

import (
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/logging"
)

// Logging configures log channels. LOG_CHANNEL picks the default.
func Logging() logging.Config {
	level := env.String("LOG_LEVEL", "debug")
	return logging.Config{
		Default: env.String("LOG_CHANNEL", "stack"),
		Channels: map[string]logging.Channel{
			"stack":  {Driver: "stack", Channels: env.Strings("LOG_STACK", []string{"stderr", "daily"})},
			"stderr": {Driver: "stderr", Level: level, Format: env.String("LOG_STDERR_FORMAT", "console")},
			"daily":  {Driver: "daily", Path: "storage/logs/app.log", Days: 14, Level: level},
			"null":   {Driver: "null"},
		},
	}
}
