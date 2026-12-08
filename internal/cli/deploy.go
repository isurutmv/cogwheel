package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/skeleton"
	"github.com/isurutmv/cogwheel/stubs"
)

// writeDeployFile renders a deployment template into the project.
func writeDeployFile(c *console.Context, p *project, stub, rel string, data map[string]any) error {
	target := p.path(filepath.FromSlash(rel))
	if _, err := os.Stat(target); err == nil && !c.Flag("force") {
		c.Warn("%s exists; --force replaces it.", rel)
		return nil
	}
	src, err := stubs.Deploy(stub)
	if err != nil {
		return err
	}
	out, err := skeleton.Execute(stub, src, data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // the developer's own project
		return err
	}
	if err := os.WriteFile(target, out, 0o644); err != nil { //nolint:gosec // a file in the developer's own project
		return err
	}
	c.Println("  %s %s", c.Green("created"), rel)
	return nil
}

func deployData(p *project) map[string]any {
	name := filepath.Base(p.module)
	return map[string]any{
		"Name":    title(name),
		"Package": slug(name),
		"Module":  p.module,
	}
}

// slug makes a name for images, services and directories: lower case letters,
// digits and dashes.
func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	if out := strings.Trim(b.String(), "-"); out != "" {
		return out
	}
	return "app"
}

// goImageVersion is the Go version for build images: this toolchain's.
func goImageVersion() string {
	v := strings.TrimPrefix(runtime.Version(), "go")
	parts := strings.SplitN(v, ".", 3)
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return v
}

type makeDockerCommand struct{}

func (*makeDockerCommand) Signature() string {
	return `make:docker
		{--force : Replace existing files}`
}
func (*makeDockerCommand) Description() string {
	return "Create a Dockerfile that builds a small production image"
}
func (*makeDockerCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	data := deployData(p)
	data["GoVersion"] = goImageVersion()
	data["Assets"] = p.viteConfig() != ""
	data["Templ"] = p.hasTemplFiles()
	_, vendorErr := os.Stat(p.path("vendor", "modules.txt"))
	data["Vendor"] = vendorErr == nil
	if err := writeDeployFile(c, p, "Dockerfile", "Dockerfile", data); err != nil {
		return err
	}
	if err := writeDeployFile(c, p, "dockerignore", ".dockerignore", data); err != nil {
		return err
	}
	c.Println("")
	c.Info("Build it with %s.", c.Bold(fmt.Sprintf("docker build -t %s .", data["Package"])))
	return nil
}

type makeSystemdCommand struct{}

func (*makeSystemdCommand) Signature() string {
	return `make:systemd
		{--user=www-data : The user the services run as}
		{--dir= : Where the app lives on the server (default: /srv/<name>)}
		{--force : Replace existing files}`
}
func (*makeSystemdCommand) Description() string {
	return "Create systemd units for the server, queue workers and scheduler"
}
func (*makeSystemdCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	data := deployData(p)
	data["User"] = c.Option("user")
	dir := c.Option("dir")
	if dir == "" {
		dir = "/srv/" + data["Package"].(string)
	}
	data["Dir"] = strings.TrimRight(dir, "/")
	pkg := data["Package"].(string)
	for stub, file := range map[string]string{"app.service": pkg, "worker.service": pkg + "-worker", "scheduler.service": pkg + "-scheduler"} {
		if err := writeDeployFile(c, p, stub, "deploy/systemd/"+file+".service", data); err != nil {
			return err
		}
	}
	c.Println("")
	c.Info("Copy the binary from %s to %s/app on the server; see docs/deployment.md.", c.Bold("cogwheel build"), data["Dir"])
	return nil
}
