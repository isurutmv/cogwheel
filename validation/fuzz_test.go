package validation

import (
	"context"
	"testing"
)

// FuzzRules validates arbitrary values against arbitrary rule strings: bad
// rules are errors and bad values are validation errors, never panics.
func FuzzRules(f *testing.F) {
	for _, s := range []string{"required|max:255", "email", "in:a,b", "between:1,5", "regex:/^[a-z]+$/", "min:", "max:abc", "date", "regex:/(/", "size:-1", "digits:3", "uuid", "url"} {
		f.Add(s, "hello@example.com", int64(7))
	}
	f.Fuzz(func(t *testing.T, rules, s string, n int64) {
		_ = parseRules(rules)
		_ = Map(context.Background(), map[string]any{"s": s, "n": n, "list": []string{s}}, map[string]string{
			"s": rules, "n": rules, "list": rules,
		})
	})
}
