package config

import (
	"time"

	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/queue"
)

// Queue lists the queue connections; QUEUE_CONNECTION picks the default.
// `cogwheel dev` runs a worker for you; in production run `./app queue:work`.
func Queue() queue.Config {
	retryAfter := time.Duration(env.Int("QUEUE_RETRY_AFTER", 90)) * time.Second
	return queue.Config{
		Default: env.String("QUEUE_CONNECTION", "database"),
		Connections: map[string]queue.ConnectionConfig{
			"sync":     {Driver: "sync"},
			"database": {Driver: "database", Table: "jobs", Queue: env.String("DB_QUEUE", "default"), RetryAfter: retryAfter},
			"redis":    {Driver: "redis", Queue: env.String("REDIS_QUEUE", "default"), RetryAfter: retryAfter},
		},
		FailedTable: "failed_jobs",
		BatchTable:  "job_batches",
		Prefix:      env.String("REDIS_PREFIX", "blog:"),
	}
}
