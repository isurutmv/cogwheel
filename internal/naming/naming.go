// Package naming converts identifiers between Go, SQL and file naming styles. The
// CLI generators, the ORM code generator and the database scanner share it so a
// field, its column and its table always agree.
package naming

import (
	"strings"
	"unicode"
)

// Words splits "BlogPost", "blog_post", "blog-post" or "blog post" into
// ["blog", "post"]. Acronyms stay together: "HTTPServer" -> ["http", "server"],
// "UserID" -> ["user", "id"].
func Words(s string) []string {
	var out []string
	var cur []rune
	runes := []rune(s)
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	for i, r := range runes {
		switch {
		case r == '_' || r == '-' || r == ' ' || r == '.':
			flush()
		case unicode.IsUpper(r):
			if i > 0 && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1]) ||
				(i+1 < len(runes) && unicode.IsLower(runes[i+1]) && unicode.IsUpper(runes[i-1]))) {
				flush()
			}
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return out
}

// Studly converts to PascalCase: "blog_post" -> "BlogPost".
func Studly(s string) string {
	var b strings.Builder
	for _, w := range Words(s) {
		b.WriteString(strings.ToUpper(w[:1]) + w[1:])
	}
	return b.String()
}

// Camel converts to camelCase: "blog_post" -> "blogPost".
func Camel(s string) string {
	st := Studly(s)
	if st == "" {
		return st
	}
	return strings.ToLower(st[:1]) + st[1:]
}

// Snake converts to snake_case: "BlogPost" -> "blog_post", "UserID" -> "user_id".
func Snake(s string) string { return strings.Join(Words(s), "_") }

// Kebab converts to kebab-case: "BlogPost" -> "blog-post".
func Kebab(s string) string { return strings.Join(Words(s), "-") }

// Title converts to Title Case: "my-blog" -> "My Blog".
func Title(s string) string {
	ws := Words(s)
	for i, w := range ws {
		ws[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(ws, " ")
}

var irregular = map[string]string{
	"person": "people", "man": "men", "woman": "women", "child": "children",
	"tooth": "teeth", "foot": "feet", "mouse": "mice", "goose": "geese",
}

var uncountable = map[string]bool{
	"equipment": true, "information": true, "rice": true, "money": true, "species": true,
	"series": true, "fish": true, "sheep": true, "news": true, "data": true, "metadata": true,
}

// Plural applies English rules to the last word of s, keeping its case style:
// post -> posts, category -> categories, blog_post -> blog_posts, Person -> People.
func Plural(s string) string {
	return mapLastWord(s, func(w string) string {
		if uncountable[w] {
			return w
		}
		if p, ok := irregular[w]; ok {
			return p
		}
		switch {
		case strings.HasSuffix(w, "y") && len(w) > 1 && !strings.ContainsRune("aeiou", rune(w[len(w)-2])):
			return w[:len(w)-1] + "ies"
		case strings.HasSuffix(w, "s"), strings.HasSuffix(w, "x"), strings.HasSuffix(w, "z"),
			strings.HasSuffix(w, "ch"), strings.HasSuffix(w, "sh"):
			return w + "es"
		}
		return w + "s"
	})
}

// Singular reverses Plural: posts -> post, categories -> category, people -> person.
func Singular(s string) string {
	return mapLastWord(s, func(w string) string {
		if uncountable[w] {
			return w
		}
		for one, many := range irregular {
			if w == many {
				return one
			}
		}
		switch {
		case strings.HasSuffix(w, "ies") && len(w) > 3:
			return w[:len(w)-3] + "y"
		case strings.HasSuffix(w, "sses"), strings.HasSuffix(w, "xes"), strings.HasSuffix(w, "zes"),
			strings.HasSuffix(w, "ches"), strings.HasSuffix(w, "shes"), strings.HasSuffix(w, "uses"):
			return w[:len(w)-2]
		case strings.HasSuffix(w, "ss"), strings.HasSuffix(w, "us"), strings.HasSuffix(w, "is"):
			return w
		case strings.HasSuffix(w, "s") && len(w) > 1:
			return w[:len(w)-1]
		}
		return w
	})
}

// mapLastWord applies fn to the lower-cased last word of s and restores the case
// of the original word (lower, Title or UPPER).
func mapLastWord(s string, fn func(string) string) string {
	if s == "" {
		return s
	}
	start := len(s)
	for start > 0 {
		r := rune(s[start-1])
		if r == '_' || r == '-' || r == ' ' || r == '.' {
			break
		}
		start--
		if unicode.IsUpper(r) && start > 0 && !unicode.IsUpper(rune(s[start-1])) {
			break
		}
	}
	prefix, word := s[:start], s[start:]
	if word == "" {
		return s
	}
	out := fn(strings.ToLower(word))
	switch {
	case len(word) > 1 && strings.ToUpper(word) == word:
		out = strings.ToUpper(out)
	case unicode.IsUpper(rune(word[0])):
		out = strings.ToUpper(out[:1]) + out[1:]
	}
	return prefix + out
}
