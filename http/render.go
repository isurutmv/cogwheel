package http

import (
	"bytes"
	"context"
	"io"
)

// Renderer renders named templates. The view package's Engine implements it;
// install one with Router.SetRenderer (new projects do this in their
// ViewServiceProvider).
type Renderer interface {
	Render(c *Context, w io.Writer, name string, data any) error
	// Has reports whether a template exists; used for custom error pages.
	Has(name string) bool
}

// BlockRenderer renders one block ({{define "name"}}) of a page, for partial
// page updates (htmx). The view package's Engine implements it.
type BlockRenderer interface {
	RenderBlock(c *Context, w io.Writer, name, block string, data any) error
}

// Component is anything that renders itself with a context, such as a templ
// component (https://templ.guide); Cogwheel doesn't depend on templ to use them.
type Component interface {
	Render(ctx context.Context, w io.Writer) error
}

// SetRenderer installs the template renderer used by c.View and by custom error
// pages (errors/404, errors/500...).
func (r *Router) SetRenderer(rr Renderer) { r.core.renderer = rr }

// ViewBlock renders one block of a page: c.ViewBlock(200, "posts/index",
// "post-list", data) renders {{define "post-list"}} with the page's data, for
// htmx requests that swap part of the page.
func (c *Context) ViewBlock(code int, name, block string, data any) error {
	r, ok := c.core.renderer.(BlockRenderer)
	if !ok {
		return NewError(StatusInternalServerError, "the view renderer can't render blocks")
	}
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer bufPool.Put(buf)
	if err := r.RenderBlock(c, buf, name, block, data); err != nil {
		return err
	}
	return c.write(code, ctHTML, buf.Bytes())
}

// View renders a template with a 200 status: c.View("posts/index", http.Map{"posts": posts}).
// The page is rendered into a buffer first, so a template error produces a clean
// error page instead of half a page.
func (c *Context) View(name string, data any) error {
	return c.ViewStatus(StatusOK, name, data)
}

// ViewStatus renders a template with the given status.
func (c *Context) ViewStatus(code int, name string, data any) error {
	r := c.core.renderer
	if r == nil {
		return NewError(StatusInternalServerError, "no view renderer installed (Router.SetRenderer)")
	}
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer bufPool.Put(buf)
	if err := r.Render(c, buf, name, data); err != nil {
		return err
	}
	return c.write(code, ctHTML, buf.Bytes())
}

// Render renders a component (such as a templ component) with the given status:
//
//	return c.Render(http.StatusOK, views.PostIndex(posts))
func (c *Context) Render(code int, comp Component) error {
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer bufPool.Put(buf)
	if err := comp.Render(c, buf); err != nil {
		return err
	}
	return c.write(code, ctHTML, buf.Bytes())
}

// RouteName returns the matched route's name ("" when unnamed or unmatched).
func (c *Context) RouteName() string {
	if c.route == nil {
		return ""
	}
	return c.route.name
}

// renderCustomErrorPage renders errors/<code> from the application's views when
// it exists. It reports whether it rendered anything.
func renderCustomErrorPage(c *Context, code int, message string) bool {
	r := c.core.renderer
	if r == nil {
		return false
	}
	name := "errors/" + itoa(code)
	if !r.Has(name) {
		return false
	}
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer bufPool.Put(buf)
	if err := r.Render(c, buf, name, Map{"status": code, "message": message}); err != nil {
		return false
	}
	return c.write(code, ctHTML, buf.Bytes()) == nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 && i > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
