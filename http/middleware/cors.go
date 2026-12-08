package middleware

import (
	"strconv"
	"strings"

	"github.com/isurutmv/cogwheel/http"
)

// CORSConfig configures cross-origin resource sharing.
type CORSConfig struct {
	// AllowOrigins lists allowed origins. "*" allows any origin; entries such as
	// "https://*.example.com" allow subdomains. Default: ["*"].
	AllowOrigins []string
	// AllowOriginFunc, when set, decides instead of AllowOrigins.
	AllowOriginFunc func(origin string) bool
	// AllowMethods for preflight responses. Default: GET, HEAD, POST, PUT, PATCH, DELETE.
	AllowMethods []string
	// AllowHeaders for preflight responses. Default: echo the requested headers.
	AllowHeaders []string
	// ExposeHeaders lets browsers read these response headers.
	ExposeHeaders []string
	// AllowCredentials permits cookies and Authorization headers. It cannot be
	// combined with the "*" origin.
	AllowCredentials bool
	// MaxAge caches preflight results, in seconds.
	MaxAge int
}

// CORS allows cross-origin requests from any origin, without credentials.
func CORS() http.Middleware {
	return CORSWithConfig(CORSConfig{})
}

// CORSWithConfig returns CORS middleware with custom settings. Register it with
// Router.Use so it also answers preflight requests for paths that only define
// other methods.
func CORSWithConfig(cfg CORSConfig) http.Middleware {
	if len(cfg.AllowOrigins) == 0 && cfg.AllowOriginFunc == nil {
		cfg.AllowOrigins = []string{"*"}
	}
	if len(cfg.AllowMethods) == 0 {
		cfg.AllowMethods = []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	}
	wildcard := false
	for _, o := range cfg.AllowOrigins {
		if o == "*" {
			wildcard = true
		}
	}
	if wildcard && cfg.AllowCredentials {
		// Reflecting every origin with credentials lets any website act as the user.
		panic("middleware: CORS AllowCredentials cannot be combined with the \"*\" origin; list the allowed origins")
	}
	allowMethods := strings.Join(cfg.AllowMethods, ", ")
	allowHeaders := strings.Join(cfg.AllowHeaders, ", ")
	exposeHeaders := strings.Join(cfg.ExposeHeaders, ", ")
	maxAge := ""
	if cfg.MaxAge > 0 {
		maxAge = strconv.Itoa(cfg.MaxAge)
	}

	allowed := func(origin string) bool {
		if cfg.AllowOriginFunc != nil {
			return cfg.AllowOriginFunc(origin)
		}
		for _, o := range cfg.AllowOrigins {
			if o == "*" || strings.EqualFold(o, origin) || matchWildcardOrigin(o, origin) {
				return true
			}
		}
		return false
	}

	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			h := c.Response().Header()
			h.Add("Vary", "Origin")
			origin := c.Header("Origin")
			if origin == "" {
				return next(c)
			}
			preflight := c.Method() == http.MethodOptions && c.Header("Access-Control-Request-Method") != ""
			ok := allowed(origin)

			if ok {
				if wildcard && !cfg.AllowCredentials {
					h.Set("Access-Control-Allow-Origin", "*")
				} else {
					h.Set("Access-Control-Allow-Origin", origin)
				}
				if cfg.AllowCredentials {
					h.Set("Access-Control-Allow-Credentials", "true")
				}
			}
			if !preflight {
				if ok && exposeHeaders != "" {
					h.Set("Access-Control-Expose-Headers", exposeHeaders)
				}
				return next(c)
			}

			h.Add("Vary", "Access-Control-Request-Method")
			h.Add("Vary", "Access-Control-Request-Headers")
			if ok {
				h.Set("Access-Control-Allow-Methods", allowMethods)
				if allowHeaders != "" {
					h.Set("Access-Control-Allow-Headers", allowHeaders)
				} else if req := c.Header("Access-Control-Request-Headers"); req != "" {
					h.Set("Access-Control-Allow-Headers", req)
				}
				if maxAge != "" {
					h.Set("Access-Control-Max-Age", maxAge)
				}
			}
			return c.NoContent(http.StatusNoContent)
		}
	}
}

// matchWildcardOrigin matches patterns like "https://*.example.com".
func matchWildcardOrigin(pattern, origin string) bool {
	before, after, ok := strings.Cut(pattern, "*")
	if !ok {
		return false
	}
	if len(origin) < len(before)+len(after) {
		return false
	}
	if !strings.EqualFold(origin[:len(before)], before) || !strings.EqualFold(origin[len(origin)-len(after):], after) {
		return false
	}
	// The wildcard must cover subdomain labels only, not a scheme or path.
	middle := origin[len(before) : len(origin)-len(after)]
	return middle != "" && !strings.ContainsAny(middle, "/:")
}
