package console

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// Output writes styled text. Colors are used only when writing to a terminal and
// NO_COLOR is not set, so piped output stays clean.
type Output struct {
	w     io.Writer
	color bool
}

// NewOutput wraps w, detecting whether colors should be used.
func NewOutput(w io.Writer) *Output {
	return &Output{w: w, color: isTerminal(w)}
}

func isTerminal(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// Writer returns the underlying writer.
func (o *Output) Writer() io.Writer { return o.w }

// SetColor forces colors on or off.
func (o *Output) SetColor(on bool) { o.color = on }

// Color reports whether colors are enabled.
func (o *Output) Color() bool { return o.color }

// Printf writes formatted text without a trailing newline.
func (o *Output) Printf(format string, args ...any) {
	fmt.Fprintf(o.w, format, args...)
}

// Println writes formatted text followed by a newline.
func (o *Output) Println(format string, args ...any) {
	fmt.Fprintf(o.w, format+"\n", args...)
}

// ANSI styles.
const (
	reset    = "\x1b[0m"
	bold     = "\x1b[1m"
	red      = "\x1b[31m"
	green    = "\x1b[32m"
	yellow   = "\x1b[33m"
	blue     = "\x1b[34m"
	magenta  = "\x1b[35m"
	cyan     = "\x1b[36m"
	gray     = "\x1b[90m"
	bgRed    = "\x1b[41;97m"
	bgGreen  = "\x1b[42;30m"
	bgYellow = "\x1b[43;30m"
	bgBlue   = "\x1b[44;97m"
)

func (o *Output) style(code, s string) string {
	if !o.color || s == "" {
		return s
	}
	return code + s + reset
}

// Style helpers return s wrapped in color codes when colors are enabled.
func (o *Output) Bold(s string) string    { return o.style(bold, s) }
func (o *Output) Dim(s string) string     { return o.style(gray, s) }
func (o *Output) Green(s string) string   { return o.style(green, s) }
func (o *Output) Yellow(s string) string  { return o.style(yellow, s) }
func (o *Output) Red(s string) string     { return o.style(red, s) }
func (o *Output) Blue(s string) string    { return o.style(blue, s) }
func (o *Output) Cyan(s string) string    { return o.style(cyan, s) }
func (o *Output) Magenta(s string) string { return o.style(magenta, s) }

// label renders a badge such as " INFO " used by Info, Warn, Error and Success.
func (o *Output) label(bg, text string) string {
	if !o.color {
		return text
	}
	return bg + " " + text + " " + reset
}

// Info prints an informational message with an INFO badge.
func (o *Output) Info(format string, args ...any) {
	o.Println("  %s %s", o.label(bgBlue, "INFO"), fmt.Sprintf(format, args...))
}

// Success prints a success message with a DONE badge.
func (o *Output) Success(format string, args ...any) {
	o.Println("  %s %s", o.label(bgGreen, "DONE"), fmt.Sprintf(format, args...))
}

// Warn prints a warning with a WARN badge.
func (o *Output) Warn(format string, args ...any) {
	o.Println("  %s %s", o.label(bgYellow, "WARN"), fmt.Sprintf(format, args...))
}

// Error prints an error with an ERROR badge.
func (o *Output) Error(format string, args ...any) {
	o.Println("  %s %s", o.label(bgRed, "ERROR"), fmt.Sprintf(format, args...))
}

// Table prints rows in aligned columns with a bold header.
func (o *Output) Table(headers []string, rows [][]string) {
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = utf8.RuneCountInString(h)
	}
	for _, row := range rows {
		for i := 0; i < len(row) && i < len(widths); i++ {
			widths[i] = max(widths[i], visibleLen(row[i]))
		}
	}
	line := func(cells []string, header bool) {
		var b strings.Builder
		b.WriteString("  ")
		for i, w := range widths {
			cell := ""
			if i < len(cells) {
				cell = cells[i]
			}
			if header {
				cell = o.Bold(cell)
			}
			b.WriteString(cell)
			if i < len(widths)-1 {
				b.WriteString(strings.Repeat(" ", w-visibleLen(cell)+2))
			}
		}
		fmt.Fprintln(o.w, strings.TrimRight(b.String(), " "))
	}
	line(headers, true)
	for _, row := range rows {
		line(row, false)
	}
}

// Dotted prints "label ......... value" across width columns, the layout used by
// `about` and `route:list`.
func (o *Output) Dotted(label, value string, width int) {
	gap := width - visibleLen(label) - visibleLen(value) - 4
	if gap < 2 {
		gap = 2
	}
	fmt.Fprintf(o.w, "  %s %s %s\n", label, o.Dim(strings.Repeat(".", gap)), value)
}

// visibleLen counts runes, ignoring ANSI escape sequences.
func visibleLen(s string) int {
	n, inEscape := 0, false
	for _, r := range s {
		switch {
		case r == '\x1b':
			inEscape = true
		case inEscape:
			if r == 'm' {
				inEscape = false
			}
		default:
			n++
		}
	}
	return n
}

// TerminalWidth returns $COLUMNS or a sensible default.
func TerminalWidth() int {
	var n int
	if _, err := fmt.Sscanf(os.Getenv("COLUMNS"), "%d", &n); err == nil && n >= 40 {
		return min(n, 160)
	}
	return 100
}
