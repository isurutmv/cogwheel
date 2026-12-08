package session

import (
	"context"
	"errors"
	nethttp "net/http"
	"strings"

	"github.com/isurutmv/cogwheel/http"
)

// ErrTokenMismatch is returned when a form's CSRF token is missing or wrong. It
// renders as 419 Page Expired, like Laravel.
var ErrTokenMismatch = http.NewError(419, "CSRF token mismatch.")

var errNoSession = errors.New("session: CSRF needs the session middleware before it")

// CSRFConfig configures CSRF.
type CSRFConfig struct {
	// Except lists paths that skip the check; a trailing * matches a prefix:
	// "/webhooks/*".
	Except []string
	// Cookie names the cookie that exposes the token to JavaScript (default
	// "XSRF-TOKEN"); axios and similar clients send it back as X-XSRF-TOKEN.
	Cookie string
	// NoCookie disables that cookie.
	NoCookie bool
	// Secure marks the cookie HTTPS-only.
	Secure bool
}

// CSRF protects forms against cross-site request forgery: POST, PUT, PATCH and
// DELETE requests must carry the session's token in a `_token` form field or an
// X-CSRF-TOKEN or X-XSRF-TOKEN header. Put {{.csrf_field}} in every form (see the
// view package). Install it after the session middleware.
func CSRF(cfg ...CSRFConfig) http.Middleware {
	var c CSRFConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	if c.Cookie == "" {
		c.Cookie = "XSRF-TOKEN"
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(hc *http.Context) error {
			s := From(hc)
			if s == nil {
				return errNoSession
			}
			token := s.Token() // make sure it exists before the session is saved
			req := hc.Request()
			if !safeMethod(req.Method) && !excepted(c.Except, req.URL.Path) && !skipped(hc) && !s.tokenMatches(submittedToken(req)) {
				return ErrTokenMismatch
			}
			if !c.NoCookie {
				hc.Response().BeforeWrite(func() {
					if t := s.String(keyToken); t != "" {
						token = t
					}
					// Readable by JavaScript on purpose (axios sends it back); Secure follows config.
					hc.SetCookie(&nethttp.Cookie{Name: c.Cookie, Value: token, Path: "/", Secure: c.Secure, SameSite: nethttp.SameSiteLaxMode}) //nolint:gosec // see above
				})
			}
			return next(hc)
		}
	}
}

func safeMethod(m string) bool {
	return m == nethttp.MethodGet || m == nethttp.MethodHead || m == nethttp.MethodOptions || m == nethttp.MethodTrace
}

func excepted(except []string, path string) bool {
	for _, e := range except {
		if p, ok := strings.CutSuffix(e, "*"); ok {
			if strings.HasPrefix(path, p) {
				return true
			}
		} else if e == path {
			return true
		}
	}
	return false
}

func submittedToken(req *nethttp.Request) string {
	if t := req.Header.Get("X-CSRF-TOKEN"); t != "" {
		return t
	}
	if t := req.Header.Get("X-XSRF-TOKEN"); t != "" {
		return t
	}
	ct := req.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "application/x-www-form-urlencoded") || strings.HasPrefix(ct, "multipart/form-data") {
		return req.FormValue("_token")
	}
	return ""
}

// Token returns the CSRF token of the request's session ("" without a session),
// for forms and meta tags: <meta name="csrf-token" content="...">.
func Token(ctx context.Context) string {
	if s := From(ctx); s != nil {
		return s.Token()
	}
	return ""
}

const skipCSRFKey = "cogwheel.csrf.skip"

// SkipCSRF exempts a request from CSRF verification. The test client calls it,
// as Laravel's tests skip the check; browsers have no way to.
func SkipCSRF(c *http.Context) { c.Set(skipCSRFKey, true) }

func skipped(c *http.Context) bool {
	_, ok := c.Get(skipCSRFKey)
	return ok
}
