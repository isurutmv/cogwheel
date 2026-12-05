package view

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"strings"
	"sync"
)

type manifestChunk struct {
	File    string   `json:"file"`
	CSS     []string `json:"css"`
	Imports []string `json:"imports"`
	IsEntry bool     `json:"isEntry"`
}

type viteState struct {
	mu       sync.Mutex
	manifest map[string]manifestChunk
}

// viteTags renders the tags for Vite entry points: {{vite "resources/js/app.js"}}.
// With a dev server (Config.ViteDevServer, or a "hot" file in Public) it points
// at the server with hot module replacement; otherwise it reads Vite's manifest
// and links the hashed build files, their CSS and module preloads.
func (e *Engine) viteTags(entries ...string) (template.HTML, error) {
	if dev := e.viteDevServer(); dev != "" {
		var b strings.Builder
		b.WriteString(`<script type="module" src="` + template.HTMLEscapeString(dev+"/@vite/client") + `"></script>`)
		for _, entry := range entries {
			src := template.HTMLEscapeString(dev + "/" + strings.TrimLeft(entry, "/"))
			if isCSS(entry) {
				b.WriteString(`<link rel="stylesheet" href="` + src + `">`)
			} else {
				b.WriteString(`<script type="module" src="` + src + `"></script>`)
			}
		}
		return template.HTML(b.String()), nil //nolint:gosec // escaped above
	}
	manifest, err := e.viteManifest()
	if err != nil {
		return "", err
	}
	base := strings.TrimRight(e.cfg.AssetURL, "/") + "/" + strings.Trim(e.cfg.ViteBuildDir, "/") + "/"
	var css, preload, scripts []string
	seenCSS, seenPreload := map[string]bool{}, map[string]bool{}
	var collect func(name string, entry bool) error
	collect = func(name string, entry bool) error {
		chunk, ok := manifest[name]
		if !ok {
			return fmt.Errorf("view: %q is not in the Vite manifest (run `npm run build`)", name)
		}
		// Dependencies first, so their CSS comes before the entry's own.
		for _, imp := range chunk.Imports {
			if err := collect(imp, false); err != nil {
				return err
			}
		}
		for _, c := range chunk.CSS {
			if !seenCSS[c] {
				seenCSS[c] = true
				css = append(css, c)
			}
		}
		switch {
		case entry && isCSS(chunk.File):
			if !seenCSS[chunk.File] {
				seenCSS[chunk.File] = true
				css = append(css, chunk.File)
			}
		case entry:
			scripts = append(scripts, chunk.File)
		case !seenPreload[chunk.File]:
			seenPreload[chunk.File] = true
			preload = append(preload, chunk.File)
		}
		return nil
	}
	for _, entry := range entries {
		if err := collect(strings.TrimLeft(entry, "/"), true); err != nil {
			return "", err
		}
	}
	var b strings.Builder
	for _, f := range css {
		b.WriteString(`<link rel="stylesheet" href="` + template.HTMLEscapeString(base+f) + `">`)
	}
	for _, f := range preload {
		b.WriteString(`<link rel="modulepreload" href="` + template.HTMLEscapeString(base+f) + `">`)
	}
	for _, f := range scripts {
		b.WriteString(`<script type="module" src="` + template.HTMLEscapeString(base+f) + `"></script>`)
	}
	return template.HTML(b.String()), nil //nolint:gosec // escaped above
}

func isCSS(name string) bool {
	for _, ext := range []string{".css", ".scss", ".sass", ".less", ".styl", ".pcss"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

// viteReactRefresh renders the preamble @vitejs/plugin-react needs for fast
// refresh while the Vite dev server runs, and nothing otherwise. Put
// {{viteReactRefresh}} before {{vite ...}} in React apps.
func (e *Engine) viteReactRefresh() template.HTML {
	dev := e.viteDevServer()
	if dev == "" {
		return ""
	}
	src, _ := json.Marshal(dev + "/@react-refresh")
	return template.HTML(`<script type="module">import RefreshRuntime from ` + string(src) + `;` + //nolint:gosec // a JSON string
		`RefreshRuntime.injectIntoGlobalHook(window);window.$RefreshReg$ = () => {};` +
		`window.$RefreshSig$ = () => (type) => type;window.__vite_plugin_react_preamble_installed__ = true;</script>`)
}

func (e *Engine) viteDevServer() string {
	if e.cfg.ViteDevServer != "" {
		return strings.TrimRight(e.cfg.ViteDevServer, "/")
	}
	if e.cfg.Public == nil {
		return ""
	}
	if b, err := fs.ReadFile(e.cfg.Public, "hot"); err == nil {
		return strings.TrimRight(strings.TrimSpace(string(b)), "/")
	}
	return ""
}

func (e *Engine) viteManifest() (map[string]manifestChunk, error) {
	e.vite.mu.Lock()
	defer e.vite.mu.Unlock()
	if e.vite.manifest != nil && !e.cfg.Reload {
		return e.vite.manifest, nil
	}
	if e.cfg.Public == nil {
		return nil, fmt.Errorf("view: vite needs Config.Public")
	}
	dir := strings.Trim(e.cfg.ViteBuildDir, "/")
	var raw []byte
	var err error
	for _, p := range []string{dir + "/.vite/manifest.json", dir + "/manifest.json"} {
		if raw, err = fs.ReadFile(e.cfg.Public, p); err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("view: Vite manifest not found in %s (run `npm run build`, or start `npm run dev`)", dir)
	}
	m := map[string]manifestChunk{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("view: invalid Vite manifest: %w", err)
	}
	e.vite.manifest = m
	return m, nil
}
