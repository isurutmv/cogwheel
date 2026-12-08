package middleware

import (
	"mime"
	nethttp "net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/http"
)

// VersionConfig configures APIVersion.
type VersionConfig struct {
	// Default is the version of requests that don't ask for one.
	Default string
	// Supported lists the versions clients may ask for (any, when empty).
	// Others get a 400.
	Supported []string
	// Header is the request header that names a version (default
	// "X-API-Version").
	Header string
}

var vendorVersion = regexp.MustCompile(`^application/vnd\.[^.+]+\.v?([^+;]+)\+json$`)

// APIVersion picks the API version of each request from what the client asks
// for, for APIs versioned by header rather than by URL:
//
//	X-API-Version: 2
//	Accept: application/json; version=2
//	Accept: application/vnd.acme.v2+json
//
// Handlers read it with http.APIVersion(c). The response says which version
// answered in the same header, and varies on it.
func APIVersion(cfg VersionConfig) http.Middleware {
	if cfg.Header == "" {
		cfg.Header = "X-API-Version"
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			v := requestedVersion(c, cfg.Header)
			if v == "" {
				v = cfg.Default
			}
			if len(cfg.Supported) > 0 && !slices.Contains(cfg.Supported, v) {
				return http.NewError(http.StatusBadRequest, "Unsupported API version "+strconv.Quote(v)+
					"; supported: "+strings.Join(cfg.Supported, ", ")+".")
			}
			http.SetAPIVersion(c, v)
			h := c.Response().Header()
			h.Set(cfg.Header, v)
			h.Add("Vary", cfg.Header)
			h.Add("Vary", "Accept")
			return next(c)
		}
	}
}

func requestedVersion(c *http.Context, header string) string {
	if v := strings.TrimSpace(c.Header(header)); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	for _, part := range strings.Split(c.Header("Accept"), ",") {
		mt, params, err := mime.ParseMediaType(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		if v := params["version"]; v != "" {
			return strings.TrimPrefix(v, "v")
		}
		if m := vendorVersion.FindStringSubmatch(mt); m != nil {
			return m[1]
		}
	}
	return ""
}

// DeprecationConfig describes a deprecated API or route.
type DeprecationConfig struct {
	// Since is when it was deprecated (zero: just "deprecated").
	Since time.Time
	// Sunset is when it stops working (zero: not announced).
	Sunset time.Time
	// Link points at documentation about the deprecation or the replacement.
	Link string
}

// Deprecated marks responses as coming from a deprecated API, with the
// standard Deprecation (RFC 9745), Sunset (RFC 8594) and Link headers, so
// clients and API gateways can warn:
//
//	r.Middleware(middleware.Deprecated(middleware.DeprecationConfig{
//		Sunset: time.Date(2027, 6, 30, 0, 0, 0, 0, time.UTC),
//		Link:   "https://example.com/docs/v2",
//	})).Version("v1", routes.V1)
func Deprecated(cfg DeprecationConfig) http.Middleware {
	deprecation := "true"
	if !cfg.Since.IsZero() {
		deprecation = "@" + strconv.FormatInt(cfg.Since.Unix(), 10)
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(c *http.Context) error {
			h := c.Response().Header()
			h.Set("Deprecation", deprecation)
			if !cfg.Sunset.IsZero() {
				h.Set("Sunset", cfg.Sunset.UTC().Format(nethttp.TimeFormat))
			}
			if cfg.Link != "" {
				h.Add("Link", "<"+cfg.Link+`>; rel="deprecation"`)
			}
			return next(c)
		}
	}
}
