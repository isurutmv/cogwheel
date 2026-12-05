package config

import (
	"github.com/isurutmv/torque/cache"
	"github.com/isurutmv/torque/env"
)

// Cache lists the cache stores; CACHE_STORE picks the default.
func Cache() cache.Config {
	return cache.Config{
		Default: env.String("CACHE_STORE", "file"),
		Prefix:  env.String("CACHE_PREFIX", "blog_cache:"),
		Stores: map[string]cache.StoreConfig{
			"file":     {Driver: "file", Path: "storage/framework/cache/data"},
			"memory":   {Driver: "memory"},
			"database": {Driver: "database", Table: "cache"},
			"redis":    {Driver: "redis"},
			"null":     {Driver: "null"},
		},
	}
}
