package env_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/env"
)

func TestParse(t *testing.T) {
	t.Setenv("COGWHEEL_TEST_HOME", "/home/ada")
	src := `
# a comment
APP_NAME=Cogwheel
export APP_ENV=local
SPACED =  padded value   # trailing comment
EMPTY=
SINGLE='literal $COGWHEEL_TEST_HOME \n'
DOUBLE="tab\there \"quoted\" ${COGWHEEL_TEST_HOME}"
BARE=$COGWHEEL_TEST_HOME/bin
REF=${APP_NAME}-app
DEFAULT=${COGWHEEL_TEST_MISSING:-8000}
URL=http://example.com/#anchor
MULTI="line one
line two"
HASH="value # not a comment"
`
	got, err := env.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"APP_NAME": "Cogwheel",
		"APP_ENV":  "local",
		"SPACED":   "padded value",
		"EMPTY":    "",
		"SINGLE":   `literal $COGWHEEL_TEST_HOME \n`,
		"DOUBLE":   "tab\there \"quoted\" /home/ada",
		"BARE":     "/home/ada/bin",
		"REF":      "Cogwheel-app",
		"DEFAULT":  "8000",
		"URL":      "http://example.com/#anchor",
		"MULTI":    "line one\nline two",
		"HASH":     "value # not a comment",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("parsed %d keys, want %d: %v", len(got), len(want), got)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"no equals":    "JUSTAKEY",
		"bad key":      "1ABC=x",
		"unterminated": `A="never closed`,
		"trailing":     `A="x" garbage`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := env.Parse(strings.NewReader(src)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestLoadDoesNotOverrideExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("COGWHEEL_A=file\nCOGWHEEL_B=file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COGWHEEL_A", "process")
	t.Setenv("COGWHEEL_B", "") // set but empty still counts as set
	os.Unsetenv("COGWHEEL_B")
	t.Cleanup(func() { os.Unsetenv("COGWHEEL_B") })

	if err := env.Load(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("COGWHEEL_A"); got != "process" {
		t.Fatalf("COGWHEEL_A = %q, process env must win", got)
	}
	if got := os.Getenv("COGWHEEL_B"); got != "file" {
		t.Fatalf("COGWHEEL_B = %q", got)
	}

	if err := env.Overload(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("COGWHEEL_A"); got != "file" {
		t.Fatalf("Overload should replace: got %q", got)
	}
}

func TestLoadMissingFile(t *testing.T) {
	err := env.Load(filepath.Join(t.TempDir(), "nope.env"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want fs.ErrNotExist", err)
	}
}

func TestTypedGetters(t *testing.T) {
	t.Setenv("T_STR", "hello")
	t.Setenv("T_BOOL", "Yes")
	t.Setenv("T_BAD_BOOL", "maybe")
	t.Setenv("T_INT", " 42 ")
	t.Setenv("T_BAD_INT", "x")
	t.Setenv("T_FLOAT", "1.5")
	t.Setenv("T_DUR", "1m30s")
	t.Setenv("T_DUR_SECS", "15")
	t.Setenv("T_LIST", "a, b,,c ")

	if env.String("T_STR", "d") != "hello" || env.String("T_UNSET", "d") != "d" {
		t.Error("String")
	}
	if !env.Bool("T_BOOL", false) || !env.Bool("T_BAD_BOOL", true) || env.Bool("T_UNSET", false) {
		t.Error("Bool")
	}
	if env.Int("T_INT", 0) != 42 || env.Int("T_BAD_INT", 7) != 7 {
		t.Error("Int")
	}
	if env.Int64("T_INT", 0) != 42 || env.Float("T_FLOAT", 0) != 1.5 {
		t.Error("Int64/Float")
	}
	if env.Duration("T_DUR", 0) != 90*time.Second || env.Duration("T_DUR_SECS", 0) != 15*time.Second {
		t.Error("Duration")
	}
	if got := env.Strings("T_LIST", nil); strings.Join(got, "|") != "a|b|c" {
		t.Errorf("Strings = %v", got)
	}
	defer func() {
		if recover() == nil {
			t.Error("Must should panic for unset variables")
		}
	}()
	env.Must("T_DEFINITELY_UNSET")
}
