// Package logging builds log/slog loggers from named channels, in the spirit of
// Laravel's logging configuration.
//
//	logs, err := logging.New(logging.Config{
//		Default: "stack",
//		Channels: map[string]logging.Channel{
//			"stack":  {Driver: "stack", Channels: []string{"stderr", "daily"}},
//			"stderr": {Driver: "stderr", Format: "console", Level: "debug"},
//			"daily":  {Driver: "daily", Path: "storage/logs/cogwheel.log", Days: 14, Format: "json"},
//		},
//	})
//	logs.Logger().Info("booted", "env", "local")
//
// Drivers: stderr, stdout, file, daily, stack, null.
// Formats: console (colored, human-friendly), text (slog key=value), json.
package logging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Config selects the default channel and defines all channels.
type Config struct {
	Default  string
	Channels map[string]Channel
}

// Channel configures one log destination.
type Channel struct {
	// Driver is one of: stderr, stdout, file, daily, stack, null.
	Driver string
	// Level is the minimum level: debug, info, notice, warning, error, critical.
	Level string
	// Format is console, text or json. Defaults to console for stderr/stdout and json for files.
	Format string
	// Path is the log file for the file and daily drivers.
	Path string
	// Days is how many daily files to keep. Zero keeps every file.
	Days int
	// Channels lists the channels a stack driver writes to.
	Channels []string
}

// DefaultConfig logs to stderr: colored console output at debug level when debug is
// true, JSON at info level otherwise.
func DefaultConfig(debug bool) Config {
	ch := Channel{Driver: "stderr", Format: "json", Level: "info"}
	if debug {
		ch = Channel{Driver: "stderr", Format: "console", Level: "debug"}
	}
	return Config{Default: "stderr", Channels: map[string]Channel{"stderr": ch}}
}

// Manager creates and caches channel loggers.
type Manager struct {
	cfg     Config
	mu      sync.Mutex
	loggers map[string]*slog.Logger
	closers []io.Closer
	def     *slog.Logger
	taps    taps
}

// New validates the configuration and builds the default channel.
func New(cfg Config) (*Manager, error) {
	if cfg.Default == "" {
		cfg = DefaultConfig(false)
	}
	m := &Manager{cfg: cfg, loggers: make(map[string]*slog.Logger)}
	def, err := m.Channel(cfg.Default)
	if err != nil {
		return nil, err
	}
	m.def = def
	return m, nil
}

// Logger returns the default channel's logger.
func (m *Manager) Logger() *slog.Logger { return m.def }

// Channel returns the logger for a named channel, building it on first use.
func (m *Manager) Channel(name string) (*slog.Logger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.loggers[name]; ok {
		return l, nil
	}
	h, err := m.handler(name, nil)
	if err != nil {
		return nil, err
	}
	l := slog.New(&tapHandler{next: h, taps: &m.taps})
	m.loggers[name] = l
	return l, nil
}

// Close closes any files opened by file and daily channels.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var errs []error
	for _, c := range m.closers {
		errs = append(errs, c.Close())
	}
	m.closers = nil
	return errors.Join(errs...)
}

func (m *Manager) handler(name string, visiting []string) (slog.Handler, error) {
	for _, v := range visiting {
		if v == name {
			return nil, fmt.Errorf("logging: channel %q includes itself", name)
		}
	}
	ch, ok := m.cfg.Channels[name]
	if !ok {
		return nil, fmt.Errorf("logging: channel %q is not configured", name)
	}
	level, err := ParseLevel(ch.Level)
	if err != nil {
		return nil, fmt.Errorf("logging: channel %q: %w", name, err)
	}

	var w io.Writer
	defaultFormat := "json"
	switch strings.ToLower(ch.Driver) {
	case "stderr":
		w, defaultFormat = os.Stderr, "console"
	case "stdout":
		w, defaultFormat = os.Stdout, "console"
	case "file":
		f, err := openLogFile(ch.Path)
		if err != nil {
			return nil, fmt.Errorf("logging: channel %q: %w", name, err)
		}
		m.closers = append(m.closers, f)
		w = f
	case "daily":
		if ch.Path == "" {
			return nil, fmt.Errorf("logging: channel %q: daily driver needs a Path", name)
		}
		dw := newDailyWriter(ch.Path, ch.Days)
		m.closers = append(m.closers, dw)
		w = dw
	case "stack":
		handlers := make([]slog.Handler, 0, len(ch.Channels))
		for _, sub := range ch.Channels {
			h, err := m.handler(sub, append(visiting, name))
			if err != nil {
				return nil, err
			}
			handlers = append(handlers, h)
		}
		return fanout(handlers), nil
	case "null", "discard":
		return slog.DiscardHandler, nil
	default:
		return nil, fmt.Errorf("logging: channel %q: unknown driver %q", name, ch.Driver)
	}

	format := strings.ToLower(ch.Format)
	if format == "" {
		format = defaultFormat
	}
	opts := &slog.HandlerOptions{Level: level}
	switch format {
	case "json":
		return slog.NewJSONHandler(w, opts), nil
	case "text":
		return slog.NewTextHandler(w, opts), nil
	case "console":
		return NewConsoleHandler(w, level), nil
	default:
		return nil, fmt.Errorf("logging: channel %q: unknown format %q", name, ch.Format)
	}
}

// ParseLevel converts a level name to a slog.Level. Laravel/RFC 5424 names are
// accepted: notice maps to info; critical, alert and emergency map to error.
// An empty string means info.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info", "notice":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error", "critical", "alert", "emergency":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("unknown log level %q", s)
}

func openLogFile(path string) (*os.File, error) {
	if path == "" {
		return nil, errors.New("file driver needs a Path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}

// fanout sends each record to every handler that accepts its level.
type fanout []slog.Handler

func (f fanout) Enabled(ctx context.Context, l slog.Level) bool {
	for _, h := range f {
		if h.Enabled(ctx, l) {
			return true
		}
	}
	return false
}

func (f fanout) Handle(ctx context.Context, r slog.Record) error {
	var errs []error
	for _, h := range f {
		if h.Enabled(ctx, r.Level) {
			errs = append(errs, h.Handle(ctx, r.Clone()))
		}
	}
	return errors.Join(errs...)
}

func (f fanout) WithAttrs(attrs []slog.Attr) slog.Handler {
	out := make(fanout, len(f))
	for i, h := range f {
		out[i] = h.WithAttrs(attrs)
	}
	return out
}

func (f fanout) WithGroup(name string) slog.Handler {
	out := make(fanout, len(f))
	for i, h := range f {
		out[i] = h.WithGroup(name)
	}
	return out
}
