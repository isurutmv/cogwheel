package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	liveReloadPath   = "/__cogwheel/livereload"
	liveReloadScript = "/__cogwheel/livereload.js"
	liveReloadTag    = `<script src="` + liveReloadScript + `"></script>`
	liveReloadJS     = `(() => {
  const source = new EventSource("` + liveReloadPath + `");
  source.onmessage = (event) => { if (event.data === "reload") location.reload(); };
})();
`
)

// handler is the dev proxy: it forwards to the app, injects the live-reload script
// into HTML pages, waits for the app during restarts and shows build errors.
func (s *devServer) handler() http.Handler {
	target := &url.URL{Scheme: "http", Host: s.appAddr}
	s.transport = &http.Transport{
		DisableCompression:  true,
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     30 * time.Second,
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host // keep the browser's Host so URLs and cookies match
			pr.Out.Header.Del("Accept-Encoding")
		},
		Transport:      &retryTransport{base: s.transport, busy: s.busy.Load},
		ModifyResponse: injectLiveReload,
		FlushInterval:  -1, // stream server-sent events and other streaming responses
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			writeDevPage(w, r, http.StatusBadGateway, "Your app isn't responding",
				"Check the terminal running `cogwheel dev` for errors. This page reloads when the app is back.\n\n"+err.Error())
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case liveReloadPath:
			s.serveLiveReload(w, r)
			return
		case liveReloadScript:
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = io.WriteString(w, liveReloadJS)
			return
		}
		if msg := s.currentBuildErr(); msg != "" {
			writeDevPage(w, r, http.StatusInternalServerError, "Build failed", msg)
			return
		}
		rp.ServeHTTP(w, r)
	})
}

// serveLiveReload streams "reload" events to the browser.
func (s *devServer) serveLiveReload(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	ch := s.subscribe()
	defer s.unsubscribe(ch)

	_, _ = io.WriteString(w, "retry: 500\n\n")
	flusher.Flush()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			_, _ = io.WriteString(w, "data: reload\n\n")
		case <-ping.C:
			_, _ = io.WriteString(w, ": ping\n\n")
		}
		flusher.Flush()
	}
}

// retryTransport waits for the app while it is being rebuilt or restarted, so a
// browser refresh during a restart succeeds instead of failing.
type retryTransport struct {
	base http.RoundTripper
	busy func() bool
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil && req.Body != http.NoBody {
		b, err := io.ReadAll(req.Body)
		req.Body.Close()
		if err != nil {
			return nil, err
		}
		body = b
	}
	start := time.Now()
	for {
		attempt := req.Clone(req.Context())
		if body != nil {
			attempt.Body = io.NopCloser(bytes.NewReader(body))
			attempt.ContentLength = int64(len(body))
		}
		resp, err := t.base.RoundTrip(attempt)
		if err == nil || !isDialError(err) {
			return resp, err
		}
		waited := time.Since(start)
		if waited > 30*time.Second || (!t.busy() && waited > 2*time.Second) {
			return nil, err
		}
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func isDialError(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// injectLiveReload adds the live-reload script to uncompressed HTML responses.
func injectLiveReload(resp *http.Response) error {
	if resp.Request != nil && resp.Request.Method == http.MethodHead {
		return nil
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || resp.Header.Get("Content-Encoding") != "" {
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return err
	}
	body = injectScript(body)
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	return nil
}

func injectScript(page []byte) []byte {
	if i := bytes.LastIndex(bytes.ToLower(page), []byte("</body>")); i >= 0 {
		out := make([]byte, 0, len(page)+len(liveReloadTag))
		out = append(out, page[:i]...)
		out = append(out, liveReloadTag...)
		return append(out, page[i:]...)
	}
	return append(page, liveReloadTag...)
}

// writeDevPage renders a dev-server status page (or JSON for API clients). It
// includes the live-reload script so the browser recovers on its own.
func writeDevPage(w http.ResponseWriter, r *http.Request, status int, heading, detail string) {
	w.Header().Set("Cache-Control", "no-store")
	if strings.Contains(r.Header.Get("Accept"), "json") {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": heading, "error": detail})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>%s · cogwheel dev</title>
<style>
body{margin:0;background:#0f1115;color:#e6e8ee;font:15px/1.5 ui-sans-serif,system-ui,sans-serif}
main{max-width:960px;margin:64px auto;padding:0 24px}
.badge{display:inline-block;padding:2px 10px;border-radius:999px;background:#ff5a36;color:#fff;font-size:12px;font-weight:600}
h1{margin:12px 0 20px;font-size:24px}
pre{background:#0b0d11;border:1px solid #252a35;border-radius:10px;padding:16px 20px;overflow-x:auto;font:13px/1.6 ui-monospace,SFMono-Regular,Menlo,monospace;color:#fca5a5;white-space:pre-wrap}
p{color:#8b93a7;font-size:13px}
</style></head>
<body><main><span class="badge">cogwheel dev</span><h1>%s</h1><pre>%s</pre>
<p>Fix the problem and save; this page reloads automatically.</p></main>%s</body></html>`,
		html.EscapeString(heading), html.EscapeString(heading), html.EscapeString(detail), liveReloadTag)
}
