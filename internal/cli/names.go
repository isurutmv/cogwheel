package cli

import (
	"go/token"
	"strings"

	"github.com/isurutmv/cogwheel/internal/naming"
)

func words(s string) []string { return naming.Words(s) }
func studly(s string) string  { return naming.Studly(s) }
func snake(s string) string   { return naming.Snake(s) }
func kebab(s string) string   { return naming.Kebab(s) }
func title(s string) string   { return naming.Title(s) }
func plural(s string) string  { return naming.Plural(s) }

// packageName turns a directory or module element into a valid Go package name.
func packageName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	name := strings.Trim(b.String(), "_")
	if name == "" {
		return "app"
	}
	if name[0] >= '0' && name[0] <= '9' {
		name = "app" + name
	}
	if token.IsKeyword(name) {
		name += "app"
	}
	return name
}

// validModulePath does a light sanity check of a Go module path.
func validModulePath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, "//") {
		return false
	}
	for _, r := range p {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("-._~/", r)
		if !ok {
			return false
		}
	}
	return true
}
