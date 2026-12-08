package console

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

type sendMail struct{ got *Context }

func (s *sendMail) Signature() string {
	return `mail:send
		{user : The ID of the user}
		{subject=Hello : Subject line}
		{--Q|queue=default : The queue}
		{--dry-run : Do not send}
		{--to=* : Extra recipients}`
}
func (s *sendMail) Description() string     { return "Send an email" }
func (s *sendMail) Handle(c *Context) error { s.got = c; return nil }

func run(t *testing.T, app *Application, stdin string, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	app.SetIO(strings.NewReader(stdin), &o, &e)
	code = app.Run(context.Background(), args)
	return code, o.String(), e.String()
}

func TestArgumentsAndOptions(t *testing.T) {
	cmd := &sendMail{}
	app := NewApplication("Test", "1.0")
	app.Add(cmd)

	code, _, errOut := run(t, app, "", "mail:send", "42", "--to", "a@x.io", "--to=b@x.io", "-Q", "high", "--dry-run")
	if code != 0 {
		t.Fatalf("code %d: %s", code, errOut)
	}
	c := cmd.got
	if c.Argument("user") != "42" || c.Argument("subject") != "Hello" {
		t.Errorf("args: user=%q subject=%q", c.Argument("user"), c.Argument("subject"))
	}
	if c.Option("queue") != "high" || !c.Flag("dry-run") || strings.Join(c.Options("to"), ",") != "a@x.io,b@x.io" {
		t.Errorf("opts: queue=%q dry=%v to=%v", c.Option("queue"), c.Flag("dry-run"), c.Options("to"))
	}

	run(t, app, "", "mail:send", "7", "Custom subject")
	if cmd.got.Option("queue") != "default" || cmd.got.Flag("dry-run") || cmd.got.Argument("subject") != "Custom subject" {
		t.Errorf("defaults not applied: %v", cmd.got.in)
	}
}

func TestInputErrors(t *testing.T) {
	app := NewApplication("Test", "1.0")
	app.Add(&sendMail{})
	cases := map[string][]string{
		"missing argument": {"mail:send"},
		"too many":         {"mail:send", "1", "2", "3"},
		"unknown option":   {"mail:send", "1", "--nope"},
		"missing value":    {"mail:send", "1", "--queue"},
		"value on flag":    {"mail:send", "1", "--dry-run=yes"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			code, _, errOut := run(t, app, "", args...)
			if code != 1 || !strings.Contains(errOut, "Usage:") {
				t.Fatalf("code %d, stderr %q", code, errOut)
			}
		})
	}
}

func TestDoubleDashEndsOptions(t *testing.T) {
	var got []string
	app := NewApplication("Test", "1.0")
	app.Add(Func("echo {words*}", "Echo words", func(c *Context) error {
		got = c.Arguments("words")
		return nil
	}))
	run(t, app, "", "echo", "--", "--not-an-option", "x")
	if strings.Join(got, " ") != "--not-an-option x" {
		t.Fatalf("got %v", got)
	}
}

func TestSignatureErrors(t *testing.T) {
	for _, sig := range []string{
		"",
		"x {a?} {b}", // required after optional
		"x {a*} {b}", // after array
		"x {a} {a}",  // duplicate
		"x {--q|queue} {--q|quiet}",
		"x {--help}", // reserved
		"x {bad name}",
		"x {unclosed",
		"x {--ab|long}", // shortcut too long
	} {
		if _, err := parseSignature(sig); err == nil {
			t.Errorf("signature %q should be rejected", sig)
		}
	}
}

func TestListHelpAndSuggestions(t *testing.T) {
	app := NewApplication("Cogwheel", "0.2.0")
	app.Add(&sendMail{}, Func("about", "Show info", func(*Context) error { return nil }))

	_, out, _ := run(t, app, "")
	for _, want := range []string{"Cogwheel 0.2.0", "Available commands:", "about", " mail", "mail:send", "Send an email"} {
		if !strings.Contains(out, want) {
			t.Errorf("list missing %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "about") > strings.Index(out, "mail:send") {
		t.Error("un-namespaced commands should be listed first")
	}

	_, out, _ = run(t, app, "", "mail:send", "--help")
	for _, want := range []string{"mail:send [options] [--] <user> [<subject>]", "-Q, --queue=QUEUE", `[default: "default"]`, "(multiple values allowed)", "The ID of the user"} {
		if !strings.Contains(out, want) {
			t.Errorf("help missing %q:\n%s", want, out)
		}
	}
	_, out2, _ := run(t, app, "", "help", "mail:send")
	if out2 != out {
		t.Error("`help cmd` and `cmd --help` should match")
	}

	code, _, errOut := run(t, app, "", "mail:sned")
	if code != 1 || !strings.Contains(errOut, "Did you mean") || !strings.Contains(errOut, "mail:send") {
		t.Fatalf("suggestions: %d %q", code, errOut)
	}
}

func TestErrorsAndExitCodes(t *testing.T) {
	app := NewApplication("Test", "1")
	app.Add(
		Func("fail", "", func(*Context) error { return errors.New("database unreachable") }),
		Func("quit", "", func(*Context) error { return Exit(3) }),
	)
	code, _, errOut := run(t, app, "", "fail")
	if code != 1 || !strings.Contains(errOut, "database unreachable") {
		t.Fatalf("%d %q", code, errOut)
	}
	if code, _, _ := run(t, app, "", "quit"); code != 3 {
		t.Fatalf("Exit(3) gave %d", code)
	}
}

func TestFallbackAndBefore(t *testing.T) {
	app := NewApplication("Test", "1")
	booted := false
	app.Before = func(Command) error { booted = true; return nil }
	app.Fallback = func(_ context.Context, args []string) (int, bool) {
		return 42, args[0] == "project:thing"
	}
	app.Add(Func("noop", "", func(*Context) error { return nil }))

	if code, _, _ := run(t, app, "", "project:thing"); code != 42 {
		t.Fatalf("fallback code %d", code)
	}
	if code, _, _ := run(t, app, "", "unknown"); code != 1 {
		t.Fatalf("unhandled fallback should report not found, got %d", code)
	}
	run(t, app, "", "list")
	if booted {
		t.Fatal("Before must not run for list")
	}
	run(t, app, "", "noop")
	if !booted {
		t.Fatal("Before should run for commands")
	}
}

func TestPrompts(t *testing.T) {
	var name, color string
	var sure, again bool
	app := NewApplication("Test", "1")
	app.Add(Func("ask", "", func(c *Context) error {
		name = c.Ask("Name?", "anon")
		sure = c.Confirm("Sure?", false)
		color = c.Choice("Color?", []string{"red", "green", "blue"}, 0)
		again = c.Confirm("Again?", true) // input exhausted: default
		return nil
	}))
	run(t, app, "Ada\nmaybe\ny\n2\n", "ask")
	if name != "Ada" || !sure || color != "blue" || !again {
		t.Fatalf("name=%q sure=%v color=%q again=%v", name, sure, color, again)
	}

	run(t, app, "Ada\ny\n2\n", "ask", "--no-interaction")
	if name != "anon" || sure || color != "red" {
		t.Fatalf("--no-interaction should use defaults: %q %v %q", name, sure, color)
	}
}

func TestTableAndNoAnsi(t *testing.T) {
	var buf bytes.Buffer
	o := NewOutput(&buf)
	o.SetColor(true)
	o.Table([]string{"Name", "Count"}, [][]string{{o.Green("alpha"), "1"}, {"b", "200"}})
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	// Columns align on visible width even when cells contain color codes.
	if visibleLen(lines[1]) != visibleLen("  alpha  1") || !strings.HasPrefix(stripANSI(lines[2]), "  b      200") {
		t.Fatalf("misaligned table:\n%s", stripANSI(buf.String()))
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	esc := false
	for _, r := range s {
		switch {
		case r == '\x1b':
			esc = true
		case esc:
			if r == 'm' {
				esc = false
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

type flags struct{ got *Context }

func (f *flags) Signature() string {
	return `make:thing {name} {--m|migration} {--f|factory} {--c|controller} {--Q|queue=default}`
}
func (f *flags) Description() string     { return "Flags" }
func (f *flags) Handle(c *Context) error { f.got = c; return nil }

func TestBundledShortFlags(t *testing.T) {
	cmd := &flags{}
	app := NewApplication("Test", "1.0")
	app.Add(cmd)
	if code, _, e := run(t, app, "", "make:thing", "Post", "-mfc"); code != 0 {
		t.Fatalf("-mfc: %s", e)
	}
	if !cmd.got.Flag("migration") || !cmd.got.Flag("factory") || !cmd.got.Flag("controller") {
		t.Errorf("flags = %v", cmd.got.in.opts)
	}
	// A letter that isn't a flag, or one that takes a value, isn't bundled.
	if code, _, _ := run(t, app, "", "make:thing", "Post", "-mx"); code == 0 {
		t.Error("-mx should fail")
	}
	if code, _, _ := run(t, app, "", "make:thing", "Post", "-mQ"); code == 0 {
		t.Error("-mQ (Q takes a value) should fail")
	}
}
