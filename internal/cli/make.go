package cli

import (
	"fmt"
	"go/format"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/isurutmv/torque/console"
	"github.com/isurutmv/torque/skeleton"
	"github.com/isurutmv/torque/stubs"
)

// genSpec describes one kind of generated file.
type genSpec struct {
	kind     string // human name, e.g. "Controller"
	dir      string // slash-separated directory relative to the project root
	suffix   string // appended to the name when missing, e.g. "Controller"
	nested   bool   // whether "Admin/Post" subdirectories are allowed
	stub     string
	extra    func(name string) map[string]any
	register *registration
	fileName func(name string) string // file name without .go (default: snake_case name)
}

type registration struct {
	file   string                             // relative path of the file holding the list
	marker string                             // comment the new line is inserted above
	line   string                             // fmt pattern; %s is the type name
	lineFn func(name, fileBase string) string // overrides line
}

// generate renders a stub for the name given on the command line.
func generate(c *console.Context, spec genSpec) error {
	_, err := generateNamed(c, spec, c.Argument("name"))
	return err
}

// generateNamed renders a stub for name and returns the type name it used.
func generateNamed(c *console.Context, spec genSpec, rawName string) (string, error) {
	p, err := findProject(mustGetwd())
	if err != nil {
		return "", err
	}
	raw := strings.Trim(strings.ReplaceAll(rawName, `\`, "/"), "/")
	segs := strings.Split(raw, "/")
	base := segs[len(segs)-1]
	subdirs := segs[:len(segs)-1]
	if len(subdirs) > 0 && !spec.nested {
		return "", fmt.Errorf("%ss can't be nested in subdirectories; use a plain name like %q", strings.ToLower(spec.kind), base)
	}

	name := studly(base)
	if name == "" || !isIdent(name) {
		return "", fmt.Errorf("%q is not a valid name", rawName)
	}
	if spec.suffix != "" && !strings.HasSuffix(name, spec.suffix) {
		name += spec.suffix
	}

	dirParts := []string{spec.dir}
	for _, d := range subdirs {
		dirParts = append(dirParts, snake(d))
	}
	relDir := path.Join(dirParts...)
	pkg := packageName(path.Base(relDir))
	fileBase := snake(name)
	if spec.fileName != nil {
		fileBase = spec.fileName(name)
	}
	relFile := path.Join(relDir, fileBase+".go")
	target := p.path(filepath.FromSlash(relFile))

	if _, err := os.Stat(target); err == nil && !c.Flag("force") {
		return "", fmt.Errorf("%s [%s] already exists (use --force to overwrite)", spec.kind, relFile)
	}

	data := map[string]any{
		"Package": pkg,
		"Name":    name,
		"Ref":     pkg + "." + name,
		"Module":  p.module,
	}
	if spec.extra != nil {
		for k, v := range spec.extra(name) {
			data[k] = v
		}
	}

	src, err := stubs.Get(spec.stub)
	if err != nil {
		return "", err
	}
	out, err := skeleton.Execute(spec.stub, src, data)
	if err != nil {
		return "", err
	}
	if formatted, err := format.Source(out); err == nil {
		out = formatted
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(target, out, 0o644); err != nil {
		return "", err
	}
	c.Info("%s %s created successfully.", spec.kind, c.Bold("["+relFile+"]"))

	if spec.register != nil {
		line := fmt.Sprintf(spec.register.line, name)
		if spec.register.lineFn != nil {
			line = spec.register.lineFn(name, fileBase)
		}
		ok, err := insertAboveMarker(p.path(filepath.FromSlash(spec.register.file)), spec.register.marker, line)
		if err != nil {
			return "", err
		}
		if ok {
			c.Info("Registered in %s.", c.Bold("["+spec.register.file+"]"))
		} else {
			c.Warn("Add %s to %s to register it.", c.Bold(line), spec.register.file)
		}
	}
	return name, nil
}

// insertAboveMarker adds line just above the marker comment, with the marker's
// indentation. It reports false when the file or marker is missing.
func insertAboveMarker(file, marker, line string) (bool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return false, nil //nolint:nilerr // a missing file means "not registered"
	}
	src := string(data)
	if strings.Contains(src, line) {
		return true, nil // already registered
	}
	idx := strings.Index(src, marker)
	if idx < 0 {
		return false, nil
	}
	lineStart := strings.LastIndexByte(src[:idx], '\n') + 1
	indent := src[lineStart:idx]
	updated := src[:lineStart] + indent + line + "\n" + src[lineStart:]
	out := []byte(updated)
	if formatted, err := format.Source(out); err == nil {
		out = formatted
	}
	return true, os.WriteFile(file, out, 0o644) //nolint:gosec // a file inside the developer's own project
}

func isIdent(s string) bool {
	for i, r := range s {
		letter := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return s != ""
}

// resourceNames derives the route path and parameter from a controller name:
// BlogPostController -> "blog-posts", "blog_post".
func resourceNames(controller string) (resource, param string) {
	w := words(strings.TrimSuffix(controller, "Controller"))
	if len(w) == 0 {
		return "items", "item"
	}
	param = strings.Join(w, "_")
	w[len(w)-1] = plural(w[len(w)-1])
	return strings.Join(w, "-"), param
}

// ---- Commands -----------------------------------------------------------------

type makeControllerCommand struct{}

func (*makeControllerCommand) Signature() string {
	return `make:controller
		{name : Controller name, e.g. PostController or Admin/UserController}
		{--r|resource : Generate all seven resource actions}
		{--api : Generate API resource actions (no create/edit forms)}
		{--force : Overwrite the file if it exists}`
}
func (*makeControllerCommand) Description() string { return "Create a new controller" }
func (*makeControllerCommand) Handle(c *console.Context) error {
	stub := "controller"
	switch {
	case c.Flag("api"):
		stub = "controller.api"
	case c.Flag("resource"):
		stub = "controller.resource"
	}
	return generate(c, genSpec{
		kind: "Controller", dir: "app/http/controllers", suffix: "Controller", nested: true, stub: stub,
		extra: func(name string) map[string]any {
			res, param := resourceNames(name)
			return map[string]any{"Resource": res, "Param": param}
		},
	})
}

type makeMiddlewareCommand struct{}

func (*makeMiddlewareCommand) Signature() string {
	return `make:middleware
		{name : Middleware name, e.g. EnsureTokenIsValid}
		{--force : Overwrite the file if it exists}`
}
func (*makeMiddlewareCommand) Description() string { return "Create a new middleware" }
func (*makeMiddlewareCommand) Handle(c *console.Context) error {
	return generate(c, genSpec{kind: "Middleware", dir: "app/http/middleware", nested: true, stub: "middleware"})
}

type makeRequestCommand struct{}

func (*makeRequestCommand) Signature() string {
	return `make:request
		{name : Request name, e.g. StorePostRequest}
		{--force : Overwrite the file if it exists}`
}
func (*makeRequestCommand) Description() string { return "Create a new request input struct" }
func (*makeRequestCommand) Handle(c *console.Context) error {
	return generate(c, genSpec{kind: "Request", dir: "app/http/requests", suffix: "Request", nested: true, stub: "request"})
}

type makeProviderCommand struct{}

func (*makeProviderCommand) Signature() string {
	return `make:provider
		{name : Provider name, e.g. BillingServiceProvider}
		{--force : Overwrite the file if it exists}`
}
func (*makeProviderCommand) Description() string { return "Create a new service provider" }
func (*makeProviderCommand) Handle(c *console.Context) error {
	return generate(c, genSpec{
		kind: "Provider", dir: "app/providers", suffix: "Provider", stub: "provider",
		register: &registration{file: "bootstrap/providers.go", marker: "// torque:providers", line: "&providers.%s{},"},
	})
}

type makeCommandCommand struct{}

func (*makeCommandCommand) Signature() string {
	return `make:command
		{name : Command type name, e.g. SendReports}
		{--command= : The command's terminal name (default: app:<kebab-name>)}
		{--force : Overwrite the file if it exists}`
}
func (*makeCommandCommand) Description() string { return "Create a new console command" }
func (*makeCommandCommand) Handle(c *console.Context) error {
	return generate(c, genSpec{
		kind: "Command", dir: "app/console/commands", stub: "command",
		extra: func(name string) map[string]any {
			cmd := c.Option("command")
			if cmd == "" {
				cmd = "app:" + kebab(name)
			}
			return map[string]any{"Command": cmd}
		},
		register: &registration{file: "bootstrap/commands.go", marker: "// torque:commands", line: "&commands.%s{},"},
	})
}
