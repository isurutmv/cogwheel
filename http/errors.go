package http

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	nethttp "net/http"
	"runtime"
	"strings"
)

// HTTPError is an error with an HTTP status code. Its Message is safe to show to
// clients; Internal is for logs and the debug page only.
type HTTPError struct {
	Code     int
	Message  string
	Internal error
}

// NewError returns an HTTPError. The message defaults to the status text.
func NewError(code int, message ...string) *HTTPError {
	msg := StatusText(code)
	if len(message) > 0 && message[0] != "" {
		msg = message[0]
	}
	return &HTTPError{Code: code, Message: msg}
}

// Abort returns an HTTPError, Laravel style: return http.Abort(403).
func Abort(code int, message ...string) error {
	return NewError(code, message...)
}

func (e *HTTPError) Error() string {
	if e.Internal != nil {
		return fmt.Sprintf("%d %s: %v", e.Code, e.Message, e.Internal)
	}
	return fmt.Sprintf("%d %s", e.Code, e.Message)
}

func (e *HTTPError) Unwrap() error { return e.Internal }

// StatusCode returns the HTTP status code.
func (e *HTTPError) StatusCode() int { return e.Code }

// WithInternal returns a copy of e that wraps err.
func (e *HTTPError) WithInternal(err error) *HTTPError {
	cp := *e
	cp.Internal = err
	return &cp
}

// Common errors. Use WithInternal to attach a cause without changing the response.
var (
	ErrBadRequest            = NewError(StatusBadRequest)
	ErrUnauthorized          = NewError(StatusUnauthorized)
	ErrForbidden             = NewError(StatusForbidden)
	ErrNotFound              = NewError(StatusNotFound)
	ErrMethodNotAllowed      = NewError(StatusMethodNotAllowed)
	ErrConflict              = NewError(StatusConflict)
	ErrRequestEntityTooLarge = NewError(StatusRequestEntityTooLarge)
	ErrUnsupportedMediaType  = NewError(StatusUnsupportedMediaType)
	ErrUnprocessableEntity   = NewError(StatusUnprocessableEntity)
	ErrTooManyRequests       = NewError(StatusTooManyRequests)
	ErrInternalServerError   = NewError(StatusInternalServerError)
	ErrServiceUnavailable    = NewError(StatusServiceUnavailable)
)

// StatusCoder is implemented by errors that map to an HTTP status. Packages such as
// the ORM implement it so "record not found" becomes a 404 automatically.
type StatusCoder interface {
	StatusCode() int
}

// StackTracer is implemented by errors that carry a stack trace. The debug page
// displays it.
type StackTracer interface {
	StackTrace() []runtime.Frame
}

// PanicError is a recovered panic, converted to an error by the Recover middleware.
type PanicError struct {
	Value any
	pcs   []uintptr
}

// NewPanicError captures the current stack. Call it from the deferred function that
// recovered the panic.
func NewPanicError(v any) *PanicError {
	pcs := make([]uintptr, 64)
	n := runtime.Callers(2, pcs)
	return &PanicError{Value: v, pcs: pcs[:n]}
}

func (e *PanicError) Error() string { return fmt.Sprintf("panic: %v", e.Value) }

// Unwrap returns the panic value when it is an error.
func (e *PanicError) Unwrap() error {
	if err, ok := e.Value.(error); ok {
		return err
	}
	return nil
}

// StackTrace returns the frames starting where the panic happened.
func (e *PanicError) StackTrace() []runtime.Frame {
	var frames []runtime.Frame
	it := runtime.CallersFrames(e.pcs)
	for {
		f, more := it.Next()
		frames = append(frames, f)
		if !more {
			break
		}
	}
	// Drop the recovery machinery: everything up to runtime.gopanic, then any
	// runtime frames directly above the panicking code (e.g. runtime.panicmem).
	for i, f := range frames {
		if f.Function == "runtime.gopanic" {
			frames = frames[i+1:]
			break
		}
	}
	for len(frames) > 0 && strings.HasPrefix(frames[0].Function, "runtime.") {
		frames = frames[1:]
	}
	return frames
}

// ErrorHandler turns an error returned by a handler into a response.
type ErrorHandler func(c *Context, err error)

// DefaultErrorHandler renders errors as JSON for clients that want JSON, as a
// detailed debug page for server errors when debug mode is on, and as a minimal
// HTML page otherwise. Server errors (5xx) are logged.
func DefaultErrorHandler(c *Context, err error) {
	// The client went away; there is nobody to answer.
	if errors.Is(err, context.Canceled) && c.req.Context().Err() != nil {
		return
	}

	if handleValidation(c, err) {
		return
	}

	code, message, public := classify(err)
	if code >= 500 {
		logError(c, code, err)
	}
	if c.res.committed {
		return
	}
	if c.req.Method == MethodHead {
		_ = c.NoContent(code)
		return
	}

	debug := c.core.debug
	if c.WantsJSON() {
		body := Map{"message": message}
		if debug {
			body["error"] = err.Error()
			body["type"] = fmt.Sprintf("%T", rootCause(err))
			if st, ok := asStackTracer(err); ok {
				body["trace"] = formatFrames(st.StackTrace())
			}
		}
		_ = c.JSON(code, body)
		return
	}
	if debug && code >= 500 {
		renderDebugPage(c, code, err)
		return
	}
	if !public && code >= 500 {
		message = StatusText(code)
	}
	renderErrorPage(c, code, message)
}

// StatusOf returns the HTTP status the default error handler would use for err.
// Useful for error reporters that only care about server errors.
func StatusOf(err error) int {
	code, _, _ := classify(err)
	return code
}

// classify maps an error to a status code and client-facing message. public reports
// whether the message was written for clients (HTTPError) rather than derived.
func classify(err error) (code int, message string, public bool) {
	var (
		he  *HTTPError
		mbe *nethttp.MaxBytesError
		sc  StatusCoder
	)
	switch {
	case errors.As(err, &he):
		code, message, public = he.Code, he.Message, true
	case errors.As(err, &mbe):
		code = StatusRequestEntityTooLarge
	case errors.Is(err, context.DeadlineExceeded):
		code, message, public = StatusServiceUnavailable, "The request timed out.", true
	case errors.As(err, &sc):
		code = sc.StatusCode()
	default:
		code = StatusInternalServerError
	}
	if code < 400 || code > 599 {
		code = StatusInternalServerError
	}
	if message == "" {
		message = StatusText(code)
		public = true
	}
	return code, message, public
}

func logError(c *Context, code int, err error) {
	attrs := []slog.Attr{
		slog.String("method", c.req.Method),
		slog.String("path", c.req.URL.Path),
		slog.Int("status", code),
		slog.String("error", err.Error()),
	}
	if id, ok := c.Get(KeyRequestID); ok {
		attrs = append(attrs, slog.Any("request_id", id))
	}
	if st, ok := asStackTracer(err); ok {
		attrs = append(attrs, slog.String("stack", strings.Join(formatFrames(st.StackTrace()), "\n")))
	}
	c.Logger().LogAttrs(c.req.Context(), slog.LevelError, "request failed", attrs...)
}

func asStackTracer(err error) (StackTracer, bool) {
	var st StackTracer
	if errors.As(err, &st) {
		return st, true
	}
	return nil, false
}

func rootCause(err error) error {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err
		}
		err = next
	}
}

func formatFrames(frames []runtime.Frame) []string {
	out := make([]string, 0, len(frames))
	for _, f := range frames {
		out = append(out, fmt.Sprintf("%s (%s:%d)", f.Function, f.File, f.Line))
	}
	return out
}
