package http

import (
	"fmt"
	"io/fs"
	nethttp "net/http"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
)

// Controllers opt into resource actions by implementing these methods.
type (
	ResourceIndexer   interface{ Index(*Context) error }
	ResourceCreator   interface{ Create(*Context) error }
	ResourceStorer    interface{ Store(*Context) error }
	ResourceShower    interface{ Show(*Context) error }
	ResourceEditor    interface{ Edit(*Context) error }
	ResourceUpdater   interface{ Update(*Context) error }
	ResourceDestroyer interface{ Destroy(*Context) error }
)

// ResourceOption customizes Resource and APIResource.
type ResourceOption func(*resourceConfig)

type resourceConfig struct {
	param  string
	only   []string
	except []string
}

func (c *resourceConfig) allowed(action string) bool {
	if len(c.only) > 0 && !slices.Contains(c.only, action) {
		return false
	}
	return !slices.Contains(c.except, action)
}

// ResourceParam overrides the route parameter name, which defaults to the singular
// form of the resource name ("photos" -> "photo").
func ResourceParam(name string) ResourceOption {
	return func(c *resourceConfig) { c.param = name }
}

// Only registers just the named actions, so the others can get different
// middleware:
//
//	r.Resource("posts", ctl, http.Only("index", "show"))
//	r.Middleware(auth.Authenticate()).Resource("posts", ctl, http.Except("index", "show"))
func Only(actions ...string) ResourceOption {
	return func(c *resourceConfig) { c.only = append(c.only, actions...) }
}

// Except skips the named actions.
func Except(actions ...string) ResourceOption {
	return func(c *resourceConfig) { c.except = append(c.except, actions...) }
}

// Resource registers conventional CRUD routes for a controller. Only actions the
// controller implements are registered:
//
//	GET       /photos               Index    photos.index
//	GET       /photos/create        Create   photos.create
//	POST      /photos               Store    photos.store
//	GET       /photos/{photo}       Show     photos.show
//	GET       /photos/{photo}/edit  Edit     photos.edit
//	PUT|PATCH /photos/{photo}       Update   photos.update
//	DELETE    /photos/{photo}       Destroy  photos.destroy
func (r *Router) Resource(name string, controller any, opts ...ResourceOption) []*Route {
	return r.resource(name, controller, true, opts)
}

// APIResource is like Resource without the HTML-form actions Create and Edit.
func (r *Router) APIResource(name string, controller any, opts ...ResourceOption) []*Route {
	return r.resource(name, controller, false, opts)
}

func (r *Router) resource(name string, controller any, forms bool, opts []ResourceOption) []*Route {
	name = strings.Trim(name, "/")
	base := path.Base(name)
	cfg := resourceConfig{param: singular(base)}
	for _, o := range opts {
		o(&cfg)
	}
	collection := "/" + name
	member := collection + "/{" + cfg.param + "}"

	var routes []*Route
	ctrlName := reflect.TypeOf(controller).String() // e.g. "*controllers.PhotoController"
	if strings.HasPrefix(ctrlName, "*") {
		ctrlName = "(" + ctrlName + ")"
	}
	add := func(action string, register func() *Route) {
		if !cfg.allowed(action) {
			return
		}
		rt := register()
		rt.label = ctrlName + "." + strings.ToUpper(action[:1]) + action[1:]
		routes = append(routes, rt.Name(base+"."+action))
	}
	if c, ok := controller.(ResourceIndexer); ok {
		add("index", func() *Route { return r.Get(collection, c.Index) })
	}
	if c, ok := controller.(ResourceCreator); ok && forms {
		add("create", func() *Route { return r.Get(collection+"/create", c.Create) })
	}
	if c, ok := controller.(ResourceStorer); ok {
		add("store", func() *Route { return r.Post(collection, c.Store) })
	}
	if c, ok := controller.(ResourceShower); ok {
		add("show", func() *Route { return r.Get(member, c.Show) })
	}
	if c, ok := controller.(ResourceEditor); ok && forms {
		add("edit", func() *Route { return r.Get(member+"/edit", c.Edit) })
	}
	if c, ok := controller.(ResourceUpdater); ok {
		add("update", func() *Route { return r.Match([]string{MethodPut, MethodPatch}, member, c.Update) })
	}
	if c, ok := controller.(ResourceDestroyer); ok {
		add("destroy", func() *Route { return r.Delete(member, c.Destroy) })
	}
	if len(routes) == 0 {
		panic("cogwheel/http: resource " + name + ": controller implements no resource actions")
	}
	return routes
}

// singular turns a resource name into a parameter name with simple English rules.
// Hyphens become underscores, since parameter names must be identifiers.
func singular(s string) string {
	switch {
	case strings.HasSuffix(s, "ies") && len(s) > 3:
		s = s[:len(s)-3] + "y"
	case strings.HasSuffix(s, "sses"), strings.HasSuffix(s, "shes"), strings.HasSuffix(s, "ches"), strings.HasSuffix(s, "xes"):
		s = s[:len(s)-2]
	case strings.HasSuffix(s, "ss"):
	case strings.HasSuffix(s, "s") && len(s) > 1:
		s = s[:len(s)-1]
	}
	return strings.ReplaceAll(s, "-", "_")
}

// Static serves files from a directory under prefix. Directory listings are disabled;
// directories are served only when they contain an index.html.
func (r *Router) Static(prefix, dir string) *Route {
	return r.StaticFS(prefix, os.DirFS(dir))
}

// StaticFS serves files from an fs.FS (for example an embed.FS) under prefix.
func (r *Router) StaticFS(prefix string, fsys fs.FS) *Route {
	local := strings.TrimRight(joinPath("", prefix), "/")
	full := strings.TrimRight(joinPath(r.prefix, prefix), "/")
	h := nethttp.StripPrefix(full, nethttp.FileServerFS(noListingFS{fsys}))
	rt := r.Get(local+"/{filepath...}", WrapHandler(h))
	rt.label = "static files"
	return rt
}

// Mount serves a standard http.Handler under prefix for every method, with the
// prefix stripped from the request path.
func (r *Router) Mount(prefix string, h nethttp.Handler) *Route {
	full := strings.TrimRight(joinPath(r.prefix, prefix), "/")
	local := strings.TrimRight(joinPath("", prefix), "/")
	rt := r.Any(local+"/{path...}", WrapHandler(nethttp.StripPrefix(full, h)))
	rt.label = "mounted " + fmt.Sprintf("%T", h)
	return rt
}

type noListingFS struct{ fs fs.FS }

func (n noListingFS) Open(name string) (fs.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if st.IsDir() {
		if _, err := fs.Stat(n.fs, path.Join(name, "index.html")); err != nil {
			f.Close()
			return nil, fs.ErrNotExist
		}
	}
	return f, nil
}
