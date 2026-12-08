package http

import (
	"fmt"
	"net/url"
	"reflect"
	"runtime"
	"strconv"
	"strings"
)

// Route is a registered route. Its methods are meant for configuration while
// routes are being registered:
//
//	r.Get("/posts/{post}", posts.Show).Name("posts.show").Middleware(cache)
type Route struct {
	methods    []string
	pattern    string
	name       string
	handler    HandlerFunc
	middleware []Middleware
	group      *Router
	core       *core
	tokens     []token
	params     []string
	chain      HandlerFunc
	label      string // handler description for listings, when the func name is unhelpful
	docs       *RouteDoc
}

// RouteInfo describes a route, for listings such as `route:list`.
type RouteInfo struct {
	Methods    []string
	Pattern    string
	Name       string
	Params     []string
	Middleware int    // number of middleware layers, including global and group middleware
	Handler    string // e.g. "controllers.(*PostController).Show" or "closure"
	File       string // where the handler is defined (editor tooling)
	Line       int
	Doc        RouteDoc `json:"-"`
}

// Name names the route so URLs can be generated with Router.URL. The group's name
// prefix is prepended. Duplicate names panic.
func (rt *Route) Name(name string) *Route {
	co := rt.core
	co.mu.Lock()
	defer co.mu.Unlock()
	if co.built.Load() {
		panic("cogwheel/http: cannot name routes after the router has started serving")
	}
	full := rt.group.namePrefix + name
	if existing, ok := co.names[full]; ok && existing != rt {
		panic(fmt.Sprintf("cogwheel/http: route name %q is already used by %q", full, existing.pattern))
	}
	if rt.name != "" {
		delete(co.names, rt.name)
	}
	rt.name = full
	co.names[full] = rt
	return rt
}

// Middleware adds route-specific middleware, which runs after global and group
// middleware.
func (rt *Route) Middleware(mw ...Middleware) *Route {
	co := rt.core
	co.mu.Lock()
	defer co.mu.Unlock()
	if co.built.Load() {
		panic("cogwheel/http: cannot add middleware after the router has started serving")
	}
	rt.middleware = append(rt.middleware, mw...)
	return rt
}

// Pattern returns the full path pattern, e.g. "/posts/{post}".
func (rt *Route) Pattern() string { return rt.pattern }

// Info describes the route.
func (rt *Route) Info() RouteInfo {
	file, line := funcLocation(rt.handler)
	return RouteInfo{
		Methods:    append([]string(nil), rt.methods...),
		Pattern:    rt.pattern,
		Name:       rt.name,
		Params:     append([]string(nil), rt.params...),
		Middleware: len(rt.middlewareStack()),
		Handler:    rt.handlerName(),
		File:       file,
		Line:       line,
		Doc:        rt.Doc(),
	}
}

func (rt *Route) handlerName() string {
	if rt.label != "" {
		return rt.label
	}
	return funcName(rt.handler)
}

// funcLocation returns where a function is defined: nothing for method values
// (ctl.Index), whose wrapper the compiler generates; tools find those by the
// handler's name.
func funcLocation(f any) (string, int) {
	fn := runtime.FuncForPC(reflect.ValueOf(f).Pointer())
	if fn == nil {
		return "", 0
	}
	file, line := fn.FileLine(fn.Entry())
	if strings.HasPrefix(file, "<") {
		return "", 0
	}
	return file, line
}

// funcName turns a function's runtime name into something readable:
// "example.com/blog/app/http/controllers.(*PostController).Show-fm" becomes
// "controllers.(*PostController).Show"; anonymous functions become "closure".
func funcName(f any) string {
	fn := runtime.FuncForPC(reflect.ValueOf(f).Pointer())
	if fn == nil {
		return "unknown"
	}
	name := strings.TrimSuffix(fn.Name(), "-fm")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if strings.Contains(name, ".func") {
		return "closure"
	}
	return name
}

// middlewareStack returns global, group and route middleware, outermost first.
func (rt *Route) middlewareStack() []Middleware {
	var levels [][]Middleware
	for g := rt.group; g != nil; g = g.parent {
		if len(g.middleware) > 0 {
			levels = append(levels, g.middleware)
		}
	}
	var all []Middleware
	for i := len(levels) - 1; i >= 0; i-- {
		all = append(all, levels[i]...)
	}
	return append(all, rt.middleware...)
}

// RouteKeyer lets a value decide how it appears in generated URLs. Models will
// implement it so you can write r.URL("posts.show", post).
type RouteKeyer interface {
	RouteKey() string
}

// URL builds this route's path from positional parameters.
func (rt *Route) URL(params ...any) (string, error) {
	if len(params) != len(rt.params) {
		return "", fmt.Errorf("cogwheel/http: route %q needs %d parameter(s) %v, got %d", rt.pattern, len(rt.params), rt.params, len(params))
	}
	var b strings.Builder
	i := 0
	for _, tk := range rt.tokens {
		switch tk.kind {
		case tokStatic:
			b.WriteString(tk.text)
		case tokParam:
			v := formatParam(params[i])
			if v == "" {
				return "", fmt.Errorf("cogwheel/http: route %q: parameter %q is empty", rt.pattern, tk.text)
			}
			b.WriteString(url.PathEscape(v))
			i++
		case tokCatchAll:
			segs := strings.Split(formatParam(params[i]), "/")
			for j, s := range segs {
				if j > 0 {
					b.WriteByte('/')
				}
				b.WriteString(url.PathEscape(s))
			}
			i++
		}
	}
	return b.String(), nil
}

func formatParam(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case uint:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case RouteKeyer:
		return x.RouteKey()
	case fmt.Stringer:
		return x.String()
	default:
		return fmt.Sprint(v)
	}
}
