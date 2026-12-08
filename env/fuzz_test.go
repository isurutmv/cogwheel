package env

import (
	"strings"
	"testing"
)

// FuzzParse parses arbitrary .env contents: errors are fine, panics aren't.
func FuzzParse(f *testing.F) {
	for _, s := range []string{"A=1\nB=\"two\\nlines\"\n", "export X=${Y:-default}", "C='single $NOEXPAND'", "D=\"unterminated", "=novalue", "E=${", "F=\"${F}\""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) { _, _ = Parse(strings.NewReader(s)) })
}
