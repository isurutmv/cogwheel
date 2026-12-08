package database

import (
	"strings"
	"testing"
)

// FuzzQuote checks that identifiers can't break out of their quotes, whatever
// they contain: each segment's inner quote characters come doubled.
func FuzzQuote(f *testing.F) {
	for _, s := range []string{"users", "users.id", `na"me`, "a`b", "x; DROP TABLE users", "users.name as author", "*", "a.*", `"`, ""} {
		f.Add(s, uint8(0))
		f.Add(s, uint8(1))
	}
	var grammars []*Grammar
	for _, driver := range []string{"postgres", "mysql", "sqlite"} {
		g, err := GrammarFor(driver)
		if err != nil {
			f.Fatal(err)
		}
		grammars = append(grammars, g)
	}
	f.Fuzz(func(t *testing.T, ident string, which uint8) {
		g := grammars[int(which)%len(grammars)]
		q := g.QuoteSegment(ident)
		inner := q[1 : len(q)-1]
		if strings.ReplaceAll(inner, string([]byte{g.quote, g.quote}), "") != strings.ReplaceAll(ident, string(g.quote), "") {
			t.Fatalf("%s: %q quoted as %s", g.driver, ident, q)
		}
		_ = g.Quote(ident)
	})
}
