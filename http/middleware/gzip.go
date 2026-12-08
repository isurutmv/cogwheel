package middleware

import (
	"bufio"
	"compress/gzip"
	"net"
	nethttp "net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/isurutmv/cogwheel/http"
)

// GzipConfig configures Gzip.
type GzipConfig struct {
	// Level is the compression level. Default: gzip.DefaultCompression.
	Level int
	// MinLength is the smallest body worth compressing, in bytes. Default: 1024.
	MinLength int
}

// Gzip compresses responses for clients that accept gzip. Only compressible
// content types (text, JSON, JavaScript, XML, SVG, WebAssembly) at least
// MinLength bytes long are compressed.
func Gzip() http.Middleware {
	return GzipWithConfig(GzipConfig{})
}

// GzipWithConfig returns Gzip with custom settings.
func GzipWithConfig(cfg GzipConfig) http.Middleware {
	if cfg.Level == 0 {
		cfg.Level = gzip.DefaultCompression
	}
	if cfg.MinLength <= 0 {
		cfg.MinLength = 1024
	}
	pool := &sync.Pool{New: func() any {
		w, err := gzip.NewWriterLevel(nil, cfg.Level)
		if err != nil {
			panic("middleware: invalid gzip level " + strconv.Itoa(cfg.Level))
		}
		return w
	}}
	pool.Put(pool.New()) // validate the level at startup

	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			req := c.Request()
			if !strings.Contains(req.Header.Get("Accept-Encoding"), "gzip") ||
				req.Method == http.MethodHead ||
				req.Header.Get("Upgrade") != "" {
				return next(c)
			}
			res := c.Response()
			orig := res.Writer
			gw := &gzipWriter{ResponseWriter: orig, pool: pool, minLength: cfg.MinLength}
			res.Writer = gw
			err := next(c)
			closeErr := gw.Close()
			res.Writer = orig
			if err != nil {
				return err
			}
			return closeErr
		}
	}
}

// gzipWriter buffers the first MinLength bytes to decide whether compression is
// worthwhile, then streams either compressed or plain output.
type gzipWriter struct {
	nethttp.ResponseWriter
	pool      *sync.Pool
	gz        *gzip.Writer
	minLength int

	status   int
	buf      []byte
	decided  bool
	compress bool
}

func (w *gzipWriter) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	if code >= 100 && code < 200 && code != nethttp.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.status = code
	h := w.Header()
	switch {
	case code == nethttp.StatusNoContent || code == nethttp.StatusNotModified || code < 200:
		_ = w.decide(false)
	case h.Get("Content-Encoding") != "":
		_ = w.decide(false)
	default:
		if cl := h.Get("Content-Length"); cl != "" {
			if n, err := strconv.Atoi(cl); err == nil && n < w.minLength {
				_ = w.decide(false) // nothing is buffered yet, so this cannot fail
			}
		}
	}
}

func (w *gzipWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(nethttp.StatusOK)
	}
	if w.decided {
		if w.compress {
			return w.gz.Write(p)
		}
		return w.ResponseWriter.Write(p)
	}
	w.buf = append(w.buf, p...)
	if len(w.buf) >= w.minLength {
		if err := w.decide(w.compressible()); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (w *gzipWriter) compressible() bool {
	h := w.Header()
	if h.Get("Content-Type") == "" && len(w.buf) > 0 {
		h.Set("Content-Type", nethttp.DetectContentType(w.buf))
	}
	ct := h.Get("Content-Type")
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ct = strings.TrimSpace(strings.ToLower(ct))
	switch {
	case strings.HasPrefix(ct, "text/"),
		strings.HasSuffix(ct, "+json"), strings.HasSuffix(ct, "+xml"),
		ct == "application/json", ct == "application/javascript", ct == "application/xml",
		ct == "image/svg+xml", ct == "application/wasm":
		return true
	}
	return false
}

// decide sends headers and any buffered bytes, compressed or not.
func (w *gzipWriter) decide(compress bool) error {
	w.decided = true
	w.compress = compress
	h := w.Header()
	if h.Get("Content-Type") == "" && len(w.buf) > 0 {
		h.Set("Content-Type", nethttp.DetectContentType(w.buf))
	}
	if compress {
		h.Set("Content-Encoding", "gzip")
		h.Add("Vary", "Accept-Encoding")
		h.Del("Content-Length")
		w.gz = w.pool.Get().(*gzip.Writer)
		w.gz.Reset(w.ResponseWriter)
	}
	if w.status == 0 {
		w.status = nethttp.StatusOK
	}
	w.ResponseWriter.WriteHeader(w.status)
	if len(w.buf) == 0 {
		return nil
	}
	var err error
	if compress {
		_, err = w.gz.Write(w.buf)
	} else {
		_, err = w.ResponseWriter.Write(w.buf)
	}
	w.buf = nil
	return err
}

// Close flushes buffered output. If nothing was written at all it does nothing,
// leaving the response free for the error handler.
func (w *gzipWriter) Close() error {
	if !w.decided {
		if w.status == 0 && len(w.buf) == 0 {
			return nil
		}
		if err := w.decide(false); err != nil { // smaller than MinLength
			return err
		}
	}
	if w.compress && w.gz != nil {
		err := w.gz.Close()
		w.gz.Reset(nil)
		w.pool.Put(w.gz)
		w.gz = nil
		return err
	}
	return nil
}

// Flush sends buffered data; streaming responses are compressed if their type allows.
func (w *gzipWriter) Flush() {
	if !w.decided {
		if w.status == 0 {
			w.WriteHeader(nethttp.StatusOK)
		}
		if !w.decided {
			_ = w.decide(w.compressible())
		}
	}
	if w.compress {
		_ = w.gz.Flush()
	}
	_ = nethttp.NewResponseController(w.ResponseWriter).Flush()
}

func (w *gzipWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nethttp.NewResponseController(w.ResponseWriter).Hijack()
}

func (w *gzipWriter) Unwrap() nethttp.ResponseWriter { return w.ResponseWriter }
