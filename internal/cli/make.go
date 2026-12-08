package cli

import (
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/internal/naming"
	"github.com/isurutmv/cogwheel/internal/ormgen"
	"github.com/isurutmv/cogwheel/skeleton"
	"github.com/isurutmv/cogwheel/stubs"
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
	// imports the line needs; "MODULE" stands for the project's module path.
	imports []string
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
		imports := make([]string, len(spec.register.imports))
		for i, imp := range spec.register.imports {
			imports[i] = strings.ReplaceAll(imp, "MODULE", p.module)
		}
		ok, err := insertAboveMarker(p.path(filepath.FromSlash(spec.register.file)), spec.register.marker, line, imports...)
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
// indentation, and the imports it needs. It reports false when the file or
// marker is missing.
func insertAboveMarker(file, marker, line string, imports ...string) (bool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return false, nil //nolint:nilerr // a missing file means "not registered"
	}
	src := string(data)
	for _, l := range strings.Split(src, "\n") {
		if strings.TrimSpace(l) == strings.TrimSpace(line) {
			return true, nil // already registered (a comment mentioning it doesn't count)
		}
	}
	idx := strings.Index(src, marker)
	if idx < 0 {
		return false, nil
	}
	lineStart := strings.LastIndexByte(src[:idx], '\n') + 1
	indent := src[lineStart:idx]
	updated := addImports(src[:lineStart]+indent+line+"\n"+src[lineStart:], imports)
	out := []byte(updated)
	if formatted, err := format.Source(out); err == nil {
		out = formatted
	}
	return true, os.WriteFile(file, out, 0o644) //nolint:gosec // a file inside the developer's own project
}

// addImports adds import paths missing from a Go file's import block. Each goes
// next to the import it shares the longest path prefix with, so it lands in the
// right group (framework imports with framework imports, the app's with the
// app's).
func addImports(src string, paths []string) string {
	for _, p := range paths {
		if strings.Contains(src, `"`+p+`"`) {
			continue
		}
		src = addImport(src, p)
	}
	return src
}

func addImport(src, path string) string {
	line := "\t\"" + path + "\"\n"
	start := strings.Index(src, "import (\n")
	if start < 0 {
		if i := strings.Index(src, "import \""); i >= 0 {
			end := i + strings.IndexByte(src[i:], '\n')
			single := "\t" + strings.TrimPrefix(src[i:end], "import ") + "\n"
			return src[:i] + "import (\n" + single + line + ")" + src[end:]
		}
		if i := strings.Index(src, "\n"); i >= 0 { // after the package clause
			return src[:i+1] + "\nimport (\n" + line + ")\n" + src[i+1:]
		}
		return src
	}
	body := start + len("import (\n")
	end := body + strings.Index(src[body:], ")")
	insertAt, best := end, 0
	pos := body
	for _, l := range strings.SplitAfter(src[body:end], "\n") {
		if q := strings.Index(l, `"`); q >= 0 {
			existing := strings.Trim(strings.TrimSpace(l[q:]), `"`)
			if n := sharedSegments(existing, path); n > best {
				best, insertAt = n, pos+len(l)
			}
		}
		pos += len(l)
	}
	return src[:insertAt] + line + src[insertAt:]
}

// sharedSegments counts the leading path segments a and b have in common.
func sharedSegments(a, b string) int {
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	n := 0
	for n < len(as) && n < len(bs) && as[n] == bs[n] {
		n++
	}
	return n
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

type makeResourceCommand struct{}

func (*makeResourceCommand) Signature() string {
	return `make:resource
		{name : Resource name, e.g. PostResource}
		{--model= : The model it shows (default: the name without Resource)}
		{--force : Overwrite the file if it exists}`
}
func (*makeResourceCommand) Description() string {
	return "Create an API resource that shapes a model into JSON"
}
func (*makeResourceCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	model := studly(c.Option("model"))
	if model == "" {
		segs := strings.Split(strings.ReplaceAll(c.Argument("name"), `\`, "/"), "/")
		model = strings.TrimSuffix(studly(segs[len(segs)-1]), "Resource")
	}
	cols, rels, err := ormgen.Describe(p.path("app", "models"), model)
	if err != nil {
		return fmt.Errorf("%w (name the model with --model=)", err)
	}
	type field struct {
		Key, Go, Target string
		Many            bool
	}
	var fields, relations []field
	for _, col := range cols {
		if !col.Hidden {
			fields = append(fields, field{Key: col.Column, Go: col.Go})
		}
	}
	for _, r := range rels {
		relations = append(relations, field{Key: snake(r.Go), Go: r.Go, Target: r.Target, Many: r.Many})
	}
	return generate(c, genSpec{
		kind: "Resource", dir: "app/http/resources", suffix: "Resource", stub: "resource",
		extra: func(string) map[string]any {
			return map[string]any{"Model": model, "Var": naming.Camel(model), "Fields": fields, "Relations": relations}
		},
	})
}

type makeTestCommand struct{}

func (*makeTestCommand) Signature() string {
	return `make:test
		{name : Test name, e.g. PostTest}
		{--unit : A plain Go test that doesn't boot the application}
		{--force : Overwrite the file if it exists}`
}
func (*makeTestCommand) Description() string { return "Create a new test in tests/" }
func (*makeTestCommand) Handle(c *console.Context) error {
	stub := "test"
	if c.Flag("unit") {
		stub = "test.unit"
	}
	subject := func(name string) string {
		if s := strings.TrimSuffix(name, "Test"); s != "" {
			return s
		}
		return name
	}
	return generate(c, genSpec{
		kind: "Test", dir: "tests", stub: stub,
		extra:    func(name string) map[string]any { return map[string]any{"Subject": subject(name)} },
		fileName: func(name string) string { return snake(subject(name)) + "_test" },
	})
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
		register: &registration{file: "bootstrap/providers.go", marker: "// cogwheel:providers", line: "&providers.%s{},"},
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
		register: &registration{file: "bootstrap/commands.go", marker: "// cogwheel:commands", line: "&commands.%s{},"},
	})
}

type makePolicyCommand struct{}

func (*makePolicyCommand) Signature() string {
	return `make:policy
		{name : Policy name, e.g. PostPolicy}
		{--m|model= : The model it covers (default: the name without "Policy")}
		{--force : Overwrite the file if it exists}`
}
func (*makePolicyCommand) Description() string { return "Create a new authorization policy" }
func (*makePolicyCommand) Handle(c *console.Context) error {
	model := func(name string) string {
		if m := studly(c.Option("model")); m != "" {
			return m
		}
		if m := strings.TrimSuffix(name, "Policy"); m != "" {
			return m
		}
		return "User"
	}
	return generate(c, genSpec{
		kind: "Policy", dir: "app/policies", suffix: "Policy", stub: "policy",
		extra: func(name string) map[string]any {
			m := model(name)
			v := words(m)
			variable := strings.Join(v, "")
			if len(v) > 1 {
				variable = v[0]
				for _, w := range v[1:] {
					variable += studly(w)
				}
			}
			if variable == "user" || variable == "ctx" {
				variable = "model"
			}
			return map[string]any{"Model": m, "Var": variable}
		},
		register: &registration{
			file: "app/providers/auth_service_provider.go", marker: "// cogwheel:policies",
			lineFn: func(name, _ string) string {
				return fmt.Sprintf("authz.Policy[*models.%s](policies.%s{})", model(name), name)
			},
			imports: []string{"github.com/isurutmv/cogwheel/authz", "MODULE/app/models", "MODULE/app/policies"},
		},
	})
}

type makeAuthCommand struct{}

// authRegistrations are the lines make:auth adds to existing files.
var authRegistrations = []struct{ file, marker, line string }{
	{"routes/web.go", "// cogwheel:routes", "Auth(r)"},
	{"resources/views/layouts/app.html", "{{/* cogwheel:nav */}}", `{{template "partials/auth-nav" .}}`},
}

// writeAuthKit writes the make:auth files into a project, those include
// accepts (nil: all), keeping existing files unless force.
func writeAuthKit(root, module string, include func(rel string) bool, force bool) (created, skipped []string, err error) {
	kit := stubs.AuthKit()
	data := skeleton.Data{Module: module}
	err = fs.WalkDir(kit, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		out := skeleton.OutputPath(rel)
		if include != nil && !include(out) {
			return nil
		}
		target := filepath.Join(root, filepath.FromSlash(out))
		if _, err := os.Stat(target); err == nil && !force {
			skipped = append(skipped, out)
			return nil
		}
		content, err := fs.ReadFile(kit, rel)
		if err != nil {
			return err
		}
		if strings.HasSuffix(rel, ".tmpl") {
			if content, err = skeleton.Execute(rel, string(content), data); err != nil {
				return err
			}
		}
		if strings.HasSuffix(out, ".go") {
			if formatted, err := format.Source(content); err == nil {
				content = formatted
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // the developer's own project
			return err
		}
		if err := os.WriteFile(target, content, 0o644); err != nil { //nolint:gosec // a file inside the developer's own project
			return err
		}
		created = append(created, out)
		return nil
	})
	return created, skipped, err
}

func (*makeAuthCommand) Signature() string {
	return `make:auth
		{--force : Overwrite files that already exist}`
}
func (*makeAuthCommand) Description() string {
	return "Add login, registration, password reset and email verification pages"
}
func (*makeAuthCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	created, skipped, err := writeAuthKit(p.root, p.module, nil, c.Flag("force"))
	if err != nil {
		return err
	}
	for _, f := range created {
		c.Println("  %s %s", c.Green("created"), f)
	}
	for _, f := range skipped {
		c.Println("  %s %s (exists; --force overwrites it)", c.Yellow("skipped"), f)
	}
	for _, reg := range authRegistrations {
		ok, err := insertAboveMarker(p.path(filepath.FromSlash(reg.file)), reg.marker, reg.line)
		if err != nil {
			return err
		}
		if ok {
			c.Println("  %s %s", c.Green("updated"), reg.file)
		} else {
			c.Warn("Add %s to %s.", c.Bold(reg.line), reg.file)
		}
	}
	c.Println("")
	c.Info("Authentication scaffolding added. Run %s, then open %s.", c.Bold("cogwheel migrate"), c.Bold("/register"))
	c.Println("Verification and password reset links are written to the log until mail is set up.")
	c.Println("Tests: %s", c.Bold("go test ./tests"))
	return nil
}

type makeJobCommand struct{}

func (*makeJobCommand) Signature() string {
	return `make:job
		{name : Job name, e.g. SendWelcomeEmail}
		{--force : Overwrite the file if it exists}`
}
func (*makeJobCommand) Description() string { return "Create a new queued job" }
func (*makeJobCommand) Handle(c *console.Context) error {
	return generate(c, genSpec{
		kind: "Job", dir: "app/jobs", stub: "job",
		register: &registration{file: "app/jobs/jobs.go", marker: "// cogwheel:jobs", line: "&%s{},"},
	})
}

type makeEventCommand struct{}

func (*makeEventCommand) Signature() string {
	return `make:event
		{name : Event name, e.g. UserRegistered}
		{--force : Overwrite the file if it exists}`
}
func (*makeEventCommand) Description() string { return "Create a new event" }
func (*makeEventCommand) Handle(c *console.Context) error {
	return generate(c, genSpec{kind: "Event", dir: "app/events", stub: "event"})
}

type makeListenerCommand struct{}

func (*makeListenerCommand) Signature() string {
	return `make:listener
		{name : Listener name, e.g. SendWelcomeEmail}
		{--e|event= : The event it listens to, e.g. UserRegistered}
		{--queued : Run it on a queue worker}
		{--force : Overwrite the file if it exists}`
}
func (*makeListenerCommand) Description() string { return "Create a new event listener" }
func (*makeListenerCommand) Handle(c *console.Context) error {
	ev := studly(c.Option("event"))
	if ev == "" {
		return fmt.Errorf("name the event: --event=UserRegistered")
	}
	queued := c.Flag("queued")
	imports := []string{"github.com/isurutmv/cogwheel/event", "MODULE/app/listeners"}
	if queued {
		imports = append(imports, "MODULE/app/events") // named in the registration line
	}
	return generate(c, genSpec{
		kind: "Listener", dir: "app/listeners", stub: "listener",
		extra: func(string) map[string]any { return map[string]any{"Event": ev, "Queued": queued} },
		register: &registration{
			file: "app/providers/event_service_provider.go", marker: "// cogwheel:listeners",
			lineFn: func(name, _ string) string {
				if queued {
					return fmt.Sprintf("event.ListenQueued[events.%s](&listeners.%s{})", ev, name)
				}
				return fmt.Sprintf("event.Listen((&listeners.%s{}).Handle)", name)
			},
			imports: imports,
		},
	})
}

type makeNotificationCommand struct{}

func (*makeNotificationCommand) Signature() string {
	return `make:notification
		{name : Notification name, e.g. InvoicePaid}
		{--force : Overwrite the file if it exists}`
}
func (*makeNotificationCommand) Description() string { return "Create a new notification" }
func (*makeNotificationCommand) Handle(c *console.Context) error {
	return generate(c, genSpec{
		kind: "Notification", dir: "app/notifications", stub: "notification",
		register: &registration{file: "app/notifications/notifications.go", marker: "// cogwheel:notifications", line: "&%s{},"},
	})
}
