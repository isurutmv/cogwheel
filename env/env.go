// Package env loads .env files and reads typed values from the environment.
//
// Values already present in the process environment always win over .env files,
// so production settings injected by your platform are never overwritten.
//
//	env.Load() // reads .env if it exists
//
//	cfg := foundation.Config{
//		Name:  env.String("APP_NAME", "Cogwheel"),
//		Debug: env.Bool("APP_DEBUG", false),
//	}
//
// Supported syntax:
//
//	# comments and blank lines
//	export KEY=value              # optional "export", inline comments after " #"
//	SINGLE='literal $NOT_EXPANDED'
//	DOUBLE="line1\nline2 ${HOME}" # escapes and ${VAR} / $VAR expansion
//	DEFAULTED=${PORT:-8000}        # fallback when PORT is unset or empty
//	MULTI="spans
//	several lines"
package env

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// Load reads the given files (default ".env") into the process environment without
// overriding variables that are already set. A missing file is reported as an error
// that satisfies errors.Is(err, fs.ErrNotExist).
func Load(files ...string) error {
	return load(files, false)
}

// Overload is like Load but lets file values replace existing variables.
func Overload(files ...string) error {
	return load(files, true)
}

func load(files []string, override bool) error {
	if len(files) == 0 {
		files = []string{".env"}
	}
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		vals, err := Parse(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("env: %s: %w", path, err)
		}
		for k, v := range vals {
			if _, exists := os.LookupEnv(k); exists && !override {
				continue
			}
			if err := os.Setenv(k, v); err != nil {
				return fmt.Errorf("env: setting %s: %w", k, err)
			}
		}
	}
	return nil
}

// Parse parses .env content. Variable references are resolved against the process
// environment first, then against keys defined earlier in the same input.
func Parse(r io.Reader) (map[string]string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	lookup := func(name string) (string, bool) {
		if v, ok := os.LookupEnv(name); ok {
			return v, true
		}
		v, ok := out[name]
		return v, ok
	}

	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		lineNo := i + 1
		line := strings.TrimSpace(lines[i])
		if line == "" || line[0] == '#' {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "export "); ok {
			line = strings.TrimSpace(rest)
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE", lineNo)
		}
		key := strings.TrimSpace(line[:eq])
		if !validKey(key) {
			return nil, fmt.Errorf("line %d: invalid key %q", lineNo, key)
		}
		val := strings.TrimLeft(line[eq+1:], " \t")

		if val != "" && (val[0] == '"' || val[0] == '\'') {
			quote := val[0]
			rest := val[1:]
			for {
				end := closingQuote(rest, quote)
				if end >= 0 {
					trailing := strings.TrimSpace(rest[end+1:])
					if trailing != "" && trailing[0] != '#' {
						return nil, fmt.Errorf("line %d: unexpected text after closing quote", lineNo)
					}
					rest = rest[:end]
					break
				}
				if i+1 >= len(lines) {
					return nil, fmt.Errorf("line %d: unterminated quoted value", lineNo)
				}
				i++
				rest += "\n" + lines[i]
			}
			if quote == '"' {
				rest = expand(rest, true, lookup)
			}
			out[key] = rest
			continue
		}

		if idx := strings.Index(val, " #"); idx >= 0 {
			val = val[:idx]
		}
		out[key] = expand(strings.TrimSpace(val), false, lookup)
	}
	return out, nil
}

func closingQuote(s string, quote byte) int {
	for i := 0; i < len(s); i++ {
		switch {
		case quote == '"' && s[i] == '\\':
			i++ // skip escaped character
		case s[i] == quote:
			return i
		}
	}
	return -1
}

func expand(s string, escapes bool, lookup func(string) (string, bool)) string {
	if !strings.ContainsAny(s, `$\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escapes && ch == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case '"', '\\', '$':
				b.WriteByte(s[i])
			default:
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
			continue
		}
		if ch == '$' && i+1 < len(s) {
			if s[i+1] == '{' {
				if end := strings.IndexByte(s[i+2:], '}'); end >= 0 {
					name := s[i+2 : i+2+end]
					def := ""
					if k := strings.Index(name, ":-"); k >= 0 {
						name, def = name[:k], name[k+2:]
					}
					v, ok := lookup(name)
					if !ok || v == "" {
						v = def
					}
					b.WriteString(v)
					i += 2 + end
					continue
				}
			} else if isNameStart(s[i+1]) {
				j := i + 1
				for j < len(s) && isNameChar(s[j]) {
					j++
				}
				v, _ := lookup(s[i+1 : j])
				b.WriteString(v)
				i = j - 1
				continue
			}
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func validKey(k string) bool {
	if k == "" || !isNameStart(k[0]) {
		return false
	}
	for i := 1; i < len(k); i++ {
		if !isNameChar(k[i]) && k[i] != '.' {
			return false
		}
	}
	return true
}

func isNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isNameChar(c byte) bool {
	return isNameStart(c) || (c >= '0' && c <= '9')
}

// Get returns the variable and whether it is set.
func Get(key string) (string, bool) {
	return os.LookupEnv(key)
}

// String returns the variable, or def when it is not set.
func String(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

// Must returns the variable or panics if it is not set. Use it for settings the
// application cannot start without.
func Must(key string) string {
	v, ok := os.LookupEnv(key)
	if !ok {
		panic(errors.New("env: required variable " + key + " is not set"))
	}
	return v
}

// Bool returns the variable as a bool. "1", "true", "yes" and "on" are true;
// "0", "false", "no" and "off" are false (case-insensitive). Anything else,
// or an unset variable, returns def.
func Bool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

// Int returns the variable as an int, or def when unset or invalid.
func Int(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

// Int64 returns the variable as an int64, or def when unset or invalid.
func Int64(key string, def int64) int64 {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			return n
		}
	}
	return def
}

// Float returns the variable as a float64, or def when unset or invalid.
func Float(key string, def float64) float64 {
	if v, ok := os.LookupEnv(key); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return def
}

// Duration returns the variable as a time.Duration. It accepts Go duration strings
// ("1h30m", "250ms") and bare integers, which are read as seconds.
func Duration(key string, def time.Duration) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	v = strings.TrimSpace(v)
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Second
	}
	return def
}

// Strings returns a comma-separated variable as a slice with surrounding spaces
// trimmed and empty entries removed, or def when unset.
func Strings(key string, def []string) []string {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
