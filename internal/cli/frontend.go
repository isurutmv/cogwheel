package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/isurutmv/cogwheel/console"
)

// ---- templ ----------------------------------------------------------------------

// hasTemplFiles reports whether the project contains .templ files.
func (p *project) hasTemplFiles() bool {
	found := false
	_ = filepath.WalkDir(p.root, func(path string, d os.DirEntry, err error) error {
		if err != nil || found {
			return filepath.SkipDir
		}
		if d.IsDir() {
			if path != p.root && (ignoredDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".templ") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

var errNoTempl = errors.New("this project has .templ files but templ isn't available; add it as a tool with\n  go get -tool github.com/a-h/templ/cmd/templ@latest\nor install it with\n  go install github.com/a-h/templ/cmd/templ@latest")

// templCommand returns how to run templ: `go tool templ` when go.mod declares it
// as a tool, else a templ binary on PATH.
func (p *project) templCommand() ([]string, error) {
	if mod, err := os.ReadFile(p.path("go.mod")); err == nil && bytes.Contains(mod, []byte("github.com/a-h/templ/cmd/templ")) {
		return []string{"go", "tool", "templ"}, nil
	}
	if path, err := exec.LookPath("templ"); err == nil {
		return []string{path}, nil
	}
	return nil, errNoTempl
}

// generateTempl runs `templ generate` when the project uses templ and returns
// the generated *_templ.go files.
func (p *project) generateTempl(ctx context.Context) ([]string, error) {
	if !p.hasTemplFiles() {
		return nil, nil
	}
	argv, err := p.templCommand()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, argv[0], append(argv[1:], "generate")...) //nolint:gosec // the developer's own toolchain
	cmd.Dir = p.root
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("templ generate: %w\n%s", err, strings.TrimSpace(string(out)))
	}
	var files []string
	_ = filepath.WalkDir(p.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // skip unreadable entries
		}
		if d.IsDir() && path != p.root && (ignoredDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}
		if strings.HasSuffix(d.Name(), "_templ.go") {
			files = append(files, path)
		}
		return nil
	})
	return files, nil
}

// ---- Vite -----------------------------------------------------------------------

// viteConfig returns the project's Vite config file, or "".
func (p *project) viteConfig() string {
	if _, err := os.Stat(p.path("package.json")); err != nil {
		return ""
	}
	for _, name := range []string{"vite.config.js", "vite.config.ts", "vite.config.mjs", "vite.config.mts"} {
		if _, err := os.Stat(p.path(name)); err == nil {
			return name
		}
	}
	return ""
}

// viteOwned reports whether Vite handles changes to a path (with HMR), so the
// dev server shouldn't reload or rebuild for it.
func viteOwned(path string) bool {
	for _, prefix := range []string{"resources/js/", "resources/ts/", "resources/css/", "public/build/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return path == "public/hot"
}

// buildAssets runs `npm run build` when the project uses Vite.
func (p *project) buildAssets(ctx context.Context, out io.Writer) error {
	if p.viteConfig() == "" {
		return nil
	}
	if _, err := os.Stat(p.path("node_modules")); err != nil {
		return errors.New("vite: node_modules is missing; run `npm install` first (or pass --no-assets)")
	}
	cmd := exec.CommandContext(ctx, "npm", "run", "build")
	cmd.Dir = p.root
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("npm run build: %w", err)
	}
	return nil
}

// sidecar runs a long-lived helper process (the Vite dev server) next to the app,
// with its output prefixed.
type sidecar struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func startSidecar(dir, label string, out io.Writer, name string, args ...string) (*sidecar, error) {
	cmd := exec.Command(name, args...) //nolint:noctx // stopped explicitly with its process group
	cmd.Dir = dir
	w := &prefixWriter{w: out, prefix: label}
	cmd.Stdout, cmd.Stderr = w, w
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &sidecar{cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(s.done)
	}()
	return s, nil
}

func (s *sidecar) stop() {
	if s == nil {
		return
	}
	killProcessGroup(s.cmd)
	<-s.done
}

// prefixWriter prefixes every line written to w.
type prefixWriter struct {
	mu     sync.Mutex
	w      io.Writer
	prefix string
	buf    []byte
}

func (p *prefixWriter) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.buf = append(p.buf, b...)
	for {
		i := bytes.IndexByte(p.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(p.buf[:i]), "\r")
		p.buf = p.buf[i+1:]
		if strings.TrimSpace(line) != "" {
			fmt.Fprintf(p.w, "  %s %s\n", p.prefix, line)
		}
	}
	return len(b), nil
}

// ---- make:view ----------------------------------------------------------------------

type makeViewCommand struct{}

func (*makeViewCommand) Signature() string {
	return `make:view
		{name : View name, e.g. posts.index or posts/index}
		{--layout=layouts/app : Layout the page extends}
		{--partial : Create a partial in resources/views/partials}
		{--component : Create a component in resources/views/components}
		{--force : Overwrite the file if it exists}`
}
func (*makeViewCommand) Description() string { return "Create a new view template" }

func (*makeViewCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	name := strings.Trim(strings.ReplaceAll(c.Argument("name"), `\`, "/"), "/")
	name = strings.TrimSuffix(name, ".html")
	if !strings.Contains(name, "/") {
		name = strings.ReplaceAll(name, ".", "/")
	}
	if name == "" || strings.Contains(name, "..") {
		return fmt.Errorf("%q is not a valid view name", c.Argument("name"))
	}
	var body string
	switch {
	case c.Flag("partial"), c.Flag("component"):
		dir := "partials"
		if c.Flag("component") {
			dir = "components"
		}
		if !strings.HasPrefix(name, dir+"/") {
			name = dir + "/" + name
		}
		body = "{{/* " + name + `: render with {{template "` + name + `" .}} */}}` + "\n<div>\n</div>\n"
	default:
		layout := c.Option("layout")
		body = fmt.Sprintf("{{extends %q}}\n\n{{define \"title\"}}%s{{end}}\n\n{{define \"content\"}}\n<h1>%s</h1>\n{{end}}\n",
			layout, title(filepath.Base(name)), title(filepath.Base(name)))
	}
	rel := filepath.ToSlash(filepath.Join("resources", "views", name+".html"))
	target := p.path(filepath.FromSlash(rel))
	if _, err := os.Stat(target); err == nil && !c.Flag("force") {
		return fmt.Errorf("view [%s] already exists (use --force to overwrite)", rel)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(target, []byte(body), 0o644); err != nil { //nolint:gosec // inside the project
		return err
	}
	c.Info("View %s created successfully.", c.Bold("["+rel+"]"))
	return nil
}
