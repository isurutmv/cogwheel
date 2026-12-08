package config

import (
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/redis"
)

// Redis lists the Redis connections the cache, queue, session and rate limit
// drivers can use. REDIS_URL (redis://user:password@host:6379/0, rediss:// for
// TLS) wins over the separate settings.
func Redis() map[string]redis.Config {
	return map[string]redis.Config{
		"default": {
			URL:      env.String("REDIS_URL", ""),
			Host:     env.String("REDIS_HOST", "127.0.0.1"),
			Port:     env.Int("REDIS_PORT", 6379),
			Username: env.String("REDIS_USERNAME", ""),
			Password: env.String("REDIS_PASSWORD", ""),
			DB:       env.Int("REDIS_DB", 0),
			Prefix:   env.String("REDIS_PREFIX", "blog:"),
		},
	}
}
