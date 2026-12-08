package middleware

import (
	"strconv"

	"github.com/isurutmv/cogwheel/http"
)

// SecureHeadersConfig configures SecureHeaders. Empty strings disable a header.
type SecureHeadersConfig struct {
	ContentTypeOptions      string // default "nosniff"
	FrameOptions            string // default "SAMEORIGIN"
	ReferrerPolicy          string // default "strict-origin-when-cross-origin"
	CrossOriginOpenerPolicy string // default "same-origin"
	ContentSecurityPolicy   string // off by default; set one tailored to your app
	PermissionsPolicy       string // off by default
	// HSTSMaxAge enables Strict-Transport-Security on HTTPS requests, in seconds.
	HSTSMaxAge            int
	HSTSIncludeSubdomains bool
	HSTSPreload           bool
}

// DefaultSecureHeaders is the configuration used by SecureHeaders.
var DefaultSecureHeaders = SecureHeadersConfig{
	ContentTypeOptions:      "nosniff",
	FrameOptions:            "SAMEORIGIN",
	ReferrerPolicy:          "strict-origin-when-cross-origin",
	CrossOriginOpenerPolicy: "same-origin",
}

// SecureHeaders sets common security headers with safe defaults.
func SecureHeaders() http.Middleware {
	return SecureHeadersWithConfig(DefaultSecureHeaders)
}

// SecureHeadersWithConfig returns SecureHeaders with custom settings.
func SecureHeadersWithConfig(cfg SecureHeadersConfig) http.Middleware {
	hsts := ""
	if cfg.HSTSMaxAge > 0 {
		hsts = "max-age=" + strconv.Itoa(cfg.HSTSMaxAge)
		if cfg.HSTSIncludeSubdomains {
			hsts += "; includeSubDomains"
		}
		if cfg.HSTSPreload {
			hsts += "; preload"
		}
	}
	headers := [][2]string{
		{"X-Content-Type-Options", cfg.ContentTypeOptions},
		{"X-Frame-Options", cfg.FrameOptions},
		{"Referrer-Policy", cfg.ReferrerPolicy},
		{"Cross-Origin-Opener-Policy", cfg.CrossOriginOpenerPolicy},
		{"Content-Security-Policy", cfg.ContentSecurityPolicy},
		{"Permissions-Policy", cfg.PermissionsPolicy},
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			h := c.Response().Header()
			for _, kv := range headers {
				if kv[1] != "" {
					h.Set(kv[0], kv[1])
				}
			}
			if hsts != "" && c.Scheme() == "https" {
				h.Set("Strict-Transport-Security", hsts)
			}
			return next(c)
		}
	}
}
