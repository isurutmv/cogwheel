package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
)

const frameworkModule = "github.com/isurutmv/cogwheel"

// project is a Cogwheel application on disk.
type project struct {
	root   string // directory containing go.mod
	module string // module path
}

var errNotProject = errors.New("not inside a Cogwheel project (looked for a go.mod next to cmd/app)")

// findProject walks up from dir to the nearest go.mod whose module has cmd/app.
func findProject(dir string) (*project, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for {
		if mod, err := readModulePath(filepath.Join(dir, "go.mod")); err == nil {
			if st, err := os.Stat(filepath.Join(dir, "cmd", "app")); err == nil && st.IsDir() {
				return &project{root: dir, module: mod}, nil
			}
			return nil, errNotProject
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, errNotProject
		}
		dir = parent
	}
}

func readModulePath(goMod string) (string, error) {
	data, err := os.ReadFile(goMod)
	if err != nil {
		return "", err
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if rest, ok := strings.CutPrefix(line, "module"); ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
			mod := strings.TrimSpace(rest)
			if unq, err := strconv.Unquote(mod); err == nil {
				mod = unq
			}
			return mod, nil
		}
	}
	return "", fmt.Errorf("%s has no module line", goMod)
}

// path joins parts onto the project root.
func (p *project) path(parts ...string) string {
	return filepath.Join(append([]string{p.root}, parts...)...)
}

// devBin returns a path under storage/framework/dev for build artifacts.
func (p *project) devBin(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return p.path("storage", "framework", "dev", name)
}

// goBuild compiles ./cmd/app to out and returns the compiler output on failure.
func (p *project) goBuild(ctx context.Context, out string, extraArgs ...string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return nil, err
	}
	args := append([]string{"build"}, extraArgs...)
	args = append(args, "-o", out, "./cmd/app")
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = p.root
	return cmd.CombinedOutput()
}

// frameworkSourceRoot returns the Cogwheel checkout this CLI was built from, when
// the CLI was built from a local checkout and the source is still on disk. It lets
// `cogwheel new` point new projects at an unpublished framework.
func frameworkSourceRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok || !filepath.IsAbs(file) {
		return "" // built with -trimpath or from the module cache
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(file))) // internal/cli/project.go -> repo root
	if strings.Contains(filepath.Base(root), "@") {
		return "" // installed with `go install ...@version`: a read-only module cache copy
	}
	if isFrameworkCheckout(root) {
		return root
	}
	return ""
}

// frameworkVersion is the framework version this CLI was installed from (for
// example by `go install github.com/isurutmv/cogwheel/cmd/cogwheel@latest`), or ""
// when it can't be fetched by that version: local and modified builds.
func frameworkVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Path != frameworkModule {
		return ""
	}
	v := info.Main.Version
	if v == "" || v == "(devel)" || strings.Contains(v, "+") {
		return ""
	}
	return v
}

func isFrameworkCheckout(dir string) bool {
	mod, err := readModulePath(filepath.Join(dir, "go.mod"))
	return err == nil && mod == frameworkModule
}
