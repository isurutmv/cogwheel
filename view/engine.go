// Package view renders HTML templates (html/template) with layouts, shared
// partials and components, and request helpers for forms.
//
// resources/views/layouts/app.html:
//
//	<!doctype html>
//	<title>{{block "title" .}}My App{{end}}</title>
//	{{with .flash.status}}<p class="flash">{{.}}</p>{{end}}
//	<main>{{block "content" .}}{{end}}</main>
//
// resources/views/posts/create.html:
//
//	{{extends "layouts/app"}}
//	{{define "title"}}New post{{end}}
//	{{define "content"}}
//	<form method="POST" action="{{route "posts.store"}}">
//		{{.csrf_field}}
//		<input name="title" value="{{.old.Get "title"}}">
//		{{if .errors.Has "title"}}<p>{{.errors.First "title"}}</p>{{end}}
//	</form>
//	{{end}}
//
// In a handler: return c.View("posts/create", http.Map{"post": post}).
//
// Templates under layouts/, partials/ and components/ are shared: every page can
// use them with {{template "partials/nav" .}}. Every other template is a page.
package view

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"path"
	"reflect"
	"regexp"
	"strings"
	"sync"

	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/session"
)

// Config configures an Engine.
type Config struct {
	// FS holds the templates (resources/views).
	FS fs.FS
	// Reload re-reads templates on every render, so edits show up without a
	// restart. Turn it on in development.
	Reload bool
	// Extension of template files (default ".html").
	Extension string
	// SharedDirs hold templates every page can use (default layouts, partials,
	// components).
	SharedDirs []string
	// Funcs adds or replaces template functions.
	Funcs template.FuncMap
	// Router resolves {{route "name" params}}.
	Router *http.Router
	// Public is the public directory, for {{asset}} cache busting and {{vite}}.
	Public fs.FS
	// AssetURL is where Public is served (default "/").
	AssetURL string
	// BaseURL prefixes {{url "/path"}} (usually APP_URL).
	BaseURL string
	// ViteDevServer forces Vite's dev server URL; otherwise Public's "hot" file
	// (written by laravel-vite-plugin and similar) is used when present.
	ViteDevServer string
	// ViteBuildDir is Vite's output directory inside Public (default "build").
	ViteBuildDir string
}

// Composer adds data to every page rendered for a request (Laravel's view
// composers). It runs before the handler's data is merged in.
type Composer func(c *http.Context, data map[string]any)

// Engine renders templates. It is safe for concurrent use and implements
// http.Renderer.
type Engine struct {
	cfg       Config
	funcs     template.FuncMap
	mu        sync.RWMutex
	set       *templateSet
	shared    map[string]any
	composers []Composer
	assets    sync.Map // path -> version hash
	vite      viteState
}

type page struct {
	t     *template.Template
	entry string // the template to execute: the layout when the page extends one
}

type templateSet struct {
	base  *template.Template
	pages map[string]*page
}

// New parses the templates in cfg.FS. Syntax errors and unknown layouts are
// reported here, at startup.
func New(cfg Config) (*Engine, error) {
	if cfg.Extension == "" {
		cfg.Extension = ".html"
	}
	if cfg.SharedDirs == nil {
		cfg.SharedDirs = []string{"layouts", "partials", "components"}
	}
	if cfg.AssetURL == "" {
		cfg.AssetURL = "/"
	}
	if cfg.ViteBuildDir == "" {
		cfg.ViteBuildDir = "build"
	}
	e := &Engine{cfg: cfg, shared: map[string]any{}}
	e.funcs = e.builtinFuncs()
	for k, v := range cfg.Funcs {
		e.funcs[k] = v
	}
	if cfg.FS == nil {
		return nil, fmt.Errorf("view: Config.FS is required")
	}
	set, err := e.parse()
	if err != nil {
		return nil, err
	}
	e.set = set
	return e, nil
}

// Share makes a value available to every template as {{.key}}.
func (e *Engine) Share(key string, value any) {
	e.mu.Lock()
	e.shared[key] = value
	e.mu.Unlock()
}

// Composer registers a function that adds request data to every page.
func (e *Engine) Composer(fn Composer) {
	e.mu.Lock()
	e.composers = append(e.composers, fn)
	e.mu.Unlock()
}

var extendsRe = regexp.MustCompile(`^\s*\{\{-?\s*extends\s+"([^"]+)"\s*-?\}\}`)

func (e *Engine) isShared(name string) bool {
	for _, d := range e.cfg.SharedDirs {
		if strings.HasPrefix(name, d+"/") {
			return true
		}
	}
	return false
}

func (e *Engine) parse() (*templateSet, error) {
	type file struct{ name, src string }
	var shared, pages []file
	err := fs.WalkDir(e.cfg.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, e.cfg.Extension) {
			return nil
		}
		b, err := fs.ReadFile(e.cfg.FS, p)
		if err != nil {
			return err
		}
		f := file{strings.TrimSuffix(p, e.cfg.Extension), string(b)}
		if e.isShared(f.name) {
			shared = append(shared, f)
		} else {
			pages = append(pages, f)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("view: reading templates: %w", err)
	}
	base := template.New("").Funcs(e.funcs)
	for _, f := range shared {
		if _, err := base.New(f.name).Parse(f.src); err != nil {
			return nil, fmt.Errorf("view: %w", err)
		}
	}
	set := &templateSet{base: base, pages: map[string]*page{}}
	for _, f := range pages {
		src, layout := f.src, ""
		if m := extendsRe.FindStringSubmatchIndex(src); m != nil {
			layout = src[m[2]:m[3]]
			src = src[:m[0]] + src[m[1]:] // drop the directive, keep line numbers
		}
		t, err := base.Clone()
		if err != nil {
			return nil, err
		}
		if _, err := t.New(f.name).Parse(src); err != nil {
			return nil, fmt.Errorf("view: %w", err)
		}
		entry := f.name
		if layout != "" {
			if t.Lookup(layout) == nil {
				return nil, fmt.Errorf("view: %s extends %q, which doesn't exist (layouts live in %s)", f.name, layout, e.cfg.SharedDirs[0])
			}
			entry = layout
		}
		set.pages[f.name] = &page{t: t, entry: entry}
	}
	return set, nil
}

func (e *Engine) templates() (*templateSet, error) {
	if e.cfg.Reload {
		return e.parse()
	}
	return e.set, nil
}

// normalize accepts "posts/index", "posts.index" and "posts/index.html".
func (e *Engine) normalize(name string) string {
	name = strings.TrimSuffix(strings.TrimPrefix(name, "/"), e.cfg.Extension)
	if !strings.Contains(name, "/") {
		name = strings.ReplaceAll(name, ".", "/")
	}
	return path.Clean(name)
}

// Has reports whether a template exists.
func (e *Engine) Has(name string) bool {
	set, err := e.templates()
	if err != nil {
		return false
	}
	name = e.normalize(name)
	if _, ok := set.pages[name]; ok {
		return true
	}
	return set.base.Lookup(name) != nil
}

// Render renders a template for a request. It implements http.Renderer.
func (e *Engine) Render(c *http.Context, w io.Writer, name string, data any) error {
	return e.execute(w, name, e.data(c, data))
}

// RenderBlock renders one {{define}} block of a page for a request. It
// implements http.BlockRenderer.
func (e *Engine) RenderBlock(c *http.Context, w io.Writer, name, block string, data any) error {
	set, err := e.templates()
	if err != nil {
		return err
	}
	name = e.normalize(name)
	p, ok := set.pages[name]
	if !ok {
		return fmt.Errorf("view: template %q not found", name)
	}
	if p.t.Lookup(block) == nil {
		return fmt.Errorf("view: %q has no block %q", name, block)
	}
	return p.t.ExecuteTemplate(w, block, e.data(c, data))
}

// Execute renders a template outside a request (for example an email body).
func (e *Engine) Execute(w io.Writer, name string, data any) error {
	return e.execute(w, name, e.data(nil, data))
}

// String renders a template to a string.
func (e *Engine) String(name string, data any) (string, error) {
	var b bytes.Buffer
	err := e.Execute(&b, name, data)
	return b.String(), err
}

func (e *Engine) execute(w io.Writer, name string, root map[string]any) error {
	set, err := e.templates()
	if err != nil {
		return err
	}
	name = e.normalize(name)
	if p, ok := set.pages[name]; ok {
		return p.t.ExecuteTemplate(w, p.entry, root)
	}
	if set.base.Lookup(name) != nil {
		return set.base.ExecuteTemplate(w, name, root)
	}
	return fmt.Errorf("view: template %q not found", name)
}

// data builds the root value of a render: shared values, request helpers,
// composer data, then the handler's data.
func (e *Engine) data(c *http.Context, data any) map[string]any {
	root := map[string]any{}
	e.mu.RLock()
	for k, v := range e.shared {
		root[k] = v
	}
	composers := e.composers
	e.mu.RUnlock()
	if c != nil {
		s := session.From(c)
		token := ""
		if s != nil {
			token = s.Token()
		}
		root["csrf_token"] = token
		root["csrf_field"] = template.HTML(`<input type="hidden" name="_token" value="` + template.HTMLEscapeString(token) + `">`) //nolint:gosec // escaped
		root["errors"] = s.Errors()
		root["old"] = OldInput{values: s.OldInput()}
		root["flash"] = s.Flashed()
		root["request"] = Request{c: c}
		for _, fn := range composers {
			fn(c, root)
		}
	}
	switch d := data.(type) {
	case nil:
	case map[string]any:
		for k, v := range d {
			root[k] = v
		}
	default:
		rv := reflect.ValueOf(data)
		for rv.Kind() == reflect.Pointer && !rv.IsNil() {
			rv = rv.Elem()
		}
		if rv.Kind() == reflect.Struct {
			t := rv.Type()
			for i := 0; i < t.NumField(); i++ {
				if f := t.Field(i); f.IsExported() {
					root[f.Name] = rv.Field(i).Interface()
				}
			}
		} else {
			root["data"] = data
		}
	}
	return root
}
