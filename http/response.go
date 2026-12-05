package http

import (
	"bufio"
	"io"
	"net"
	nethttp "net/http"
)

// Response wraps the http.ResponseWriter for the current request and tracks the
// status code, body size and whether headers have been sent.
//
// Middleware that needs to transform the body (compression, for example) can
// replace Writer for the duration of the request and restore it afterwards.
type Response struct {
	Writer    nethttp.ResponseWriter
	status    int
	size      int64
	committed bool
	before    []func()
}

// BeforeWrite registers fn to run once, just before the status line and headers
// are sent. Middleware uses it for headers that depend on what the handler did,
// such as the session cookie.
func (r *Response) BeforeWrite(fn func()) { r.before = append(r.before, fn) }

// runBefore runs and clears the BeforeWrite hooks.
func (r *Response) runBefore() {
	for len(r.before) > 0 {
		hooks := r.before
		r.before = nil
		for _, fn := range hooks {
			fn()
		}
	}
}

// Header returns the response headers. Changes after the response is committed have
// no effect.
func (r *Response) Header() nethttp.Header { return r.Writer.Header() }

// WriteHeader sends the status code. Only the first call has an effect, except for
// 1xx informational responses (such as 103 Early Hints), which may precede it.
func (r *Response) WriteHeader(code int) {
	if r.committed {
		return
	}
	if code >= 100 && code < 200 && code != StatusSwitchingProtocols {
		r.Writer.WriteHeader(code)
		return
	}
	if len(r.before) > 0 {
		r.runBefore()
	}
	r.status = code
	r.committed = true
	r.Writer.WriteHeader(code)
}

// Commit runs the BeforeWrite hooks if nothing has been sent yet. Middleware calls
// it when a handler finished without writing, so hooks still get to set headers.
func (r *Response) Commit() {
	if !r.committed {
		r.runBefore()
	}
}

// Write writes body bytes, sending a 200 status first if none was sent.
func (r *Response) Write(b []byte) (int, error) {
	if !r.committed {
		r.WriteHeader(StatusOK)
	}
	n, err := r.Writer.Write(b)
	r.size += int64(n)
	return n, err
}

// WriteString writes s without converting it to a byte slice first.
func (r *Response) WriteString(s string) (int, error) {
	if !r.committed {
		r.WriteHeader(StatusOK)
	}
	n, err := io.WriteString(r.Writer, s)
	r.size += int64(n)
	return n, err
}

// ReadFrom lets io.Copy use the server's zero-copy path (sendfile) when possible.
func (r *Response) ReadFrom(src io.Reader) (int64, error) {
	if !r.committed {
		r.WriteHeader(StatusOK)
	}
	var (
		n   int64
		err error
	)
	if rf, ok := r.Writer.(io.ReaderFrom); ok {
		n, err = rf.ReadFrom(src)
	} else {
		n, err = io.Copy(writerOnly{r.Writer}, src)
	}
	r.size += n
	return n, err
}

type writerOnly struct{ io.Writer }

// Flush sends buffered data to the client.
func (r *Response) Flush() {
	if !r.committed {
		r.WriteHeader(StatusOK)
	}
	_ = nethttp.NewResponseController(r.Writer).Flush()
}

// Hijack lets the caller take over the connection (for example for WebSockets).
func (r *Response) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nethttp.NewResponseController(r.Writer).Hijack()
}

// Unwrap returns the underlying writer, for http.ResponseController.
func (r *Response) Unwrap() nethttp.ResponseWriter { return r.Writer }

// Status returns the status code sent, or 200 if nothing has been written yet
// (which is what net/http will send).
func (r *Response) Status() int {
	if r.status == 0 {
		return StatusOK
	}
	return r.status
}

// Size returns the number of body bytes written.
func (r *Response) Size() int64 { return r.size }

// Committed reports whether the status line and headers have been sent.
func (r *Response) Committed() bool { return r.committed }

// track records a status written by something other than this Response
// (standard middleware writing through the WrapMiddleware shim).
func (r *Response) track(code int) {
	if !r.committed {
		r.status = code
		r.committed = true
	}
}
