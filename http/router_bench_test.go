package http

import (
	nethttp "net/http"
	"net/http/httptest"
	"regexp"
	"testing"
)

// A representative slice of the GitHub API, the classic Go router benchmark.
var githubRoutes = []struct{ method, path string }{
	{"GET", "/authorizations"}, {"GET", "/authorizations/{id}"}, {"POST", "/authorizations"}, {"DELETE", "/authorizations/{id}"},
	{"GET", "/applications/{client_id}/tokens/{access_token}"}, {"DELETE", "/applications/{client_id}/tokens"},
	{"GET", "/events"}, {"GET", "/repos/{owner}/{repo}/events"}, {"GET", "/networks/{owner}/{repo}/events"},
	{"GET", "/orgs/{org}/events"}, {"GET", "/users/{user}/received_events"}, {"GET", "/users/{user}/events/orgs/{org}"},
	{"GET", "/notifications"}, {"GET", "/repos/{owner}/{repo}/notifications"}, {"PUT", "/notifications"},
	{"GET", "/notifications/threads/{id}"}, {"GET", "/notifications/threads/{id}/subscription"},
	{"GET", "/repos/{owner}/{repo}/stargazers"}, {"GET", "/users/{user}/starred"}, {"GET", "/user/starred"},
	{"GET", "/user/starred/{owner}/{repo}"}, {"PUT", "/user/starred/{owner}/{repo}"},
	{"GET", "/gists"}, {"GET", "/users/{user}/gists"}, {"GET", "/gists/public"}, {"GET", "/gists/starred"},
	{"GET", "/gists/{id}"}, {"POST", "/gists"}, {"PUT", "/gists/{id}/star"}, {"DELETE", "/gists/{id}"},
	{"GET", "/repos/{owner}/{repo}/git/blobs/{sha}"}, {"POST", "/repos/{owner}/{repo}/git/blobs"},
	{"GET", "/repos/{owner}/{repo}/git/commits/{sha}"}, {"GET", "/repos/{owner}/{repo}/git/refs"},
	{"GET", "/repos/{owner}/{repo}/git/tags/{sha}"}, {"GET", "/repos/{owner}/{repo}/git/trees/{sha}"},
	{"GET", "/issues"}, {"GET", "/user/issues"}, {"GET", "/orgs/{org}/issues"}, {"GET", "/repos/{owner}/{repo}/issues"},
	{"GET", "/repos/{owner}/{repo}/issues/{number}"}, {"POST", "/repos/{owner}/{repo}/issues"},
	{"GET", "/repos/{owner}/{repo}/assignees"}, {"GET", "/repos/{owner}/{repo}/assignees/{assignee}"},
	{"GET", "/repos/{owner}/{repo}/issues/{number}/comments"}, {"POST", "/repos/{owner}/{repo}/issues/{number}/comments"},
	{"GET", "/repos/{owner}/{repo}/labels"}, {"GET", "/repos/{owner}/{repo}/labels/{name}"},
	{"GET", "/repos/{owner}/{repo}/milestones/{number}/labels"}, {"GET", "/emojis"}, {"GET", "/gitignore/templates"},
	{"GET", "/gitignore/templates/{name}"}, {"POST", "/markdown"}, {"GET", "/meta"}, {"GET", "/rate_limit"},
	{"GET", "/users/{user}/orgs"}, {"GET", "/user/orgs"}, {"GET", "/orgs/{org}"}, {"GET", "/orgs/{org}/members"},
	{"GET", "/orgs/{org}/members/{user}"}, {"GET", "/orgs/{org}/teams"}, {"GET", "/teams/{id}"},
	{"GET", "/teams/{id}/members/{user}"}, {"GET", "/repos/{owner}/{repo}/pulls"}, {"GET", "/repos/{owner}/{repo}/pulls/{number}"},
	{"GET", "/repos/{owner}/{repo}/pulls/{number}/commits"}, {"GET", "/repos/{owner}/{repo}/pulls/{number}/files"},
	{"GET", "/repos/{owner}/{repo}/pulls/{number}/merge"}, {"PUT", "/repos/{owner}/{repo}/pulls/{number}/merge"},
	{"GET", "/user/repos"}, {"GET", "/users/{user}/repos"}, {"GET", "/orgs/{org}/repos"}, {"GET", "/repositories"},
	{"POST", "/user/repos"}, {"GET", "/repos/{owner}/{repo}"}, {"GET", "/repos/{owner}/{repo}/contributors"},
	{"GET", "/repos/{owner}/{repo}/languages"}, {"GET", "/repos/{owner}/{repo}/tags"}, {"GET", "/repos/{owner}/{repo}/branches"},
	{"GET", "/repos/{owner}/{repo}/branches/{branch}"}, {"DELETE", "/repos/{owner}/{repo}"},
	{"GET", "/repos/{owner}/{repo}/collaborators/{user}"}, {"GET", "/repos/{owner}/{repo}/commits/{sha}"},
	{"GET", "/repos/{owner}/{repo}/readme"}, {"GET", "/repos/{owner}/{repo}/contents/{path...}"},
	{"GET", "/repos/{owner}/{repo}/releases/{id}/assets"}, {"GET", "/search/repositories"}, {"GET", "/search/code"},
	{"GET", "/users/{user}"}, {"GET", "/user"}, {"GET", "/users"}, {"GET", "/user/emails"},
	{"GET", "/users/{user}/followers"}, {"GET", "/user/followers"}, {"GET", "/users/{user}/following/{target_user}"},
	{"GET", "/user/keys"}, {"GET", "/user/keys/{id}"}, {"DELETE", "/user/keys/{id}"},
}

var paramRE = regexp.MustCompile(`\{([a-z_]+)(\.\.\.)?\}`)

// concretePath turns /users/{user} into /users/user for requests.
func concretePath(p string) string {
	return paramRE.ReplaceAllStringFunc(p, func(m string) string {
		if m[len(m)-4:] == "...}" {
			return "docs/readme.md"
		}
		return m[1 : len(m)-1]
	})
}

type discardWriter struct{ h nethttp.Header }

func (w *discardWriter) Header() nethttp.Header      { return w.h }
func (w *discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (w *discardWriter) WriteHeader(int)             {}

// WriteString mirrors net/http's response writer, which avoids a []byte copy.
func (w *discardWriter) WriteString(s string) (int, error) { return len(s), nil }

func noop(*Context) error { return nil }

func benchRouter() *Router {
	r := NewRouter()
	for _, rt := range githubRoutes {
		r.Handle(rt.method, rt.path, noop)
	}
	r.Build()
	return r
}

func benchRequest(b *testing.B, h nethttp.Handler, method, path string) {
	b.Helper()
	req := httptest.NewRequest(method, path, nil)
	w := &discardWriter{h: nethttp.Header{}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		h.ServeHTTP(w, req)
	}
}

func BenchmarkRouterStatic(b *testing.B) {
	benchRequest(b, benchRouter(), "GET", "/user/repos")
}

func BenchmarkRouterParam(b *testing.B) {
	benchRequest(b, benchRouter(), "GET", "/users/cogwheel")
}

func BenchmarkRouterParam3Deep(b *testing.B) {
	benchRequest(b, benchRouter(), "GET", "/repos/isurutmv/cogwheel/pulls/42/files")
}

func BenchmarkRouterCatchAll(b *testing.B) {
	benchRequest(b, benchRouter(), "GET", "/repos/isurutmv/cogwheel/contents/docs/a/b/c.md")
}

func BenchmarkRouterNotFound(b *testing.B) {
	benchRequest(b, benchRouter(), "GET", "/definitely/not/here")
}

func BenchmarkRouterGitHubAll(b *testing.B) {
	r := benchRouter()
	reqs := make([]*nethttp.Request, len(githubRoutes))
	for i, rt := range githubRoutes {
		reqs[i] = httptest.NewRequest(rt.method, concretePath(rt.path), nil)
	}
	w := &discardWriter{h: nethttp.Header{}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, req := range reqs {
			r.ServeHTTP(w, req)
		}
	}
}

func BenchmarkParamAccess(b *testing.B) {
	r := NewRouter()
	var owner, number string
	r.Get("/repos/{owner}/{repo}/pulls/{number}", func(c *Context) error {
		owner, number = c.Param("owner"), c.Param("number")
		return nil
	})
	benchRequest(b, r, "GET", "/repos/isurutmv/cogwheel/pulls/42")
	_, _ = owner, number
}

func BenchmarkMiddlewareChain5(b *testing.B) {
	r := NewRouter()
	pass := func(next HandlerFunc) HandlerFunc { return func(c *Context) error { return next(c) } }
	r.Use(pass, pass, pass, pass, pass)
	r.Get("/users/{id}", noop)
	benchRequest(b, r, "GET", "/users/42")
}

func BenchmarkJSONResponse(b *testing.B) {
	r := NewRouter()
	r.Get("/users/{id}", func(c *Context) error {
		return c.JSON(StatusOK, Map{"id": c.Param("id"), "name": "Ada Lovelace", "admin": true})
	})
	benchRequest(b, r, "GET", "/users/42")
}

func BenchmarkStringResponse(b *testing.B) {
	r := NewRouter()
	r.Get("/", func(c *Context) error { return c.String(StatusOK, "Hello, World!") })
	benchRequest(b, r, "GET", "/")
}
