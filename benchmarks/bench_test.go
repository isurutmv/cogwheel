package benchmarks

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-chi/chi/v5"
	"github.com/labstack/echo/v4"

	cogwheel "github.com/isurutmv/cogwheel/http"
)

var (
	paramRE    = regexp.MustCompile(`\{([a-z_]+)\}`)
	catchAllRE = regexp.MustCompile(`\{([a-z_]+)\.\.\.\}`)
)

func colonStyle(p string, wildcard func(name string) string) string {
	p = catchAllRE.ReplaceAllStringFunc(p, func(m string) string { return wildcard(m[1 : len(m)-4]) })
	return paramRE.ReplaceAllString(p, ":$1")
}

func concrete(p string) string {
	p = catchAllRE.ReplaceAllString(p, "docs/readme.md")
	return paramRE.ReplaceAllString(p, "$1")
}

// ---- Router constructors (empty handlers, so only routing is measured) -----

func newCogwheel() http.Handler {
	r := cogwheel.NewRouter()
	for _, rt := range githubRoutes {
		r.Handle(rt.method, rt.path, func(*cogwheel.Context) error { return nil })
	}
	r.Build()
	return r
}

func newGin() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	for _, rt := range githubRoutes {
		r.Handle(rt.method, colonStyle(rt.path, func(n string) string { return "*" + n }), func(*gin.Context) {})
	}
	return r
}

func newEcho() http.Handler {
	e := echo.New()
	for _, rt := range githubRoutes {
		e.Add(rt.method, colonStyle(rt.path, func(string) string { return "*" }), func(echo.Context) error { return nil })
	}
	return e
}

func newChi() http.Handler {
	r := chi.NewRouter()
	for _, rt := range githubRoutes {
		p := catchAllRE.ReplaceAllString(rt.path, "*")
		r.MethodFunc(rt.method, p, func(http.ResponseWriter, *http.Request) {})
	}
	return r
}

func newServeMux() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range githubRoutes {
		mux.HandleFunc(rt.method+" "+rt.path, func(http.ResponseWriter, *http.Request) {})
	}
	return mux
}

var routers = []struct {
	name string
	new  func() http.Handler
}{
	{"Cogwheel", newCogwheel},
	{"Gin", newGin},
	{"Echo", newEcho},
	{"Chi", newChi},
	{"ServeMux", newServeMux},
}

// ---- Harness -----------------------------------------------------------------

type discardWriter struct{ h http.Header }

func (w *discardWriter) Header() http.Header                 { return w.h }
func (w *discardWriter) Write(b []byte) (int, error)         { return len(b), nil }
func (w *discardWriter) WriteString(s string) (int, error)   { return len(s), nil }
func (w *discardWriter) WriteHeader(int)                     {}
func (w *discardWriter) ReadFrom(r io.Reader) (int64, error) { return io.Copy(io.Discard, r) }

func benchOne(b *testing.B, method, path string) {
	for _, rt := range routers {
		b.Run(rt.name, func(b *testing.B) {
			h := rt.new()
			req := httptest.NewRequest(method, path, nil)
			w := &discardWriter{h: http.Header{}}
			b.ReportAllocs()
			for b.Loop() {
				h.ServeHTTP(w, req)
			}
		})
	}
}

func BenchmarkStatic(b *testing.B) { benchOne(b, "GET", "/user/repos") }
func BenchmarkParam(b *testing.B)  { benchOne(b, "GET", "/users/cogwheel") }
func BenchmarkParam3(b *testing.B) { benchOne(b, "GET", "/repos/isurutmv/cogwheel/pulls/42/files") }
func BenchmarkCatchAll(b *testing.B) {
	benchOne(b, "GET", "/repos/isurutmv/cogwheel/contents/a/b/c.md")
}

func BenchmarkGitHubAll(b *testing.B) {
	reqs := make([]*http.Request, len(githubRoutes))
	for i, rt := range githubRoutes {
		reqs[i] = httptest.NewRequest(rt.method, concrete(rt.path), nil)
	}
	for _, rt := range routers {
		b.Run(rt.name, func(b *testing.B) {
			h := rt.new()
			w := &discardWriter{h: http.Header{}}
			b.ReportAllocs()
			for b.Loop() {
				for _, req := range reqs {
					h.ServeHTTP(w, req)
				}
			}
		})
	}
}

// TestAllRoutersMatchEveryRoute guards against a benchmark silently measuring 404s.
func TestAllRoutersMatchEveryRoute(t *testing.T) {
	for _, rt := range routers {
		h := rt.new()
		for _, route := range githubRoutes {
			path := concrete(route.path)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(route.method, path, nil))
			if rec.Code == 404 || rec.Code == 405 {
				t.Errorf("%s: %s %s -> %d", rt.name, route.method, path, rec.Code)
			}
		}
	}
}
