package database

import (
	"fmt"
	"strconv"
	"strings"
)

// Driver names.
const (
	SQLite   = "sqlite"
	Postgres = "postgres"
	MySQL    = "mysql"
)

// Grammar holds the SQL dialect differences between drivers: identifier quoting,
// placeholders and a few keywords.
type Grammar struct {
	driver string
	quote  byte
}

var (
	sqliteGrammar   = &Grammar{driver: SQLite, quote: '"'}
	postgresGrammar = &Grammar{driver: Postgres, quote: '"'}
	mysqlGrammar    = &Grammar{driver: MySQL, quote: '`'}
)

// GrammarFor returns the grammar of a driver: "sqlite", "postgres" or "mysql"
// (aliases such as "pgsql" and "mariadb" are accepted).
func GrammarFor(driver string) (*Grammar, error) {
	switch normalizeDriver(driver) {
	case SQLite:
		return sqliteGrammar, nil
	case Postgres:
		return postgresGrammar, nil
	case MySQL:
		return mysqlGrammar, nil
	}
	return nil, fmt.Errorf("database: unsupported driver %q (use sqlite, postgres or mysql)", driver)
}

func normalizeDriver(d string) string {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case "sqlite", "sqlite3":
		return SQLite
	case "postgres", "postgresql", "pgsql", "pg", "pgx":
		return Postgres
	case "mysql", "mariadb":
		return MySQL
	}
	return ""
}

// Driver returns "sqlite", "postgres" or "mysql".
func (g *Grammar) Driver() string { return g.driver }

// Quote quotes an identifier for the driver. It understands qualified names
// ("users.id"), stars ("users.*") and aliases ("users.name as author"). Any
// string is safe to pass: embedded quote characters are escaped.
func (g *Grammar) Quote(ident string) string {
	var b strings.Builder
	g.writeQuoted(&b, ident)
	return b.String()
}

func (g *Grammar) writeQuoted(b *strings.Builder, ident string) {
	ident = strings.TrimSpace(ident)
	if i := indexAlias(ident); i >= 0 {
		g.writeQuoted(b, ident[:i])
		b.WriteString(" AS ")
		g.writeSegment(b, strings.TrimSpace(ident[i+4:]))
		return
	}
	for i, seg := range strings.Split(ident, ".") {
		if i > 0 {
			b.WriteByte('.')
		}
		if seg == "*" {
			b.WriteByte('*')
			continue
		}
		g.writeSegment(b, seg)
	}
}

// QuoteSegment quotes a single name without splitting on dots.
func (g *Grammar) QuoteSegment(name string) string {
	var b strings.Builder
	g.writeSegment(&b, name)
	return b.String()
}

func (g *Grammar) writeSegment(b *strings.Builder, seg string) {
	q := g.quote
	b.WriteByte(q)
	for i := 0; i < len(seg); i++ {
		if seg[i] == q {
			b.WriteByte(q)
		}
		b.WriteByte(seg[i])
	}
	b.WriteByte(q)
}

// indexAlias finds " as " (any case) in an identifier.
func indexAlias(s string) int {
	for i := 0; i+4 <= len(s); i++ {
		if s[i] == ' ' && s[i+3] == ' ' && (s[i+1]|0x20) == 'a' && (s[i+2]|0x20) == 's' {
			return i
		}
	}
	return -1
}

// QuoteString renders a string literal ('it”s'). Prefer bindings; this exists
// for DDL, where drivers don't accept placeholders.
func (g *Grammar) QuoteString(s string) string {
	s = strings.ReplaceAll(s, "'", "''")
	if g.driver == MySQL {
		s = strings.ReplaceAll(s, `\`, `\\`)
	}
	return "'" + s + "'"
}

// Rebind rewrites `?` placeholders for the driver ($1, $2... on PostgreSQL) and
// turns `??` into a literal `?`. Question marks inside quoted strings,
// identifiers and comments are left alone.
func (g *Grammar) Rebind(query string) string {
	if !strings.Contains(query, "?") {
		return query
	}
	if g.driver != Postgres && !strings.Contains(query, "??") {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	for i := 0; i < len(query); i++ {
		ch := query[i]
		switch ch {
		case '\'', '"', '`':
			j := skipQuoted(query, i, ch)
			b.WriteString(query[i:j])
			i = j - 1
		case '-':
			if i+1 < len(query) && query[i+1] == '-' {
				j := strings.IndexByte(query[i:], '\n')
				if j < 0 {
					j = len(query) - i
				}
				b.WriteString(query[i : i+j])
				i += j - 1
				continue
			}
			b.WriteByte(ch)
		case '/':
			if i+1 < len(query) && query[i+1] == '*' {
				j := strings.Index(query[i+2:], "*/")
				end := len(query)
				if j >= 0 {
					end = i + 2 + j + 2
				}
				b.WriteString(query[i:end])
				i = end - 1
				continue
			}
			b.WriteByte(ch)
		case '?':
			if i+1 < len(query) && query[i+1] == '?' {
				b.WriteByte('?')
				i++
				continue
			}
			if g.driver == Postgres {
				n++
				b.WriteByte('$')
				b.WriteString(strconv.Itoa(n))
			} else {
				b.WriteByte('?')
			}
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// skipQuoted returns the index just past the quoted section starting at i.
// Doubled quote characters are escapes.
func skipQuoted(s string, i int, q byte) int {
	for j := i + 1; j < len(s); j++ {
		if s[j] == '\\' && q != '"' && j+1 < len(s) {
			j++
			continue
		}
		if s[j] == q {
			if j+1 < len(s) && s[j+1] == q {
				j++
				continue
			}
			return j + 1
		}
	}
	return len(s)
}

var operators = map[string]string{
	"=": "=", "<": "<", ">": ">", "<=": "<=", ">=": ">=", "<>": "<>", "!=": "!=", "<=>": "<=>",
	"like": "LIKE", "not like": "NOT LIKE", "ilike": "ILIKE", "not ilike": "NOT ILIKE",
	"is": "IS", "is not": "IS NOT", "regexp": "REGEXP", "not regexp": "NOT REGEXP",
	"similar to": "SIMILAR TO", "not similar to": "NOT SIMILAR TO",
	"~": "~", "~*": "~*", "!~": "!~", "!~*": "!~*",
	"&": "&", "|": "|", "^": "^", "<<": "<<", ">>": ">>",
	"@>": "@>", "<@": "<@", "&&": "&&",
}

// operator validates and normalizes a comparison operator. ILIKE becomes LIKE
// outside PostgreSQL (MySQL and SQLite compare case-insensitively by default).
func (g *Grammar) operator(op string) (string, bool) {
	key := strings.Join(strings.Fields(strings.ToLower(op)), " ")
	out, ok := operators[key]
	if ok && g.driver != Postgres {
		switch out {
		case "ILIKE":
			out = "LIKE"
		case "NOT ILIKE":
			out = "NOT LIKE"
		}
	}
	return out, ok
}

func (g *Grammar) random() string {
	if g.driver == MySQL {
		return "RAND()"
	}
	return "RANDOM()"
}
