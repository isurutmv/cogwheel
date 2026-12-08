package openapi

import (
	"html/template"
	"strings"
	"sync"

	"github.com/isurutmv/cogwheel/http"
)

// ScalarScript is the API reference viewer the docs page loads, from a CDN.
const ScalarScript = "https://cdn.jsdelivr.net/npm/@scalar/api-reference"

// UIConfig configures the docs page.
type UIConfig struct {
	Config
	// Prefix is where the routes go (default "/_cogwheel").
	Prefix string
	// Script is the viewer's script URL (default ScalarScript).
	Script string
}

var page = template.Must(template.New("docs").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · API reference</title>
</head>
<body>
<script id="api-reference" data-url="{{.Spec}}"></script>
<script src="{{.Script}}"></script>
</body>
</html>
`))

// Routes serves the document at <prefix>/openapi.json and a browsable
// reference at <prefix>/docs. The document is built on the first request, once
// every route is registered. Register these only where the API description may
// be public (new projects do it in development).
func Routes(r *http.Router, cfg UIConfig) {
	prefix := strings.TrimRight(cfg.Prefix, "/")
	if prefix == "" {
		prefix = "/_cogwheel"
	}
	script := cfg.Script
	if script == "" {
		script = ScalarScript
	}
	var once sync.Once
	var spec []byte
	var specErr error
	r.Get(prefix+"/openapi.json", func(c *http.Context) error {
		once.Do(func() { spec, specErr = Generate(r, cfg.Config).JSON() })
		if specErr != nil {
			return specErr
		}
		return c.Blob(http.StatusOK, "application/json", spec)
	}).Undocumented()
	r.Get(prefix+"/docs", func(c *http.Context) error {
		var b strings.Builder
		title := cfg.Title
		if title == "" {
			title = "API"
		}
		if err := page.Execute(&b, map[string]string{"Title": title, "Spec": prefix + "/openapi.json", "Script": script}); err != nil {
			return err
		}
		return c.HTML(http.StatusOK, b.String())
	}).Undocumented()
}
