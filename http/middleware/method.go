package middleware

import (
	"strings"

	"github.com/isurutmv/cogwheel/http"
)

// MethodOverride lets HTML forms, which can only send GET and POST, reach PUT,
// PATCH and DELETE routes: a POST with a `_method` form field (or an
// X-HTTP-Method-Override header) is routed as that method. Register it with
// r.Pre, since routing happens before ordinary middleware runs:
//
//	r.Pre(middleware.MethodOverride())
//
//	<form method="POST" action="/posts/1">
//		<input type="hidden" name="_method" value="DELETE">
func MethodOverride() http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			req := c.Request()
			if req.Method == http.MethodPost {
				m := req.Header.Get("X-HTTP-Method-Override")
				if m == "" {
					ct := req.Header.Get("Content-Type")
					if strings.HasPrefix(ct, "application/x-www-form-urlencoded") || strings.HasPrefix(ct, "multipart/form-data") {
						m = req.FormValue("_method")
					}
				}
				switch m = strings.ToUpper(strings.TrimSpace(m)); m {
				case http.MethodPut, http.MethodPatch, http.MethodDelete:
					req.Method = m
				}
			}
			return next(c)
		}
	}
}
