package i18n

import (
	"strconv"
	"strings"
)

// choose picks the form of a plural message for n.
//
// Forms are separated by |. A form may start with {n} (exactly n) or [a,b]
// (from a to b; * for unbounded). Without those markers, the locale's plural
// rule picks the form by position.
func choose(msg string, n int, locale string) string {
	if !strings.Contains(msg, "|") && !strings.HasPrefix(msg, "{") && !strings.HasPrefix(msg, "[") {
		return msg
	}
	forms := strings.Split(msg, "|")
	var plain []string
	for _, f := range forms {
		f = strings.TrimSpace(f)
		if text, ok := matchInterval(f, n); ok {
			return text
		}
		if !hasInterval(f) {
			plain = append(plain, f)
		}
	}
	if len(plain) == 0 {
		return strings.TrimSpace(stripInterval(forms[len(forms)-1]))
	}
	i := pluralIndex(locale, n)
	if i >= len(plain) {
		i = len(plain) - 1
	}
	return plain[i]
}

func hasInterval(f string) bool {
	return (strings.HasPrefix(f, "{") && strings.Contains(f, "}")) || (strings.HasPrefix(f, "[") && strings.Contains(f, "]"))
}

func stripInterval(f string) string {
	f = strings.TrimSpace(f)
	if hasInterval(f) {
		end := strings.IndexAny(f, "}]")
		return f[end+1:]
	}
	return f
}

// matchInterval reports whether a form's {n} or [a,b] marker matches n.
func matchInterval(f string, n int) (string, bool) {
	if !hasInterval(f) {
		return "", false
	}
	end := strings.IndexAny(f, "}]")
	marker, text := f[1:end], strings.TrimSpace(f[end+1:])
	if f[0] == '{' {
		for _, v := range strings.Split(marker, ",") {
			if k, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && k == n {
				return text, true
			}
		}
		return "", false
	}
	lo, hi, ok := strings.Cut(marker, ",")
	if !ok {
		return "", false
	}
	inRange := func(bound string, cmp func(int) bool) bool {
		bound = strings.TrimSpace(bound)
		if bound == "*" {
			return true
		}
		v, err := strconv.Atoi(bound)
		return err == nil && cmp(v)
	}
	if inRange(lo, func(v int) bool { return n >= v }) && inRange(hi, func(v int) bool { return n <= v }) {
		return text, true
	}
	return "", false
}

// pluralIndex returns which form a language uses for n (after Laravel's
// MessageSelector, covering the common plural rules).
func pluralIndex(locale string, n int) int {
	lang, _, _ := strings.Cut(normalize(locale), "-")
	if n < 0 {
		n = -n
	}
	switch lang {
	case "az", "ja", "ko", "th", "tr", "vi", "zh", "id", "ms", "fa", "ka":
		return 0
	case "fr", "hy", "pt-br":
		if n <= 1 {
			return 0
		}
		return 1
	case "ru", "uk", "be", "sr", "hr", "bs":
		switch {
		case n%10 == 1 && n%100 != 11:
			return 0
		case n%10 >= 2 && n%10 <= 4 && (n%100 < 10 || n%100 >= 20):
			return 1
		}
		return 2
	case "cs", "sk":
		switch {
		case n == 1:
			return 0
		case n >= 2 && n <= 4:
			return 1
		}
		return 2
	case "pl":
		switch {
		case n == 1:
			return 0
		case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
			return 1
		}
		return 2
	case "lt":
		switch {
		case n%10 == 1 && n%100 != 11:
			return 0
		case n%10 >= 2 && (n%100 < 10 || n%100 >= 20):
			return 1
		}
		return 2
	case "ar":
		switch {
		case n == 0:
			return 0
		case n == 1:
			return 1
		case n == 2:
			return 2
		case n%100 >= 3 && n%100 <= 10:
			return 3
		case n%100 >= 11 && n%100 <= 99:
			return 4
		}
		return 5
	}
	if n == 1 {
		return 0
	}
	return 1
}
