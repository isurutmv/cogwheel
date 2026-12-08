// Package http is Cogwheel's HTTP layer: a fast radix-tree router, a pooled request
// Context, centralized error handling and response helpers.
//
// It is fully compatible with net/http. A *Router is an http.Handler, standard
// handlers can be mounted with WrapHandler, and standard middleware can be adapted
// with WrapMiddleware.
//
// Handlers return errors instead of writing error responses themselves:
//
//	r.Get("/users/{id}", func(c *http.Context) error {
//		user, err := users.Find(c, c.Param("id"))
//		if err != nil {
//			return err // rendered by the router's ErrorHandler
//		}
//		return c.JSON(http.StatusOK, user)
//	})
//
// The package re-exports net/http's status codes, method names and common types so
// application code rarely needs to import both packages.
package http

import (
	nethttp "net/http"
)

// HandlerFunc handles a request. A returned error is passed to the router's
// ErrorHandler, which turns it into a response.
type HandlerFunc func(c *Context) error

// Middleware wraps a HandlerFunc. Middleware registered first runs first (it is the
// outermost layer).
type Middleware func(next HandlerFunc) HandlerFunc

// Map is a shortcut for JSON objects: c.JSON(http.StatusOK, http.Map{"ok": true}).
type Map = map[string]any

// Aliases of net/http types, so most code only needs this package.
type (
	Request        = nethttp.Request
	ResponseWriter = nethttp.ResponseWriter
	Handler        = nethttp.Handler
	Header         = nethttp.Header
	Cookie         = nethttp.Cookie
	SameSite       = nethttp.SameSite
)

// SameSite cookie modes.
const (
	SameSiteDefaultMode = nethttp.SameSiteDefaultMode
	SameSiteLaxMode     = nethttp.SameSiteLaxMode
	SameSiteStrictMode  = nethttp.SameSiteStrictMode
	SameSiteNoneMode    = nethttp.SameSiteNoneMode
)

// HTTP methods.
const (
	MethodGet     = nethttp.MethodGet
	MethodHead    = nethttp.MethodHead
	MethodPost    = nethttp.MethodPost
	MethodPut     = nethttp.MethodPut
	MethodPatch   = nethttp.MethodPatch
	MethodDelete  = nethttp.MethodDelete
	MethodConnect = nethttp.MethodConnect
	MethodOptions = nethttp.MethodOptions
	MethodTrace   = nethttp.MethodTrace
)

// HTTP status codes.
const (
	StatusContinue           = nethttp.StatusContinue
	StatusSwitchingProtocols = nethttp.StatusSwitchingProtocols
	StatusEarlyHints         = nethttp.StatusEarlyHints

	StatusOK                   = nethttp.StatusOK
	StatusCreated              = nethttp.StatusCreated
	StatusAccepted             = nethttp.StatusAccepted
	StatusNonAuthoritativeInfo = nethttp.StatusNonAuthoritativeInfo
	StatusNoContent            = nethttp.StatusNoContent
	StatusResetContent         = nethttp.StatusResetContent
	StatusPartialContent       = nethttp.StatusPartialContent

	StatusMultipleChoices   = nethttp.StatusMultipleChoices
	StatusMovedPermanently  = nethttp.StatusMovedPermanently
	StatusFound             = nethttp.StatusFound
	StatusSeeOther          = nethttp.StatusSeeOther
	StatusNotModified       = nethttp.StatusNotModified
	StatusTemporaryRedirect = nethttp.StatusTemporaryRedirect
	StatusPermanentRedirect = nethttp.StatusPermanentRedirect

	StatusBadRequest                    = nethttp.StatusBadRequest
	StatusUnauthorized                  = nethttp.StatusUnauthorized
	StatusPaymentRequired               = nethttp.StatusPaymentRequired
	StatusForbidden                     = nethttp.StatusForbidden
	StatusNotFound                      = nethttp.StatusNotFound
	StatusMethodNotAllowed              = nethttp.StatusMethodNotAllowed
	StatusNotAcceptable                 = nethttp.StatusNotAcceptable
	StatusRequestTimeout                = nethttp.StatusRequestTimeout
	StatusConflict                      = nethttp.StatusConflict
	StatusGone                          = nethttp.StatusGone
	StatusLengthRequired                = nethttp.StatusLengthRequired
	StatusPreconditionFailed            = nethttp.StatusPreconditionFailed
	StatusRequestEntityTooLarge         = nethttp.StatusRequestEntityTooLarge
	StatusUnsupportedMediaType          = nethttp.StatusUnsupportedMediaType
	StatusUnprocessableEntity           = nethttp.StatusUnprocessableEntity
	StatusLocked                        = nethttp.StatusLocked
	StatusTooEarly                      = nethttp.StatusTooEarly
	StatusPreconditionRequired          = nethttp.StatusPreconditionRequired
	StatusTooManyRequests               = nethttp.StatusTooManyRequests
	StatusRequestHeaderFieldsTooLarge   = nethttp.StatusRequestHeaderFieldsTooLarge
	StatusUnavailableForLegalReasons    = nethttp.StatusUnavailableForLegalReasons
	StatusInternalServerError           = nethttp.StatusInternalServerError
	StatusNotImplemented                = nethttp.StatusNotImplemented
	StatusBadGateway                    = nethttp.StatusBadGateway
	StatusServiceUnavailable            = nethttp.StatusServiceUnavailable
	StatusGatewayTimeout                = nethttp.StatusGatewayTimeout
	StatusHTTPVersionNotSupported       = nethttp.StatusHTTPVersionNotSupported
	StatusNetworkAuthenticationRequired = nethttp.StatusNetworkAuthenticationRequired
)

// StatusText returns the standard text for an HTTP status code.
func StatusText(code int) string { return nethttp.StatusText(code) }

// KeyRequestID is the Context key under which the request ID middleware stores the
// current request's ID.
const KeyRequestID = "request_id"

// WrapHandler adapts a standard http.Handler to a HandlerFunc.
func WrapHandler(h nethttp.Handler) HandlerFunc {
	return func(c *Context) error {
		h.ServeHTTP(c.Response(), c.Request())
		return nil
	}
}

// WrapHandlerFunc adapts a standard handler function to a HandlerFunc.
func WrapHandlerFunc(f func(nethttp.ResponseWriter, *nethttp.Request)) HandlerFunc {
	return WrapHandler(nethttp.HandlerFunc(f))
}

// WrapMiddleware adapts standard func(http.Handler) http.Handler middleware, so the
// existing Go middleware ecosystem works with Cogwheel. The adapter allocates a little
// per request; prefer native Middleware on hot paths.
func WrapMiddleware(m func(nethttp.Handler) nethttp.Handler) Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			res := c.Response()
			orig := res.Writer
			shim := &stdShim{res: res, w: orig}
			var err error
			h := m(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
				c.SetRequest(r)
				shim.inner = true
				if w != nethttp.ResponseWriter(shim) {
					res.Writer = w // the middleware wrapped the writer (e.g. compression)
				}
				err = next(c)
			}))
			h.ServeHTTP(shim, c.Request())
			res.Writer = orig
			return err
		}
	}
}

// stdShim lets standard middleware write responses directly while keeping the
// Context's status and size tracking accurate.
type stdShim struct {
	res   *Response
	w     nethttp.ResponseWriter
	inner bool // true once control reached the Cogwheel handler chain
}

func (s *stdShim) Header() nethttp.Header { return s.w.Header() }

func (s *stdShim) WriteHeader(code int) {
	if !s.inner {
		s.res.track(code)
	}
	s.w.WriteHeader(code)
}

func (s *stdShim) Write(b []byte) (int, error) {
	if !s.inner && !s.res.committed {
		s.res.track(StatusOK)
	}
	n, err := s.w.Write(b)
	if !s.inner {
		s.res.size += int64(n)
	}
	return n, err
}

func (s *stdShim) Unwrap() nethttp.ResponseWriter { return s.w }
