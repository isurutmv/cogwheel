package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net"
	nethttp "net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const defaultMaxMemory = 32 << 20 // multipart form memory, same as net/http

// Context carries one request through the handler chain. It wraps the request and
// response, holds route parameters and request-scoped values, and provides helpers
// for reading input and writing responses.
//
// Context implements context.Context (delegating to the request's context), so it
// can be passed straight to database calls and other context-aware APIs.
//
// Contexts are pooled and reused: do not keep a reference after the handler returns.
// For work that outlives the request, copy the values you need and use
// context.WithoutCancel(c.Request().Context()). The context.Context methods stay
// safe to call from other goroutines (database/sql watches query contexts in the
// background); once the handler has returned they behave like
// context.Background().
type Context struct {
	req *nethttp.Request
	// std mirrors req for the context.Context methods, which other goroutines may
	// call while the router recycles the Context.
	std       atomic.Pointer[nethttp.Request]
	res       Response
	core      *core
	route     *Route
	params    []string
	query     url.Values
	store     map[string]any
	handled   bool
	wantsJSON bool
	wantsHTML bool
	allow     string
	redirect  string
}

// releasedRequest backs a recycled Context; its Context() is context.Background().
var releasedRequest = new(nethttp.Request)

func (c *Context) reset(w nethttp.ResponseWriter, r *nethttp.Request) {
	c.req = r
	c.std.Store(r)
	c.res = Response{Writer: w}
	c.route = nil
	c.params = c.params[:0]
	c.query = nil
	c.handled = false
	c.wantsJSON = false
	c.wantsHTML = false
	c.allow = ""
	c.redirect = ""
}

func (c *Context) release() {
	c.req = nil
	c.std.Store(releasedRequest)
	c.res = Response{}
	c.route = nil
	clear(c.params)
	c.params = c.params[:0]
	c.query = nil
	if c.store != nil {
		clear(c.store)
	}
}

// ---- context.Context --------------------------------------------------------

func (c *Context) stdContext() context.Context {
	if r := c.std.Load(); r != nil {
		return r.Context()
	}
	return context.Background()
}

// Deadline implements context.Context.
func (c *Context) Deadline() (time.Time, bool) { return c.stdContext().Deadline() }

// Done implements context.Context.
func (c *Context) Done() <-chan struct{} { return c.stdContext().Done() }

// Err implements context.Context.
func (c *Context) Err() error { return c.stdContext().Err() }

// Value implements context.Context.
func (c *Context) Value(key any) any {
	if _, ok := key.(selfKey); ok {
		return c
	}
	return c.stdContext().Value(key)
}

type selfKey struct{}

// FromContext returns the request's *Context from ctx, which may be the
// *Context itself or a context derived from it (templ, for one, wraps the
// context components render with). It returns nil outside a request.
func FromContext(ctx context.Context) *Context {
	if c, ok := ctx.(*Context); ok {
		return c
	}
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(selfKey{}).(*Context)
	return c
}

// ---- Request ----------------------------------------------------------------

// Request returns the underlying *http.Request.
func (c *Context) Request() *nethttp.Request { return c.req }

// SetRequest replaces the request, for example after adding values to its context.
func (c *Context) SetRequest(r *nethttp.Request) {
	c.req = r
	c.std.Store(r)
}

// Response returns the response wrapper.
func (c *Context) Response() *Response { return &c.res }

// Route returns the matched route, or nil for 404/405 responses.
func (c *Context) Route() *Route { return c.route }

// Logger returns the router's logger.
//
// When the request has an ID (the RequestID middleware), records carry it as
// request_id, tying them to the request's access log line.
func (c *Context) Logger() *slog.Logger {
	base := c.core.logger
	if base == nil {
		base = slog.Default()
	}
	id, ok := c.Get(KeyRequestID)
	if !ok {
		return base
	}
	if l, ok := c.Get(loggerKey); ok {
		return l.(*slog.Logger)
	}
	l := base.With(slog.Any("request_id", id))
	c.Set(loggerKey, l)
	return l
}

const loggerKey = "cogwheel.logger"

// Debug reports whether the router is in debug mode.
func (c *Context) Debug() bool { return c.core.debug }

// Method returns the request method.
func (c *Context) Method() string { return c.req.Method }

// Path returns the request path.
func (c *Context) Path() string { return c.req.URL.Path }

// Host returns the request host.
func (c *Context) Host() string { return c.req.Host }

// Scheme returns "https" or "http". X-Forwarded-Proto is honored only when the
// router trusts proxies.
func (c *Context) Scheme() string {
	if c.req.TLS != nil {
		return "https"
	}
	if c.core.trustProxy {
		if p := c.req.Header.Get("X-Forwarded-Proto"); p == "https" || p == "http" {
			return p
		}
	}
	return "http"
}

// IP returns the client's IP address. When the router trusts proxies it uses the
// right-most X-Forwarded-For entry (the address your proxy saw), which a client
// cannot spoof.
func (c *Context) IP() string {
	if c.core.trustProxy {
		if xff := c.req.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				if ip := strings.TrimSpace(parts[i]); ip != "" {
					return ip
				}
			}
		}
		if ip := strings.TrimSpace(c.req.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(c.req.RemoteAddr)
	if err != nil {
		return c.req.RemoteAddr
	}
	return host
}

// Param returns a route parameter, or "" if the route has no such parameter.
func (c *Context) Param(name string) string {
	if c.route == nil {
		return ""
	}
	for i, n := range c.route.params {
		if n == name {
			if i < len(c.params) {
				return c.params[i]
			}
			return ""
		}
	}
	return ""
}

// ParamInt returns a route parameter parsed as an int. A value that is not a valid
// integer yields a 404 error, since no resource can match it.
func (c *Context) ParamInt(name string) (int, error) {
	n, err := strconv.Atoi(c.Param(name))
	if err != nil {
		return 0, ErrNotFound.WithInternal(fmt.Errorf("route parameter %q: %w", name, err))
	}
	return n, nil
}

// QueryValues returns the parsed query string (parsed once per request).
func (c *Context) QueryValues() url.Values {
	if c.query == nil {
		c.query = c.req.URL.Query()
	}
	return c.query
}

// Query returns the first value of a query parameter.
func (c *Context) Query(name string) string { return c.QueryValues().Get(name) }

// QueryDefault returns a query parameter, or def when it is missing or empty.
func (c *Context) QueryDefault(name, def string) string {
	if v := c.Query(name); v != "" {
		return v
	}
	return def
}

// QueryInt returns a query parameter as an int, or def when missing or invalid.
func (c *Context) QueryInt(name string, def int) int {
	if n, err := strconv.Atoi(c.Query(name)); err == nil {
		return n
	}
	return def
}

// QueryBool returns a query parameter as a bool ("1", "true", "on", "yes"), or def.
func (c *Context) QueryBool(name string, def bool) bool {
	switch strings.ToLower(c.Query(name)) {
	case "1", "true", "on", "yes":
		return true
	case "0", "false", "off", "no":
		return false
	}
	return def
}

// Form returns a form value from the body (urlencoded or multipart) or query string.
func (c *Context) Form(name string) string { return c.req.FormValue(name) }

// FormFile returns the first uploaded file for a multipart field.
func (c *Context) FormFile(name string) (*multipart.FileHeader, error) {
	if c.req.MultipartForm == nil {
		if err := c.req.ParseMultipartForm(defaultMaxMemory); err != nil {
			return nil, err
		}
	}
	if mf := c.req.MultipartForm; mf != nil {
		if fhs := mf.File[name]; len(fhs) > 0 {
			return fhs[0], nil
		}
	}
	return nil, nethttp.ErrMissingFile
}

// Header returns a request header.
func (c *Context) Header(name string) string { return c.req.Header.Get(name) }

// Cookie returns a request cookie's value.
func (c *Context) Cookie(name string) (string, bool) {
	ck, err := c.req.Cookie(name)
	if err != nil {
		return "", false
	}
	return ck.Value, true
}

// IsJSON reports whether the request body is JSON.
func (c *Context) IsJSON() bool {
	ct := c.req.Header.Get("Content-Type")
	return strings.Contains(ct, "/json") || strings.Contains(ct, "+json")
}

// WantsJSON reports whether the client expects a JSON response: it sent an Accept
// header asking for JSON, made an XMLHttpRequest, or the route group was marked with
// the ExpectJSON middleware (API routes are, by default).
func (c *Context) WantsJSON() bool {
	if c.wantsHTML {
		return false
	}
	if c.wantsJSON {
		return true
	}
	accept := c.req.Header.Get("Accept")
	if strings.Contains(accept, "/json") || strings.Contains(accept, "+json") {
		return true
	}
	return c.req.Header.Get("X-Requested-With") == "XMLHttpRequest"
}

// ExpectHTML makes WantsJSON report false for this request, whatever its
// headers say: Inertia requests are XMLHttpRequests that still want redirects
// and HTML error handling.
func (c *Context) ExpectHTML() {
	c.wantsHTML = true
	c.wantsJSON = false
}

// ExpectJSON returns middleware that makes WantsJSON report true, so errors in the
// group are always rendered as JSON.
func ExpectJSON() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			c.wantsJSON = true
			return next(c)
		}
	}
}

// ---- Request-scoped values --------------------------------------------------

// Set stores a request-scoped value.
func (c *Context) Set(key string, value any) {
	if c.store == nil {
		c.store = make(map[string]any, 4)
	}
	c.store[key] = value
}

// Get returns a request-scoped value.
func (c *Context) Get(key string) (any, bool) {
	v, ok := c.store[key]
	return v, ok
}

// URL builds the path for a named route. See Router.URL.
func (c *Context) URL(name string, params ...any) (string, error) {
	return c.core.root.URL(name, params...)
}

// ---- Responses --------------------------------------------------------------

var (
	ctJSON  = []string{"application/json; charset=utf-8"}
	ctText  = []string{"text/plain; charset=utf-8"}
	ctHTML  = []string{"text/html; charset=utf-8"}
	bufPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}
)

// SetHeader sets a response header.
func (c *Context) SetHeader(key, value string) { c.res.Header().Set(key, value) }

// AddHeader adds a response header value.
func (c *Context) AddHeader(key, value string) { c.res.Header().Add(key, value) }

// SetCookie adds a Set-Cookie header.
func (c *Context) SetCookie(cookie *Cookie) { nethttp.SetCookie(&c.res, cookie) }

// JSON encodes v as JSON. The body is encoded fully before anything is sent, so an
// encoding error still produces a clean error response.
func (c *Context) JSON(code int, v any) error {
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= 64<<10 {
			bufPool.Put(buf)
		}
	}()
	if err := json.NewEncoder(buf).Encode(v); err != nil {
		return fmt.Errorf("encoding JSON response: %w", err)
	}
	return c.write(code, ctJSON, buf.Bytes())
}

// String sends plain text.
func (c *Context) String(code int, s string) error {
	c.res.Header()["Content-Type"] = ctText
	c.res.WriteHeader(code)
	_, err := c.res.WriteString(s)
	return err
}

// HTML sends an HTML string. The caller is responsible for escaping.
func (c *Context) HTML(code int, html string) error {
	c.res.Header()["Content-Type"] = ctHTML
	c.res.WriteHeader(code)
	_, err := c.res.WriteString(html)
	return err
}

// Blob sends raw bytes with the given content type.
func (c *Context) Blob(code int, contentType string, b []byte) error {
	return c.write(code, []string{contentType}, b)
}

func (c *Context) write(code int, contentType []string, b []byte) error {
	c.res.Header()["Content-Type"] = contentType
	c.res.WriteHeader(code)
	_, err := c.res.Write(b)
	return err
}

// Stream copies r to the response.
func (c *Context) Stream(code int, contentType string, r io.Reader) error {
	c.SetHeader("Content-Type", contentType)
	c.res.WriteHeader(code)
	_, err := io.Copy(&c.res, r)
	return err
}

// NoContent sends only a status code.
func (c *Context) NoContent(code int) error {
	c.res.WriteHeader(code)
	return nil
}

// Redirect redirects to a URL or path. The default status is 302 Found.
func (c *Context) Redirect(to string, code ...int) error {
	status := StatusFound
	if len(code) > 0 {
		status = code[0]
	}
	if status < 300 || status > 308 {
		return fmt.Errorf("cogwheel/http: invalid redirect status %d", status)
	}
	nethttp.Redirect(&c.res, c.req, to, status)
	return nil
}

// RedirectRoute redirects to a named route.
func (c *Context) RedirectRoute(name string, params ...any) error {
	u, err := c.URL(name, params...)
	if err != nil {
		return err
	}
	return c.Redirect(u)
}

// Back redirects to the previous page (the Referer header) when it belongs to this
// host, and to fallback otherwise, so it cannot be abused as an open redirect.
func (c *Context) Back(fallback string) error {
	if ref := c.req.Referer(); ref != "" {
		if u, err := url.Parse(ref); err == nil && u.Host == c.req.Host && (u.Scheme == "http" || u.Scheme == "https") {
			return c.Redirect(ref)
		}
	}
	return c.Redirect(fallback)
}

// File sends a file from disk, with support for Range and conditional requests.
func (c *Context) File(path string) error {
	nethttp.ServeFile(&c.res, c.req, path)
	return nil
}

// FileFS sends a file from an fs.FS (for example an embed.FS).
func (c *Context) FileFS(fsys fs.FS, name string) error {
	nethttp.ServeFileFS(&c.res, c.req, fsys, name)
	return nil
}

// Attachment sends a file as a download with the given file name.
func (c *Context) Attachment(path, name string) error {
	return c.contentDisposition(path, name, "attachment")
}

// Inline sends a file for display in the browser with the given file name.
func (c *Context) Inline(path, name string) error {
	return c.contentDisposition(path, name, "inline")
}

func (c *Context) contentDisposition(path, name, kind string) error {
	if name == "" {
		name = filepath.Base(path)
	}
	c.SetHeader("Content-Disposition", fmt.Sprintf("%s; filename=%q; filename*=UTF-8''%s", kind, asciiFilename(name), url.PathEscape(name)))
	return c.File(path)
}

func asciiFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Error hands err to the router's ErrorHandler immediately. Only the first call per
// request has an effect. Middleware that needs the final status (such as the request
// logger) calls this before inspecting the response.
func (c *Context) Error(err error) {
	if err == nil || c.handled {
		return
	}
	c.handled = true
	c.core.errorHandler(c, err)
}
