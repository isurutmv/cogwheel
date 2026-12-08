package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/console"
)

type buildCommand struct{}

func (*buildCommand) Signature() string {
	return `build
		{--o|output= : Output file (default: bin/<module name>)}
		{--os= : Target operating system, e.g. linux (GOOS)}
		{--arch= : Target architecture, e.g. arm64 (GOARCH)}
		{--no-assets : Skip npm run build for Vite projects}
		{--tags=* : Build tags}`
}

func (*buildCommand) Description() string {
	return "Build a production binary (static, stripped, assets embedded)"
}

func (*buildCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	out := c.Option("output")
	if out == "" {
		name := filepath.Base(p.module)
		goos := c.Option("os")
		if goos == "" {
			goos = runtime.GOOS
		}
		if goos == "windows" {
			name += ".exe"
		}
		out = filepath.Join("bin", name)
	}
	if !filepath.IsAbs(out) {
		out = p.path(out)
	}

	if _, err := p.generateTempl(c.Context()); err != nil {
		return err
	}
	if _, err := p.generateModels(); err != nil {
		return fmt.Errorf("generating ORM code: %w", err)
	}
	if !c.Flag("no-assets") && p.viteConfig() != "" {
		c.Info("Building frontend assets (npm run build).")
		if err := p.buildAssets(c.Context(), c.Writer()); err != nil {
			return err
		}
	}

	args := []string{"build", "-trimpath", "-ldflags=-s -w"}
	if tags := c.Options("tags"); len(tags) > 0 {
		args = append(args, "-tags="+strings.Join(tags, ","))
	}
	args = append(args, "-o", out, "./cmd/app")

	cmd := exec.CommandContext(c.Context(), "go", args...)
	cmd.Dir = p.root
	cmd.Env = os.Environ()
	if os.Getenv("CGO_ENABLED") == "" {
		cmd.Env = append(cmd.Env, "CGO_ENABLED=0") // static binary
	}
	target := "host platform"
	if goos := c.Option("os"); goos != "" {
		cmd.Env = append(cmd.Env, "GOOS="+goos)
		target = goos
	}
	if arch := c.Option("arch"); arch != "" {
		cmd.Env = append(cmd.Env, "GOARCH="+arch)
		target += "/" + arch
	}

	c.Info("Building %s for %s...", c.Bold(filepath.Base(p.module)), target)
	start := time.Now()
	output, err := cmd.CombinedOutput()
	if err != nil {
		c.Println("%s", strings.TrimRight(string(output), "\n"))
		return fmt.Errorf("build failed")
	}
	st, err := os.Stat(out)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(mustGetwd(), out)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = out
	}
	c.Success("Built %s (%.1f MB) in %s.", c.Bold(rel), float64(st.Size())/(1<<20), time.Since(start).Round(10*time.Millisecond))
	c.Println("")
	c.Println("  %s", c.Dim("Run it with:"))
	c.Println("    %s serve", quoteIfNeeded(rel))
	c.Println("")
	return nil
}
