package foundation

import (
	"time"

	"github.com/isurutmv/cogwheel/logging"
)

// Config is the framework-level application configuration. Projects build it in
// config/app.go from environment variables:
//
//	func App() foundation.Config {
//		return foundation.Config{
//			Name:  env.String("APP_NAME", "Cogwheel"),
//			Env:   env.String("APP_ENV", "production"),
//			Debug: env.Bool("APP_DEBUG", false),
//			URL:   env.String("APP_URL", "http://localhost:8000"),
//			Key:   env.String("APP_KEY", ""),
//			Server: foundation.ServerConfig{Addr: env.String("APP_ADDR", ":8000")},
//		}
//	}
type Config struct {
	// Name of the application, used in logs and pages.
	Name string
	// Env is the environment: "local", "testing", "staging" or "production".
	// Defaults to "production" so a missing setting fails safe.
	Env string
	// Debug enables detailed error pages and debug logging. Never in production.
	Debug bool
	// URL is the public base URL, used to generate absolute links.
	URL string
	// Key is the application secret used for encryption and signing.
	Key string
	// BasePath is the project root. Defaults to the working directory.
	BasePath string

	Server ServerConfig
	// Log configures logging channels. Defaults to logging.DefaultConfig(Debug).
	Log logging.Config
}

// ServerConfig configures the HTTP server.
type ServerConfig struct {
	// Addr to listen on. Default ":8000".
	Addr string
	// ReadHeaderTimeout limits how long a client may take to send headers, which
	// protects against slow-loris attacks. Default 10s.
	ReadHeaderTimeout time.Duration
	// ReadTimeout limits reading the whole request, including the body. Default 60s.
	ReadTimeout time.Duration
	// WriteTimeout limits writing the response. Default 0 (none), so streaming and
	// server-sent events work; use middleware.Timeout for per-route limits.
	WriteTimeout time.Duration
	// IdleTimeout limits keep-alive idle time. Default 120s.
	IdleTimeout time.Duration
	// ShutdownTimeout is how long in-flight requests get to finish. Default 30s.
	ShutdownTimeout time.Duration
	// MaxHeaderBytes limits request header size. Default 1 MiB.
	MaxHeaderBytes int
	// MaxBodyBytes limits request bodies (larger ones get 413). Default 32 MiB;
	// negative turns the limit off.
	MaxBodyBytes int64
	// TLSCertFile and TLSKeyFile enable HTTPS when both are set.
	TLSCertFile string
	TLSKeyFile  string
	// TrustProxy honors X-Forwarded-For/Proto. Enable only behind your own proxy.
	TrustProxy bool
}

func (c Config) withDefaults() Config {
	if c.Name == "" {
		c.Name = "Cogwheel"
	}
	if c.Env == "" {
		c.Env = "production"
	}
	if c.BasePath == "" {
		c.BasePath = "."
	}
	s := &c.Server
	if s.Addr == "" {
		s.Addr = ":8000"
	}
	if s.ReadHeaderTimeout == 0 {
		s.ReadHeaderTimeout = 10 * time.Second
	}
	if s.ReadTimeout == 0 {
		s.ReadTimeout = 60 * time.Second
	}
	if s.IdleTimeout == 0 {
		s.IdleTimeout = 120 * time.Second
	}
	if s.ShutdownTimeout == 0 {
		s.ShutdownTimeout = 30 * time.Second
	}
	if s.MaxBodyBytes == 0 {
		s.MaxBodyBytes = 32 << 20
	}
	if s.MaxHeaderBytes == 0 {
		s.MaxHeaderBytes = 1 << 20
	}
	if c.Log.Default == "" {
		c.Log = logging.DefaultConfig(c.Debug)
	}
	return c
}
