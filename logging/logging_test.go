package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConsoleHandlerFormat(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(NewConsoleHandler(&buf, slog.LevelDebug))
	l.With("app", "cogwheel").WithGroup("req").Info("GET /users", "status", 200, "path", "/a b", "dur", 1500*time.Microsecond)

	out := buf.String()
	for _, want := range []string{"INFO ", "GET /users", "app=cogwheel", "req.status=200", `req.path="/a b"`, "req.dur=1.5ms"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q missing %q", out, want)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Error("colors must be off when not writing to a terminal")
	}
}

func TestLevelFiltering(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(NewConsoleHandler(&buf, slog.LevelWarn))
	l.Info("hidden")
	l.Warn("shown")
	if strings.Contains(buf.String(), "hidden") || !strings.Contains(buf.String(), "shown") {
		t.Fatalf("unexpected output: %q", buf.String())
	}
}

func TestParseLevel(t *testing.T) {
	cases := map[string]slog.Level{"": slog.LevelInfo, "DEBUG": slog.LevelDebug, "notice": slog.LevelInfo, "warning": slog.LevelWarn, "critical": slog.LevelError}
	for in, want := range cases {
		got, err := ParseLevel(in)
		if err != nil || got != want {
			t.Errorf("ParseLevel(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := ParseLevel("loud"); err == nil {
		t.Error("expected error for unknown level")
	}
}

func TestStackWritesToAllChannels(t *testing.T) {
	dir := t.TempDir()
	m, err := New(Config{
		Default: "stack",
		Channels: map[string]Channel{
			"stack": {Driver: "stack", Channels: []string{"a", "b"}},
			"a":     {Driver: "file", Path: filepath.Join(dir, "a.log"), Format: "json"},
			"b":     {Driver: "file", Path: filepath.Join(dir, "b.log"), Format: "text", Level: "error"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Logger().Info("hello", "k", "v")
	m.Logger().Error("boom")
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	a, _ := os.ReadFile(filepath.Join(dir, "a.log"))
	lines := strings.Split(strings.TrimSpace(string(a)), "\n")
	if len(lines) != 2 {
		t.Fatalf("a.log has %d lines, want 2: %q", len(lines), a)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil || rec["msg"] != "hello" || rec["k"] != "v" {
		t.Fatalf("bad json record %q: %v", lines[0], err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "b.log"))
	if strings.Contains(string(b), "hello") || !strings.Contains(string(b), "boom") {
		t.Fatalf("b.log should only contain errors: %q", b)
	}
}

func TestConfigErrors(t *testing.T) {
	cases := map[string]Config{
		"missing channel": {Default: "nope", Channels: map[string]Channel{}},
		"bad driver":      {Default: "x", Channels: map[string]Channel{"x": {Driver: "carrier-pigeon"}}},
		"bad level":       {Default: "x", Channels: map[string]Channel{"x": {Driver: "stderr", Level: "loud"}}},
		"bad format":      {Default: "x", Channels: map[string]Channel{"x": {Driver: "stderr", Format: "xml"}}},
		"self stack":      {Default: "x", Channels: map[string]Channel{"x": {Driver: "stack", Channels: []string{"x"}}}},
		"daily no path":   {Default: "x", Channels: map[string]Channel{"x": {Driver: "daily"}}},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New(cfg); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestDailyWriterRotatesAndPrunes(t *testing.T) {
	dir := t.TempDir()
	// An old file that should be pruned and a foreign file that must survive.
	old := filepath.Join(dir, "app-2026-01-01.log")
	foreign := filepath.Join(dir, "app-notes.log")
	os.WriteFile(old, []byte("old"), 0o600)
	os.WriteFile(foreign, []byte("keep"), 0o600)

	day := time.Date(2026, 12, 4, 23, 59, 0, 0, time.UTC)
	w := newDailyWriter(filepath.Join(dir, "app.log"), 7)
	w.now = func() time.Time { return day }

	w.Write([]byte("first\n"))
	day = day.Add(2 * time.Minute) // crosses midnight
	w.Write([]byte("second\n"))
	w.Close()

	if b, _ := os.ReadFile(filepath.Join(dir, "app-2026-12-04.log")); string(b) != "first\n" {
		t.Fatalf("day 1 file = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "app-2026-12-05.log")); string(b) != "second\n" {
		t.Fatalf("day 2 file = %q", b)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old log file should have been pruned")
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatal("unrelated files must not be removed")
	}
}
