// Package inertia is a server-side adapter for Inertia.js
// (https://inertiajs.com): handlers return page components and props, and
// React, Vue or Svelte render them, with no API to build.
//
//	func (ctl *PostController) Index(c *http.Context) error {
//		posts, err := models.Posts.Query().Latest().Get(c)
//		if err != nil {
//			return err
//		}
//		return inertia.Render(c, "Posts/Index", inertia.Props{"posts": posts})
//	}
//
// It implements the Inertia protocol (v2): first visits get the root HTML
// page, Inertia visits get JSON, with partial reloads, optional, deferred and
// merged props, asset versioning, and validation errors from the session.
package inertia

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	nethttp "net/http"
	"sort"
	"strings"
	"sync"

	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/session"
)

// Props are a page's props.
type Props map[string]any

// Page is the page object Inertia's client receives.
type Page struct {
	Component      string              `json:"component"`
	Props          map[string]any      `json:"props"`
	URL            string              `json:"url"`
	Version        string              `json:"version"`
	EncryptHistory bool                `json:"encryptHistory"`
	ClearHistory   bool                `json:"clearHistory"`
	MergeProps     []string            `json:"mergeProps,omitempty"`
	DeferredProps  map[string][]string `json:"deferredProps,omitempty"`
}

// Config configures an Adapter.
type Config struct {
	// RootView is the template of first visits (default "app"); it renders
	// the page object with {{.page}}:
	//
	//	<div id="app" data-page="{{.page}}"></div>
	RootView string
	// Version identifies the frontend build; when a client's differs, its
	// next visit reloads the page. VersionFunc is called per request instead
	// (for example hashing Vite's manifest).
	Version     string
	VersionFunc func() string
	// EncryptHistory asks the client to encrypt history state (Inertia v2).
	EncryptHistory bool
}

// SharedFunc adds props to every page.
type SharedFunc func(c *http.Context) (Props, error)

// Adapter renders Inertia responses.
type Adapter struct {
	cfg    Config
	mu     sync.RWMutex
	shared []SharedFunc
}

// New returns an adapter.
func New(cfg Config) *Adapter {
	if cfg.RootView == "" {
		cfg.RootView = "app"
	}
	return &Adapter{cfg: cfg}
}

// Share adds props to every page: the logged-in user, flash messages,
// translations. New projects share auth.user, flash and errors.
func (a *Adapter) Share(fn SharedFunc) {
	a.mu.Lock()
	a.shared = append(a.shared, fn)
	a.mu.Unlock()
}

func (a *Adapter) version() string {
	if a.cfg.VersionFunc != nil {
		return a.cfg.VersionFunc()
	}
	return a.cfg.Version
}

// ---- prop kinds ---------------------------------------------------------------------------

// optional is evaluated only when a partial reload asks for it.
type optional struct {
	fn func(ctx context.Context) (any, error)
}

// Optional makes a prop that is left out of normal visits and loaded only when
// a partial reload names it (router.reload({ only: ["users"] })).
func Optional(fn func(ctx context.Context) (any, error)) any { return optional{fn} }

// deferred is loaded by the client right after the page renders.
type deferred struct {
	fn    func(ctx context.Context) (any, error)
	group string
}

// Defer makes a prop that the page renders without, then the client fetches
// in a follow-up request (Inertia v2 deferred props). Props in the same group
// load together (default "default").
func Defer(fn func(ctx context.Context) (any, error), group ...string) any {
	g := "default"
	if len(group) > 0 && group[0] != "" {
		g = group[0]
	}
	return deferred{fn, g}
}

// always is included even in partial reloads that don't ask for it.
type always struct{ v any }

// Always keeps a prop in every response, including partial reloads.
func Always(v any) any { return always{v} }

// merge tells the client to merge the prop with what it has (infinite
// scrolling) instead of replacing it.
type merge struct{ v any }

// Merge makes the client append the prop to its current value (arrays) or
// merge it (objects) on reloads, for "load more" lists.
func Merge(v any) any { return merge{v} }

// resolve evaluates a prop's value: lazy funcs run now.
func resolve(ctx context.Context, v any) (any, error) {
	switch p := v.(type) {
	case optional:
		return p.fn(ctx)
	case deferred:
		return p.fn(ctx)
	case always:
		return resolve(ctx, p.v)
	case merge:
		return resolve(ctx, p.v)
	case func() any:
		return p(), nil
	case func(context.Context) (any, error):
		return p(ctx)
	}
	return v, nil
}

// ---- rendering ---------------------------------------------------------------------------

const sharedKey = "cogwheel.inertia.shared"

// With adds props to the current request's page, for middleware sharing data
// with one route group.
func With(c *http.Context, props Props) {
	cur, _ := c.Get(sharedKey)
	m, _ := cur.(Props)
	if m == nil {
		m = Props{}
	}
	for k, v := range props {
		m[k] = v
	}
	c.Set(sharedKey, m)
}

const historyKey = "cogwheel.inertia.clear-history"

// ClearHistory makes the client clear its encrypted history (after logging out).
func ClearHistory(c *http.Context) { c.Set(historyKey, true) }

func splitHeader(v string) map[string]bool {
	if v == "" {
		return nil
	}
	out := map[string]bool{}
	for _, k := range strings.Split(v, ",") {
		if k = strings.TrimSpace(k); k != "" {
			out[k] = true
		}
	}
	return out
}

// IsInertia reports whether the request is an Inertia visit.
func IsInertia(c *http.Context) bool { return c.Header("X-Inertia") == "true" }

// Render answers with a page component and its props: JSON for Inertia visits,
// the root view for first visits.
func (a *Adapter) Render(c *http.Context, component string, props Props) error {
	page, err := a.page(c, component, props)
	if err != nil {
		return err
	}
	c.Response().Header().Add("Vary", "X-Inertia")
	if IsInertia(c) {
		c.SetHeader("X-Inertia", "true")
		return c.JSON(http.StatusOK, page)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		return err
	}
	return c.View(a.cfg.RootView, http.Map{"page": string(raw), "inertia": page})
}

func (a *Adapter) page(c *http.Context, component string, props Props) (*Page, error) {
	all := Props{}
	a.mu.RLock()
	shared := a.shared
	a.mu.RUnlock()
	for _, fn := range shared {
		p, err := fn(c)
		if err != nil {
			return nil, err
		}
		for k, v := range p {
			all[k] = v
		}
	}
	if extra, ok := c.Get(sharedKey); ok {
		for k, v := range extra.(Props) {
			all[k] = v
		}
	}
	for k, v := range props {
		all[k] = v
	}

	partial := IsInertia(c) && c.Header("X-Inertia-Partial-Component") == component
	only := splitHeader(c.Header("X-Inertia-Partial-Data"))
	except := splitHeader(c.Header("X-Inertia-Partial-Except"))
	reset := splitHeader(c.Header("X-Inertia-Reset"))

	page := &Page{Component: component, Props: map[string]any{}, URL: c.Request().URL.RequestURI(),
		Version: a.version(), EncryptHistory: a.cfg.EncryptHistory}
	if v, ok := c.Get(historyKey); ok && v == true {
		page.ClearHistory = true
	}
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := all[k]
		_, isAlways := v.(always)
		switch {
		case partial && !isAlways && only != nil && !only[k]:
			continue
		case partial && !isAlways && except[k]:
			continue
		}
		if d, ok := v.(deferred); ok && !partial {
			if page.DeferredProps == nil {
				page.DeferredProps = map[string][]string{}
			}
			page.DeferredProps[d.group] = append(page.DeferredProps[d.group], k)
			continue
		}
		if _, ok := v.(optional); ok && (!partial || !only[k]) {
			continue
		}
		if _, ok := v.(merge); ok && !reset[k] {
			page.MergeProps = append(page.MergeProps, k)
		}
		val, err := resolve(c, v)
		if err != nil {
			return nil, fmt.Errorf("inertia: prop %q: %w", k, err)
		}
		page.Props[k] = val
	}
	if _, ok := page.Props["errors"]; !ok {
		page.Props["errors"] = map[string]string{}
	}
	return page, nil
}

// Location sends the browser to another site or a non-Inertia page with a
// full page load: 409 with X-Inertia-Location for Inertia visits, a redirect
// otherwise.
func Location(c *http.Context, url string) error {
	if IsInertia(c) {
		c.SetHeader("X-Inertia-Location", url)
		return c.NoContent(http.StatusConflict)
	}
	return c.Redirect(url, http.StatusSeeOther)
}

// ---- middleware ---------------------------------------------------------------------------

// statusRewriter turns 302 into 303 after PUT, PATCH and DELETE, so the
// browser follows with a GET, as Inertia requires.
type statusRewriter struct {
	nethttp.ResponseWriter
}

func (w statusRewriter) WriteHeader(code int) {
	if code == http.StatusFound {
		code = http.StatusSeeOther
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w statusRewriter) Flush() { _ = nethttp.NewResponseController(w.ResponseWriter).Flush() }
func (w statusRewriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nethttp.NewResponseController(w.ResponseWriter).Hijack()
}
func (w statusRewriter) Unwrap() nethttp.ResponseWriter { return w.ResponseWriter }

// Middleware handles the protocol around handlers: asset version checks
// (409 + X-Inertia-Location when the client's build is out of date), 303
// redirects after PUT/PATCH/DELETE, and redirect-based validation errors for
// Inertia's XHR visits. Install it on the web routes.
func (a *Adapter) Middleware() http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			if !IsInertia(c) {
				return next(c)
			}
			c.ExpectHTML() // redirects with flashed errors, not 422 JSON
			if c.Method() == http.MethodGet && c.Header("X-Inertia-Version") != a.version() {
				if s := session.From(c); s != nil {
					s.Reflash()
				}
				c.SetHeader("X-Inertia-Location", c.Request().URL.String())
				return c.NoContent(http.StatusConflict)
			}
			switch c.Method() {
			case http.MethodPut, http.MethodPatch, http.MethodDelete:
				res := c.Response()
				orig := res.Writer
				res.Writer = statusRewriter{orig}
				defer func() { res.Writer = orig }()
			}
			return next(c)
		}
	}
}

// SharedErrors shares the validation errors flashed by a failed submission as
// the errors prop ({field: first message}); an X-Inertia-Error-Bag header
// nests them under that name. New projects install it.
func SharedErrors(c *http.Context) (Props, error) {
	s := session.From(c)
	if s == nil {
		return nil, nil
	}
	bag := c.Header("X-Inertia-Error-Bag")
	var errs map[string]string
	if e := s.Errors(); e != nil && e.Any() {
		errs = map[string]string{}
		for field, msgs := range e.Fields() {
			if len(msgs) > 0 {
				errs[field] = msgs[0]
			}
		}
	}
	if errs == nil {
		return Props{"errors": map[string]string{}}, nil
	}
	if bag != "" {
		return Props{"errors": map[string]any{bag: errs}}, nil
	}
	return Props{"errors": errs}, nil
}

// ---- the default adapter --------------------------------------------------------------------

var (
	defMu sync.RWMutex
	def   = New(Config{})
)

// Default returns the default adapter.
func Default() *Adapter {
	defMu.RLock()
	defer defMu.RUnlock()
	return def
}

// Use replaces the default adapter.
func Use(a *Adapter) {
	if a == nil {
		a = New(Config{})
	}
	defMu.Lock()
	def = a
	defMu.Unlock()
}

// Render renders a page with the default adapter.
func Render(c *http.Context, component string, props Props) error {
	return Default().Render(c, component, props)
}

// Middleware returns the default adapter's middleware.
func Middleware() http.Middleware { return Default().Middleware() }

// Share adds props to every page of the default adapter.
func Share(fn SharedFunc) { Default().Share(fn) }

// ManifestVersion returns a VersionFunc that hashes Vite's manifest
// (build/.vite/manifest.json or build/manifest.json in public), so every
// frontend build gets a new version. Without a manifest (the Vite dev server)
// the version is "".
func ManifestVersion(public fs.FS) func() string {
	var once sync.Once
	var version string
	return func() string {
		once.Do(func() {
			if public == nil {
				return
			}
			b, err := fs.ReadFile(public, "build/.vite/manifest.json")
			if err != nil {
				// laravel-vite-plugin writes it here.
				if b, err = fs.ReadFile(public, "build/manifest.json"); err != nil {
					return
				}
			}
			sum := sha256.Sum256(b)
			version = hex.EncodeToString(sum[:8])
		})
		return version
	}
}
