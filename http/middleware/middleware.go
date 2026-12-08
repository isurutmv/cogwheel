// Package middleware provides Cogwheel's core HTTP middleware.
//
// Each middleware has a zero-config constructor and, where useful, a WithConfig
// variant:
//
//	r.Use(
//		middleware.RequestID(),
//		middleware.Logger(logger),
//		middleware.Recover(),
//		middleware.SecureHeaders(),
//		middleware.CORSWithConfig(middleware.CORSConfig{AllowOrigins: []string{"https://app.example.com"}}),
//		middleware.Gzip(),
//	)
package middleware

import (
	"context"
	"crypto/rand"
	"log/slog"
	nethttp "net/http"
	"time"

	"github.com/isurutmv/cogwheel/http"
)

// Recover turns panics into errors so they are rendered by the router's error
// handler (with a stack trace on the debug page) instead of killing the connection.
// http.ErrAbortHandler is re-panicked, as net/http expects.
func Recover() http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) (err error) {
			defer func() {
				if v := recover(); v != nil {
					if v == nethttp.ErrAbortHandler { //nolint:errorlint // sentinel comparison is intended
						panic(v)
					}
					err = http.NewPanicError(v)
				}
			}()
			return next(c)
		}
	}
}

// LoggerConfig configures Logger.
type LoggerConfig struct {
	// Logger receives one record per request. Defaults to the router's logger.
	Logger *slog.Logger
	// Skip excludes requests from logging (health checks, for example).
	Skip func(c *http.Context) bool
}

// Logger logs one line per request with the method, path, status, duration, size,
// client IP and request ID. Errors are rendered before logging so the status is
// final; 5xx responses log at error level and 4xx at warn.
func Logger(l *slog.Logger) http.Middleware {
	return LoggerWithConfig(LoggerConfig{Logger: l})
}

// LoggerWithConfig returns Logger with custom settings.
func LoggerWithConfig(cfg LoggerConfig) http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if cfg.Skip != nil && cfg.Skip(c) {
				return next(c)
			}
			start := time.Now()
			err := next(c)
			if err != nil {
				c.Error(err)
			}

			res := c.Response()
			status := res.Status()
			level := slog.LevelInfo
			switch {
			case status >= 500:
				level = slog.LevelError
			case status >= 400:
				level = slog.LevelWarn
			}
			l := cfg.Logger
			if l == nil {
				l = c.Logger()
			}
			attrs := make([]slog.Attr, 0, 5)
			attrs = append(attrs,
				slog.Int("status", status),
				slog.Duration("duration", time.Since(start)),
				slog.Int64("bytes", res.Size()),
				slog.String("ip", c.IP()),
			)
			if id, ok := c.Get(http.KeyRequestID); ok {
				attrs = append(attrs, slog.Any("request_id", id))
			}
			l.LogAttrs(c.Request().Context(), level, c.Method()+" "+c.Path(), attrs...)
			return err
		}
	}
}

// RequestIDConfig configures RequestID.
type RequestIDConfig struct {
	// Header carries the ID in requests and responses. Default: X-Request-ID.
	Header string
	// Generator creates new IDs. Default: 26 random base32 characters.
	Generator func() string
}

// RequestID gives every request an ID, reusing a well-formed incoming X-Request-ID
// header (from a load balancer, say) and echoing it in the response. The ID is
// stored on the Context under http.KeyRequestID and included in logs and error pages.
func RequestID() http.Middleware {
	return RequestIDWithConfig(RequestIDConfig{})
}

// RequestIDWithConfig returns RequestID with custom settings.
func RequestIDWithConfig(cfg RequestIDConfig) http.Middleware {
	if cfg.Header == "" {
		cfg.Header = "X-Request-ID"
	}
	if cfg.Generator == nil {
		cfg.Generator = rand.Text
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			id := c.Header(cfg.Header)
			if !validRequestID(id) {
				id = cfg.Generator()
			}
			c.SetHeader(cfg.Header, id)
			c.Set(http.KeyRequestID, id)
			return next(c)
		}
	}
}

// validRequestID accepts short, printable IDs only, so a client cannot inject
// arbitrary text into logs.
func validRequestID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == ':' || c == '/' || c == '+' || c == '='
		if !ok {
			return false
		}
	}
	return true
}

// Timeout attaches a deadline to the request context. Handlers and the services
// they call (databases, HTTP clients) stop when the deadline passes; a handler that
// returns context.DeadlineExceeded gets a 503 response.
//
// It is cooperative: code that ignores its context keeps running.
func Timeout(d time.Duration) http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			orig := c.Request()
			ctx, cancel := context.WithTimeout(orig.Context(), d)
			defer cancel()
			c.SetRequest(orig.WithContext(ctx))
			err := next(c)
			c.SetRequest(orig)
			return err
		}
	}
}

// BodyLimit rejects request bodies larger than n bytes with 413.
func BodyLimit(n int64) http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			req := c.Request()
			if req.ContentLength > n {
				return http.ErrRequestEntityTooLarge
			}
			if req.Body != nil && req.Body != nethttp.NoBody {
				req.Body = nethttp.MaxBytesReader(c.Response(), req.Body, n)
			}
			return next(c)
		}
	}
}
