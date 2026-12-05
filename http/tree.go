package http

import (
	"errors"
	"fmt"
	"strings"
)

// Route patterns use whole-segment parameters:
//
//	/users/{id}            one segment
//	/files/{path...}       the rest of the path (catch-all, must be last)
//
// Matching priority is static > parameter > catch-all, with backtracking, so
// /users/new and /users/{id} coexist.

type tokenKind uint8

const (
	tokStatic tokenKind = iota
	tokParam
	tokCatchAll
)

type token struct {
	kind tokenKind
	text string // static text, or the parameter name
}

func parsePattern(p string) ([]token, []string, error) {
	if p == "" || p[0] != '/' {
		return nil, nil, errors.New("pattern must begin with '/'")
	}
	var (
		toks   []token
		names  []string
		static strings.Builder
	)
	flush := func() {
		if static.Len() > 0 {
			toks = append(toks, token{kind: tokStatic, text: static.String()})
			static.Reset()
		}
	}
	for i := 0; i < len(p); {
		switch p[i] {
		case '{':
			if p[i-1] != '/' {
				return nil, nil, errors.New("a parameter must be a whole path segment")
			}
			end := strings.IndexByte(p[i:], '}')
			if end < 0 {
				return nil, nil, errors.New("unclosed '{'")
			}
			name := p[i+1 : i+end]
			next := i + end + 1
			if next < len(p) && p[next] != '/' {
				return nil, nil, errors.New("a parameter must be a whole path segment")
			}
			kind := tokParam
			if base, ok := strings.CutSuffix(name, "..."); ok {
				name, kind = base, tokCatchAll
				if next != len(p) {
					return nil, nil, errors.New("a catch-all parameter must be the last segment")
				}
			}
			if !validParamName(name) {
				return nil, nil, fmt.Errorf("invalid parameter name %q", name)
			}
			for _, n := range names {
				if n == name {
					return nil, nil, fmt.Errorf("duplicate parameter %q", name)
				}
			}
			flush()
			toks = append(toks, token{kind: kind, text: name})
			names = append(names, name)
			i = next
		case '}':
			return nil, nil, errors.New("unexpected '}'")
		default:
			static.WriteByte(p[i])
			i++
		}
	}
	flush()
	return toks, names, nil
}

func validParamName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}

// tree holds the routes of one HTTP method. Fully static routes live in a map for
// O(1) lookups; routes with parameters live in a compressed radix tree.
type tree struct {
	static map[string]*Route
	root   node
}

func newTree() *tree {
	return &tree{static: make(map[string]*Route)}
}

func (t *tree) insert(toks []token, rt *Route) error {
	if len(rt.params) == 0 {
		if existing, ok := t.static[rt.pattern]; ok {
			return fmt.Errorf("route already registered as %q", existing.pattern)
		}
		t.static[rt.pattern] = rt
		return nil
	}
	n := &t.root
	for _, tk := range toks {
		switch tk.kind {
		case tokStatic:
			n = n.addStatic(tk.text)
		case tokParam:
			if n.param == nil {
				n.param = &node{}
			}
			n = n.param
		case tokCatchAll:
			if n.catchAll == nil {
				n.catchAll = &node{}
			}
			n = n.catchAll
		}
	}
	if n.route != nil {
		return fmt.Errorf("conflicts with existing route %q", n.route.pattern)
	}
	n.route = rt
	return nil
}

// find matches path, appending parameter values to vals. vals should have enough
// capacity for the largest route so matching does not allocate.
func (t *tree) find(path string, vals []string) (*Route, []string) {
	if rt, ok := t.static[path]; ok {
		return rt, vals
	}
	return t.root.lookup(path, vals)
}

type node struct {
	prefix   string  // static text matched by this node (empty for root/param nodes)
	indices  []byte  // first byte of each static child, for fast selection
	children []*node // static children
	param    *node   // {name} child
	catchAll *node   // {name...} child
	route    *Route  // route ending at this node, if any
}

// addStatic inserts s below n, splitting nodes where prefixes diverge, and returns
// the node at the end of s.
func (n *node) addStatic(s string) *node {
	for s != "" {
		idx := -1
		for i, b := range n.indices {
			if b == s[0] {
				idx = i
				break
			}
		}
		if idx < 0 {
			child := &node{prefix: s}
			n.indices = append(n.indices, s[0])
			n.children = append(n.children, child)
			return child
		}
		child := n.children[idx]
		l := commonPrefix(s, child.prefix)
		if l < len(child.prefix) {
			split := &node{
				prefix:   child.prefix[l:],
				indices:  child.indices,
				children: child.children,
				param:    child.param,
				catchAll: child.catchAll,
				route:    child.route,
			}
			*child = node{
				prefix:   child.prefix[:l],
				indices:  []byte{split.prefix[0]},
				children: []*node{split},
			}
		}
		s = s[l:]
		n = child
	}
	return n
}

func commonPrefix(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

// lookup matches path against n's children (n's own prefix is already consumed).
func (n *node) lookup(path string, vals []string) (*Route, []string) {
	if path == "" {
		if n.route != nil {
			return n.route, vals
		}
		if n.catchAll != nil && n.catchAll.route != nil {
			return n.catchAll.route, append(vals, "")
		}
		return nil, vals
	}

	// 1. Static children.
	c := path[0]
	for i, b := range n.indices {
		if b == c {
			child := n.children[i]
			if len(path) >= len(child.prefix) && path[:len(child.prefix)] == child.prefix {
				if rt, v := child.lookup(path[len(child.prefix):], vals); rt != nil {
					return rt, v
				}
			}
			break
		}
	}

	// 2. A parameter consumes one non-empty segment.
	if n.param != nil {
		end := strings.IndexByte(path, '/')
		if end < 0 {
			end = len(path)
		}
		if end > 0 {
			if rt, v := n.param.lookup(path[end:], append(vals, path[:end])); rt != nil {
				return rt, v
			}
		}
	}

	// 3. A catch-all consumes the rest.
	if n.catchAll != nil && n.catchAll.route != nil {
		return n.catchAll.route, append(vals, path)
	}
	return nil, vals
}
