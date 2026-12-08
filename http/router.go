package http

import (
	"fmt"
	"log/slog"
	nethttp "net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// Router registers routes and dispatches requests. It implements http.Handler.
//
// Groups share the same underlying route table; a group only adds a path prefix,
// a route-name prefix and middleware:
//
//	r := http.NewRouter()
//	r.Use(middleware.Recover())                 // global
//	r.Get("/", home).Name("home")
//
//	r.Middleware(auth).Group("/admin", func(r *http.Router) {
//		r.Resource("posts", &PostController{})  // admin routes, behind auth
//	})
//
// Routes are compiled (middleware chains are composed) when the router first serves
// a request or when Build is called. Registering routes after that panics.
type Router struct {
	core       *core
	parent     *Router
	prefix     string
	namePrefix string
	middleware []Middleware
	doc        *groupDoc
}

// Method indexes for the fixed-size tree array.
const (
	mGet = iota
	mHead
	mPost
	mPut
	mPatch
	mDelete
	mOptions
	mConnect
	mTrace
	methodCount
)

var methodNames = [methodCount]string{
	MethodGet, MethodHead, MethodPost, MethodPut, MethodPatch,
	MethodDelete, MethodOptions, MethodConnect, MethodTrace,
}

func methodIndex(m string) int {
	switch m {
	case MethodGet:
		return mGet
	case MethodHead:
		return mHead
	case MethodPost:
		return mPost
	case MethodPut:
		return mPut
	case MethodPatch:
		return mPatch
	case MethodDelete:
		return mDelete
	case MethodOptions:
		return mOptions
	case MethodConnect:
		return mConnect
	case MethodTrace:
		return mTrace
	}
	return -1
}

type core struct {
	mu    sync.Mutex
	built atomic.Bool

	root      *Router
	trees     [methodCount]*tree
	custom    map[string]*tree
	routes    []*Route
	names     map[string]*Route
	pre       []Middleware
	maxParams int

	notFound         HandlerFunc
	methodNotAllowed HandlerFunc
	errorHandler     ErrorHandler
	renderer         Renderer
	logger           *slog.Logger
	debug            bool
	redirectSlash    bool
	handleOptions    bool
	trustProxy       bool

	preChain              HandlerFunc
	notFoundChain         HandlerFunc
	methodNotAllowedChain HandlerFunc
	optionsChain          HandlerFunc
	redirectChain         HandlerFunc
	pool                  sync.Pool
}

// NewRouter returns an empty router with sensible defaults: trailing-slash
// redirects and automatic OPTIONS responses are on, debug mode is off.
func NewRouter() *Router {
	co := &core{
		custom:        make(map[string]*tree),
		names:         make(map[string]*Route),
		errorHandler:  DefaultErrorHandler,
		redirectSlash: true,
		handleOptions: true,
	}
	co.notFound = func(*Context) error { return ErrNotFound }
	co.methodNotAllowed = func(*Context) error { return ErrMethodNotAllowed }
	r := &Router{core: co}
	co.root = r
	return r
}

// ---- Configuration ----------------------------------------------------------

// SetDebug toggles debug mode, which enables detailed error pages. Never enable it
// in production.
func (r *Router) SetDebug(on bool) { r.core.debug = on }

// Debug reports whether debug mode is on.
func (r *Router) Debug() bool { return r.core.debug }

// SetLogger sets the logger used for error reporting. Defaults to slog.Default().
func (r *Router) SetLogger(l *slog.Logger) { r.core.logger = l }

// Logger returns the router's logger.
func (r *Router) Logger() *slog.Logger {
	if r.core.logger != nil {
		return r.core.logger
	}
	return slog.Default()
}

// SetErrorHandler replaces DefaultErrorHandler.
func (r *Router) SetErrorHandler(h ErrorHandler) {
	if h == nil {
		h = DefaultErrorHandler
	}
	r.core.errorHandler = h
}

// SetNotFound sets the handler for unmatched paths. Global middleware still runs.
func (r *Router) SetNotFound(h HandlerFunc) {
	r.mustNotBeBuilt("SetNotFound")
	r.core.notFound = h
}

// SetMethodNotAllowed sets the handler for paths that exist under other methods.
// The Allow header is set before it runs.
func (r *Router) SetMethodNotAllowed(h HandlerFunc) {
	r.mustNotBeBuilt("SetMethodNotAllowed")
	r.core.methodNotAllowed = h
}

// SetRedirectTrailingSlash controls whether /users/ redirects to /users (and vice
// versa) when only the other form is registered. Default: on.
func (r *Router) SetRedirectTrailingSlash(on bool) { r.core.redirectSlash = on }

// SetHandleOptions controls automatic OPTIONS responses with an Allow header.
// Default: on.
func (r *Router) SetHandleOptions(on bool) { r.core.handleOptions = on }

// SetTrustProxy makes Context.IP and Context.Scheme honor X-Forwarded-For and
// X-Forwarded-Proto. Only enable it behind a proxy you control.
func (r *Router) SetTrustProxy(on bool) { r.core.trustProxy = on }

// ---- Middleware and groups --------------------------------------------------

// Use appends middleware at this level. On the root router it is global and also
// wraps 404, 405 and OPTIONS responses; on a group it applies to the group's routes.
// Order of Use calls relative to route registration does not matter.
func (r *Router) Use(mw ...Middleware) {
	r.mustNotBeBuilt("Use")
	r.middleware = append(r.middleware, mw...)
}

// Pre registers middleware that runs before routing, so it may change the method or
// path (for example method spoofing or path normalization).
func (r *Router) Pre(mw ...Middleware) {
	r.mustNotBeBuilt("Pre")
	r.core.pre = append(r.core.pre, mw...)
}

// Middleware returns a group that applies mw to every route registered on it.
func (r *Router) Middleware(mw ...Middleware) *Router {
	child := r.child()
	child.middleware = mw
	return child
}

// Prefix returns a group whose routes are prefixed with p.
func (r *Router) Prefix(p string) *Router {
	child := r.child()
	child.prefix = joinPath(r.prefix, p)
	return child
}

// Name returns a group whose route names are prefixed, e.g. Name("admin.").
func (r *Router) Name(prefix string) *Router {
	child := r.child()
	child.namePrefix = r.namePrefix + prefix
	return child
}

// Group calls fn with a group prefixed by prefix.
func (r *Router) Group(prefix string, fn func(r *Router)) {
	fn(r.Prefix(prefix))
}

func (r *Router) child() *Router {
	return &Router{core: r.core, parent: r, prefix: r.prefix, namePrefix: r.namePrefix}
}

// ---- Route registration -----------------------------------------------------

// Get registers a GET route. It also answers HEAD requests.
func (r *Router) Get(path string, h HandlerFunc) *Route {
	return r.Match([]string{MethodGet, MethodHead}, path, h)
}

// Head registers a HEAD route.
func (r *Router) Head(path string, h HandlerFunc) *Route { return r.Handle(MethodHead, path, h) }

// Post registers a POST route.
func (r *Router) Post(path string, h HandlerFunc) *Route { return r.Handle(MethodPost, path, h) }

// Put registers a PUT route.
func (r *Router) Put(path string, h HandlerFunc) *Route { return r.Handle(MethodPut, path, h) }

// Patch registers a PATCH route.
func (r *Router) Patch(path string, h HandlerFunc) *Route { return r.Handle(MethodPatch, path, h) }

// Delete registers a DELETE route.
func (r *Router) Delete(path string, h HandlerFunc) *Route { return r.Handle(MethodDelete, path, h) }

// Options registers an OPTIONS route.
func (r *Router) Options(path string, h HandlerFunc) *Route { return r.Handle(MethodOptions, path, h) }

// Any registers a route for GET, HEAD, POST, PUT, PATCH, DELETE and OPTIONS.
func (r *Router) Any(path string, h HandlerFunc) *Route {
	return r.Match([]string{MethodGet, MethodHead, MethodPost, MethodPut, MethodPatch, MethodDelete, MethodOptions}, path, h)
}

// Handle registers a route for a single method, including custom methods.
func (r *Router) Handle(method, path string, h HandlerFunc) *Route {
	return r.Match([]string{method}, path, h)
}

// Match registers one route for several methods.
func (r *Router) Match(methods []string, path string, h HandlerFunc) *Route {
	co := r.core
	co.mu.Lock()
	defer co.mu.Unlock()
	if co.built.Load() {
		panic("cogwheel/http: cannot register routes after the router has started serving")
	}
	if h == nil {
		panic("cogwheel/http: nil handler for " + path)
	}
	full := joinPath(r.prefix, path)
	toks, params, err := parsePattern(full)
	if err != nil {
		panic(fmt.Sprintf("cogwheel/http: invalid route %q: %v", full, err))
	}

	ms := make([]string, 0, len(methods))
	for _, m := range methods {
		m = strings.ToUpper(m)
		if m != "" && !slices.Contains(ms, m) {
			ms = append(ms, m)
		}
	}
	if len(ms) == 0 {
		panic("cogwheel/http: no methods for " + full)
	}

	rt := &Route{methods: ms, pattern: full, handler: h, group: r, core: co, tokens: toks, params: params}
	for _, m := range ms {
		if err := co.treeFor(m).insert(toks, rt); err != nil {
			panic(fmt.Sprintf("cogwheel/http: %s %s: %v", m, full, err))
		}
	}
	co.routes = append(co.routes, rt)
	co.maxParams = max(co.maxParams, len(params))
	return rt
}

func (co *core) treeFor(method string) *tree {
	if i := methodIndex(method); i >= 0 {
		if co.trees[i] == nil {
			co.trees[i] = newTree()
		}
		return co.trees[i]
	}
	t := co.custom[method]
	if t == nil {
		t = newTree()
		co.custom[method] = t
	}
	return t
}

func (co *core) lookupTree(method string) *tree {
	if i := methodIndex(method); i >= 0 {
		return co.trees[i]
	}
	return co.custom[method]
}

func joinPath(prefix, p string) string {
	prefix = strings.TrimRight(prefix, "/")
	if p == "" || p == "/" {
		if prefix == "" {
			return "/"
		}
		return prefix
	}
	if p[0] != '/' {
		p = "/" + p
	}
	return prefix + p
}

func (r *Router) mustNotBeBuilt(op string) {
	if r.core.built.Load() {
		panic("cogwheel/http: " + op + " called after the router has started serving")
	}
}

// ---- Introspection and URL generation ---------------------------------------

// Routes describes every registered route, in registration order.
func (r *Router) Routes() []RouteInfo {
	r.core.mu.Lock()
	defer r.core.mu.Unlock()
	out := make([]RouteInfo, len(r.core.routes))
	for i, rt := range r.core.routes {
		out[i] = rt.Info()
	}
	return out
}

// Lookup returns the route registered under name.
func (r *Router) Lookup(name string) (*Route, bool) {
	rt, ok := r.core.names[name]
	return rt, ok
}

// URL builds the path for a named route. Parameters are given in the order they
// appear in the pattern:
//
//	r.URL("posts.comments.show", post.ID, comment.ID) // "/posts/7/comments/3"
func (r *Router) URL(name string, params ...any) (string, error) {
	rt, ok := r.core.names[name]
	if !ok {
		return "", fmt.Errorf("cogwheel/http: no route named %q", name)
	}
	return rt.URL(params...)
}

// ---- Serving ----------------------------------------------------------------

// Build composes every middleware chain. It runs automatically on the first request;
// call it explicitly to fail fast at startup.
func (r *Router) Build() { r.core.build() }

func (co *core) build() {
	co.mu.Lock()
	defer co.mu.Unlock()
	if co.built.Load() {
		return
	}
	for _, rt := range co.routes {
		rt.chain = compose(rt.middlewareStack(), rt.handler)
	}
	global := co.root.middleware
	co.notFoundChain = compose(global, co.notFound)
	methodNotAllowed := co.methodNotAllowed
	co.methodNotAllowedChain = compose(global, func(c *Context) error {
		c.SetHeader("Allow", c.allow)
		return methodNotAllowed(c)
	})
	co.optionsChain = compose(global, func(c *Context) error {
		c.SetHeader("Allow", c.allow)
		return c.NoContent(StatusNoContent)
	})
	co.redirectChain = compose(global, redirectSlash)
	if len(co.pre) > 0 {
		co.preChain = compose(co.pre, co.serve)
	}
	maxParams := co.maxParams
	co.pool.New = func() any {
		return &Context{core: co, params: make([]string, 0, maxParams)}
	}
	co.built.Store(true)
}

func compose(mws []Middleware, h HandlerFunc) HandlerFunc {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// ServeHTTP dispatches the request to the matching route.
func (r *Router) ServeHTTP(w nethttp.ResponseWriter, req *nethttp.Request) {
	co := r.core
	if !co.built.Load() {
		co.build()
	}
	c := co.pool.Get().(*Context)
	c.reset(w, req)

	var err error
	if co.preChain != nil {
		err = co.preChain(c)
	} else {
		err = co.serve(c)
	}
	if err != nil {
		c.Error(err)
	}

	c.release()
	co.pool.Put(c)
}

func (co *core) serve(c *Context) error {
	return co.dispatch(c)(c)
}

func (co *core) dispatch(c *Context) HandlerFunc {
	method := c.req.Method
	path := c.req.URL.Path
	if path == "" {
		path = "/"
	}
	t := co.lookupTree(method)
	if t != nil {
		if rt, vals := t.find(path, c.params[:0]); rt != nil {
			c.route = rt
			c.params = vals
			return rt.chain
		}
	}
	if co.redirectSlash && t != nil {
		if alt := slashAlternative(t, path, c.params[:0]); alt != "" {
			c.redirect = alt
			return co.redirectChain
		}
	}
	if allow := co.allowed(path, c.params[:0]); allow != "" {
		c.allow = allow
		if method == MethodOptions && co.handleOptions {
			return co.optionsChain
		}
		return co.methodNotAllowedChain
	}
	return co.notFoundChain
}

// slashAlternative returns path with its trailing slash toggled if that form is
// registered. Paths that could become protocol-relative URLs ("//evil.com") are
// never redirected.
func slashAlternative(t *tree, path string, scratch []string) string {
	if len(path) < 2 || path[1] == '/' || path[1] == '\\' {
		return ""
	}
	var alt string
	if path[len(path)-1] == '/' {
		alt = path[:len(path)-1]
	} else {
		alt = path + "/"
	}
	if rt, _ := t.find(alt, scratch); rt != nil {
		return alt
	}
	return ""
}

func redirectSlash(c *Context) error {
	code := StatusMovedPermanently
	if m := c.req.Method; m != MethodGet && m != MethodHead {
		code = StatusPermanentRedirect
	}
	u := url.URL{Path: c.redirect, RawQuery: c.req.URL.RawQuery}
	c.SetHeader("Location", u.String())
	return c.NoContent(code)
}

// allowed lists the methods registered for path, for 405 and OPTIONS responses.
func (co *core) allowed(path string, scratch []string) string {
	var methods []string
	for i, t := range co.trees {
		if t != nil {
			if rt, _ := t.find(path, scratch[:0]); rt != nil {
				methods = append(methods, methodNames[i])
			}
		}
	}
	if len(co.custom) > 0 {
		custom := make([]string, 0, len(co.custom))
		for m, t := range co.custom {
			if rt, _ := t.find(path, scratch[:0]); rt != nil {
				custom = append(custom, m)
			}
		}
		slices.Sort(custom)
		methods = append(methods, custom...)
	}
	if len(methods) == 0 {
		return ""
	}
	if co.handleOptions && !slices.Contains(methods, MethodOptions) {
		methods = append(methods, MethodOptions)
	}
	return strings.Join(methods, ", ")
}
