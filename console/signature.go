package console

import (
	"fmt"
	"strings"
)

// A signature declares a command's name, arguments and options, Laravel style:
//
//	mail:send {user : The ID of the user}
//	          {subject? : Optional argument}
//	          {tags* : Array argument (takes the rest)}
//	          {--Q|queue=default : Option with a shortcut and default}
//	          {--dry-run : Boolean option}
//	          {--to=* : Option that can be given several times}
//
// Arguments: {name} required, {name?} optional, {name=default} optional with a
// default, {name*} one or more, {name?*} zero or more.
// Options: {--flag} boolean, {--name=} takes a value, {--name=default} value with a
// default, {--name=*} repeatable. A shortcut comes first: {--f|force}.
type signature struct {
	name    string
	args    []*argDef
	opts    []*optDef
	byLong  map[string]*optDef
	byShort map[string]*optDef
}

type argDef struct {
	name        string
	description string
	required    bool
	array       bool
	def         string
}

type optDef struct {
	name        string
	short       string
	description string
	takesValue  bool
	array       bool
	def         string
}

func parseSignature(s string) (*signature, error) {
	s = strings.TrimSpace(s)
	nameEnd := strings.IndexAny(s, " \t\n{")
	if nameEnd < 0 {
		nameEnd = len(s)
	}
	sig := &signature{name: s[:nameEnd], byLong: map[string]*optDef{}, byShort: map[string]*optDef{}}
	if sig.name == "" {
		return nil, fmt.Errorf("signature %q has no command name", s)
	}
	rest := s[nameEnd:]
	for {
		rest = strings.TrimSpace(rest)
		if rest == "" {
			break
		}
		if rest[0] != '{' {
			return nil, fmt.Errorf("signature %q: expected '{' near %q", s, rest)
		}
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return nil, fmt.Errorf("signature %q: unclosed '{'", s)
		}
		body := strings.TrimSpace(rest[1:end])
		rest = rest[end+1:]

		desc := ""
		if i := strings.Index(body, " : "); i >= 0 {
			body, desc = strings.TrimSpace(body[:i]), strings.TrimSpace(body[i+3:])
		}
		if strings.HasPrefix(body, "--") {
			o, err := parseOption(body[2:], desc)
			if err != nil {
				return nil, fmt.Errorf("signature %q: %w", s, err)
			}
			if o.name == "help" || o.short == "h" {
				return nil, fmt.Errorf("signature %q: --help/-h is reserved", s)
			}
			if _, dup := sig.byLong[o.name]; dup {
				return nil, fmt.Errorf("signature %q: duplicate option --%s", s, o.name)
			}
			if o.short != "" {
				if _, dup := sig.byShort[o.short]; dup {
					return nil, fmt.Errorf("signature %q: duplicate shortcut -%s", s, o.short)
				}
				sig.byShort[o.short] = o
			}
			sig.byLong[o.name] = o
			sig.opts = append(sig.opts, o)
			continue
		}
		a, err := parseArgument(body, desc)
		if err != nil {
			return nil, fmt.Errorf("signature %q: %w", s, err)
		}
		if n := len(sig.args); n > 0 {
			prev := sig.args[n-1]
			if prev.array {
				return nil, fmt.Errorf("signature %q: no arguments may follow array argument %q", s, prev.name)
			}
			if !prev.required && a.required {
				return nil, fmt.Errorf("signature %q: required argument %q follows an optional one", s, a.name)
			}
		}
		for _, existing := range sig.args {
			if existing.name == a.name {
				return nil, fmt.Errorf("signature %q: duplicate argument %q", s, a.name)
			}
		}
		sig.args = append(sig.args, a)
	}
	return sig, nil
}

func parseArgument(body, desc string) (*argDef, error) {
	a := &argDef{description: desc, required: true}
	if name, def, ok := strings.Cut(body, "="); ok {
		a.required, a.def, body = false, def, name
	}
	for {
		switch {
		case strings.HasSuffix(body, "*"):
			a.array, body = true, body[:len(body)-1]
			continue
		case strings.HasSuffix(body, "?"):
			a.required, body = false, body[:len(body)-1]
			continue
		}
		break
	}
	if !validName(body) {
		return nil, fmt.Errorf("invalid argument name %q", body)
	}
	a.name = body
	return a, nil
}

func parseOption(body, desc string) (*optDef, error) {
	o := &optDef{description: desc}
	if short, long, ok := strings.Cut(body, "|"); ok {
		if len(short) != 1 {
			return nil, fmt.Errorf("option shortcut %q must be one character", short)
		}
		o.short, body = short, long
	}
	if name, def, ok := strings.Cut(body, "="); ok {
		o.takesValue, body = true, name
		if def == "*" {
			o.array = true
		} else {
			o.def = def
		}
	}
	if !validName(body) {
		return nil, fmt.Errorf("invalid option name %q", body)
	}
	o.name = body
	return o, nil
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c == '_' || c == '-' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}

// input is the parsed command line.
type input struct {
	args map[string][]string
	opts map[string][]string
	help bool
}

func (sig *signature) parse(argv []string) (*input, error) {
	in := &input{args: map[string][]string{}, opts: map[string][]string{}}
	var positional []string
	onlyArgs := false
	for i := 0; i < len(argv); i++ {
		tok := argv[i]
		switch {
		case onlyArgs || tok == "-" || !strings.HasPrefix(tok, "-"):
			positional = append(positional, tok)
		case tok == "--":
			onlyArgs = true
		case tok == "--help" || tok == "-h":
			in.help = true
		default:
			var (
				o     *optDef
				value string
				has   bool
			)
			if strings.HasPrefix(tok, "--") {
				name := tok[2:]
				name, value, has = strings.Cut(name, "=")
				o = sig.byLong[name]
				if o == nil {
					return nil, fmt.Errorf("the \"--%s\" option does not exist", name)
				}
			} else {
				name := tok[1:]
				name, value, has = strings.Cut(name, "=")
				o = sig.byShort[name]
				if o == nil && !has && sig.allFlags(name) {
					// Bundled flags: -mfc is -m -f -c.
					for _, r := range name {
						in.opts[sig.byShort[string(r)].name] = []string{"true"}
					}
					continue
				}
				if o == nil {
					return nil, fmt.Errorf("the \"-%s\" option does not exist", name)
				}
			}
			if !o.takesValue {
				if has {
					return nil, fmt.Errorf("the \"--%s\" option does not accept a value", o.name)
				}
				in.opts[o.name] = []string{"true"}
				continue
			}
			if !has {
				if i+1 >= len(argv) {
					return nil, fmt.Errorf("the \"--%s\" option requires a value", o.name)
				}
				i++
				value = argv[i]
			}
			if o.array {
				in.opts[o.name] = append(in.opts[o.name], value)
			} else {
				in.opts[o.name] = []string{value}
			}
		}
	}
	if in.help {
		return in, nil
	}

	for _, a := range sig.args {
		if a.array {
			if len(positional) == 0 && a.required {
				return nil, fmt.Errorf("not enough arguments (missing: %q)", a.name)
			}
			in.args[a.name] = positional
			positional = nil
			continue
		}
		if len(positional) == 0 {
			if a.required {
				return nil, fmt.Errorf("not enough arguments (missing: %q)", a.name)
			}
			if a.def != "" {
				in.args[a.name] = []string{a.def}
			}
			continue
		}
		in.args[a.name] = []string{positional[0]}
		positional = positional[1:]
	}
	if len(positional) > 0 {
		return nil, fmt.Errorf("too many arguments: %q", strings.Join(positional, " "))
	}
	for _, o := range sig.opts {
		if _, set := in.opts[o.name]; !set && o.def != "" {
			in.opts[o.name] = []string{o.def}
		}
	}
	return in, nil
}

// synopsis renders the usage line, e.g. "mail:send [options] [--] <user> [<subject>]".
func (sig *signature) synopsis() string {
	var b strings.Builder
	b.WriteString(sig.name)
	if len(sig.opts) > 0 {
		b.WriteString(" [options]")
	}
	if len(sig.args) > 0 {
		b.WriteString(" [--]")
	}
	for _, a := range sig.args {
		arg := "<" + a.name + ">"
		if a.array {
			arg += "..."
		}
		if !a.required {
			arg = "[" + arg + "]"
		}
		b.WriteString(" " + arg)
	}
	return b.String()
}

// allFlags reports whether every letter of s is the shortcut of an option that
// takes no value, so "-mfc" can mean "-m -f -c".
func (sig *signature) allFlags(s string) bool {
	if len(s) < 2 {
		return false
	}
	for _, r := range s {
		o := sig.byShort[string(r)]
		if o == nil || o.takesValue {
			return false
		}
	}
	return true
}
