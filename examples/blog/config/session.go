package config

import (
	"time"

	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/session"
)

// Session configures sessions for the web routes. Drivers: file, cookie,
// database (run `cogwheel make:session-table` first) and memory.
func Session() session.Config {
	return session.Config{
		Driver:        env.String("SESSION_DRIVER", "file"),
		Lifetime:      time.Duration(env.Int("SESSION_LIFETIME", 120)) * time.Minute,
		ExpireOnClose: env.Bool("SESSION_EXPIRE_ON_CLOSE", false),
		Cookie:        env.String("SESSION_COOKIE", "blog_session"),
		Domain:        env.String("SESSION_DOMAIN", ""),
		Secure:        env.Bool("SESSION_SECURE_COOKIE", false),
		SameSite:      env.String("SESSION_SAME_SITE", "lax"),
		Table:         env.String("SESSION_TABLE", "sessions"),
	}
}
