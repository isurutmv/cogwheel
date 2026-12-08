package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/skeleton"
)

// manifest is a package's cogwheel.json: how to install it into a project.
//
//	{
//	  "providers": ["ServiceProvider"],                      // types in the root package, or "sub/pkg.Type"
//	  "publish": {"stubs/config.go.tmpl": "config/stripe.go"}, // files copied into the project
//	  "migrations": ["stubs/create_charges_table.go.tmpl"],   // published to database/migrations and registered
//	  "env": {"STRIPE_KEY": "", "STRIPE_WEBHOOK_SECRET": ""}, // added to .env.example and .env
//	  "notes": "Set STRIPE_KEY, then run cogwheel migrate."
//	}
type manifest struct {
	Providers  []string          `json:"providers"`
	Publish    map[string]string `json:"publish"`
	Migrations []string          `json:"migrations"`
	Env        map[string]string `json:"env"`
	Notes      string            `json:"notes"`
}

type installCommand struct{}

func (*installCommand) Signature() string {
	return `install
		{package : Module path (github.com/acme/cogwheel-stripe, @version optional) or a local directory}
		{--force : Replace files the package publishes if they exist}`
}
func (*installCommand) Description() string {
	return "Add a Cogwheel package to the project and register its service provider"
}

func (*installCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	arg := c.Argument("package")
	mod, dir, err := fetchPackage(c, p, arg)
	if err != nil {
		return err
	}
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	if len(m.Providers) == 0 {
		if m.Providers, err = findProviders(dir); err != nil {
			return err
		}
	}
	if len(m.Providers) == 0 {
		c.Warn("%s has no service provider to register (no cogwheel.json and no exported ...ServiceProvider type).", mod)
	}
	for _, prov := range m.Providers {
		line, importPath, alias, err := providerRegistration(mod, dir, prov)
		if err != nil {
			return err
		}
		ok, err := registerProvider(p.path("bootstrap", "providers.go"), line, importPath, alias)
		if err != nil {
			return err
		}
		if ok {
			c.Println("  %s %s in bootstrap/providers.go", c.Green("registered"), line)
		} else {
			c.Warn("Add %s to bootstrap/providers.go.", c.Bold(line))
		}
	}
	data := map[string]any{"Module": p.module, "Package": packageName(filepath.Base(p.module)), "Name": title(filepath.Base(p.module))}
	keys := make([]string, 0, len(m.Publish))
	for k := range m.Publish {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, src := range keys {
		if err := publishFile(c, p, dir, src, m.Publish[src], data); err != nil {
			return err
		}
	}
	for i, src := range m.Migrations {
		if err := publishMigration(c, p, dir, src, i, data); err != nil {
			return err
		}
	}
	if len(m.Env) > 0 {
		for _, f := range []string{".env.example", ".env"} {
			if added := appendEnv(p.path(f), m.Env, mod); len(added) > 0 {
				c.Println("  %s %s to %s", c.Green("added"), strings.Join(added, ", "), f)
			}
		}
	}
	if err := run(p.root, "go", "mod", "tidy"); err != nil {
		return err
	}
	c.Println("")
	c.Success("%s installed.", mod)
	if m.Notes != "" {
		c.Println("")
		c.Println("  %s", m.Notes)
	}
	return nil
}

// fetchPackage adds the module to go.mod and returns its path and directory.
// A local directory is wired in with a replace directive, for developing a
// package next to an app.
func fetchPackage(c *console.Context, p *project, arg string) (mod, dir string, err error) {
	if strings.HasPrefix(arg, ".") || strings.HasPrefix(arg, "/") || filepath.IsAbs(arg) {
		dir, err = filepath.Abs(arg)
		if err != nil {
			return "", "", err
		}
		mod = modulePathOf(filepath.Join(dir, "go.mod"))
		if mod == "" {
			return "", "", fmt.Errorf("%s has no go.mod", dir)
		}
		if err := run(p.root, "go", "mod", "edit", "-require="+mod+"@v0.0.0", "-replace="+mod+"="+dir); err != nil {
			return "", "", err
		}
		c.Println("  %s %s (local, %s)", c.Green("using"), mod, dir)
		return mod, dir, nil
	}
	mod, _, _ = strings.Cut(arg, "@")
	target := arg
	if !strings.Contains(arg, "@") {
		target += "@latest"
	}
	c.Info("Fetching %s.", target)
	if err := run(p.root, "go", "get", target); err != nil {
		return "", "", err
	}
	list := exec.Command("go", "list", "-m", "-json", mod) //nolint:noctx // a short query
	list.Dir = p.root
	out, err := list.Output()
	if err != nil {
		return "", "", fmt.Errorf("locating %s: %w", mod, err)
	}
	var info struct{ Path, Dir string }
	if err := json.Unmarshal(out, &info); err != nil {
		return "", "", fmt.Errorf("locating %s: %w", mod, err)
	}
	if info.Dir == "" {
		return "", "", fmt.Errorf("locating %s: the module has no directory", mod)
	}
	return info.Path, info.Dir, nil
}

func modulePathOf(goMod string) string {
	b, err := os.ReadFile(goMod)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(l), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`)
		}
	}
	return ""
}

func readManifest(dir string) (*manifest, error) {
	m := &manifest{}
	b, err := os.ReadFile(filepath.Join(dir, "cogwheel.json"))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, m); err != nil {
		return nil, fmt.Errorf("cogwheel.json: %w", err)
	}
	return m, nil
}

// findProviders lists exported types named ...ServiceProvider in the package
// at dir that have a Register method.
func findProviders(dir string) ([]string, error) {
	_, decls, err := parsePackageDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for name, hasRegister := range decls {
		if strings.HasSuffix(name, "ServiceProvider") && hasRegister {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// parsePackageDir returns a package's name and its exported types, with
// whether each has a Register method.
func parsePackageDir(dir string) (string, map[string]bool, error) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, err
	}
	name := ""
	types := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			return "", nil, err
		}
		name = f.Name.Name
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				for _, s := range d.Specs {
					if ts, ok := s.(*ast.TypeSpec); ok && ts.Name.IsExported() {
						if _, seen := types[ts.Name.Name]; !seen {
							types[ts.Name.Name] = false
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil || d.Name.Name != "Register" || len(d.Recv.List) == 0 {
					continue
				}
				t := d.Recv.List[0].Type
				if star, ok := t.(*ast.StarExpr); ok {
					t = star.X
				}
				if id, ok := t.(*ast.Ident); ok {
					types[id.Name] = true
				}
			}
		}
	}
	if name == "" {
		return "", nil, fmt.Errorf("no Go package in %s", dir)
	}
	return name, types, nil
}

// providerRegistration works out the line and import for a provider named in
// a manifest: "Type" (root package) or "sub/pkg.Type".
func providerRegistration(mod, dir, prov string) (line, importPath, alias string, err error) {
	sub, typ := "", prov
	if i := strings.LastIndex(prov, "."); i >= 0 {
		sub, typ = prov[:i], prov[i+1:]
	}
	importPath = mod
	pkgDir := dir
	if sub != "" {
		importPath = path.Join(mod, sub)
		pkgDir = filepath.Join(dir, filepath.FromSlash(sub))
	}
	pkgName, _, err := parsePackageDir(pkgDir)
	if err != nil {
		return "", "", "", err
	}
	alias = pkgName
	switch alias {
	case "providers", "foundation", "bootstrap":
		alias = strings.ReplaceAll(path.Base(mod), "-", "") + "pkg"
	}
	return "&" + alias + "." + typ + "{},", importPath, alias, nil
}

// registerProvider adds a provider above the cogwheel:providers marker, with its
// import in a group of its own.
func registerProvider(file, line, importPath, alias string) (bool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return false, nil //nolint:nilerr // no providers file: tell the user instead
	}
	src := string(data)
	if strings.Contains(src, line) {
		return true, nil
	}
	const marker = "// cogwheel:providers"
	idx := strings.Index(src, marker)
	if idx < 0 {
		return false, nil
	}
	lineStart := strings.LastIndexByte(src[:idx], '\n') + 1
	indent := src[lineStart:idx]
	src = src[:lineStart] + indent + line + "\n" + src[lineStart:]
	if !strings.Contains(src, `"`+importPath+`"`) {
		spec := "\t\"" + importPath + "\"\n"
		if alias != path.Base(importPath) {
			spec = "\t" + alias + " \"" + importPath + "\"\n"
		}
		if i := strings.Index(src, "import (\n"); i >= 0 {
			body := i + len("import (\n")
			end := body + strings.Index(src[body:], ")")
			src = src[:end] + "\n" + spec + src[end:] // a group of its own, after the others
		}
	}
	out := []byte(src)
	if formatted, err := format.Source(out); err == nil {
		out = formatted
	}
	return true, os.WriteFile(file, out, 0o644) //nolint:gosec // a file inside the developer's own project
}

func publishFile(c *console.Context, p *project, pkgDir, src, dst string, data map[string]any) error {
	raw, err := os.ReadFile(filepath.Join(pkgDir, filepath.FromSlash(src)))
	if err != nil {
		return fmt.Errorf("publishing %s: %w", src, err)
	}
	target := p.path(filepath.FromSlash(dst))
	if _, err := os.Stat(target); err == nil && !c.Flag("force") {
		c.Println("  %s %s (exists; --force replaces it)", c.Yellow("skipped"), dst)
		return nil
	}
	if strings.HasSuffix(src, ".tmpl") {
		if raw, err = skeleton.Execute(src, string(raw), data); err != nil {
			return err
		}
	}
	if strings.HasSuffix(dst, ".go") {
		if formatted, err := format.Source(raw); err == nil {
			raw = formatted
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // the developer's own project
		return err
	}
	if err := os.WriteFile(target, raw, 0o644); err != nil { //nolint:gosec // a file inside the developer's own project
		return err
	}
	c.Println("  %s %s", c.Green("published"), dst)
	return nil
}

// publishMigration copies a migration stub into database/migrations with a
// timestamp, and registers it. The stub's type is the Go type it declares.
func publishMigration(c *console.Context, p *project, pkgDir, src string, i int, data map[string]any) error {
	raw, err := os.ReadFile(filepath.Join(pkgDir, filepath.FromSlash(src)))
	if err != nil {
		return fmt.Errorf("publishing %s: %w", src, err)
	}
	base := strings.TrimSuffix(strings.TrimSuffix(path.Base(src), ".tmpl"), ".go")
	dir := p.path("database", "migrations")
	if matches, _ := filepath.Glob(filepath.Join(dir, "*_"+base+".go")); len(matches) > 0 {
		c.Println("  %s database/migrations/%s (published before)", c.Yellow("skipped"), filepath.Base(matches[0]))
		return nil
	}
	stamp := time.Now().Add(time.Duration(i) * time.Second).Format("2006_01_02_150405")
	name := stamp + "_" + base
	if strings.HasSuffix(src, ".tmpl") {
		if raw, err = skeleton.Execute(src, string(raw), data); err != nil {
			return err
		}
	}
	typ := ""
	if f, err := parser.ParseFile(token.NewFileSet(), "", raw, parser.SkipObjectResolution); err == nil {
		for _, d := range f.Decls {
			if gd, ok := d.(*ast.GenDecl); ok {
				for _, s := range gd.Specs {
					if ts, ok := s.(*ast.TypeSpec); ok && typ == "" {
						typ = ts.Name.Name
					}
				}
			}
		}
	}
	if typ == "" {
		return fmt.Errorf("%s declares no migration type", src)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".go"), raw, 0o644); err != nil { //nolint:gosec // the developer's own project
		return err
	}
	line := fmt.Sprintf("{Name: %q, Migration: %s{}},", name, typ)
	if _, err := insertAboveMarker(filepath.Join(dir, "migrations.go"), "// cogwheel:migrations", line); err != nil {
		return err
	}
	c.Println("  %s database/migrations/%s.go", c.Green("published"), name)
	return nil
}

// appendEnv adds the keys a file lacks, under a comment naming the package.
func appendEnv(file string, env map[string]string, mod string) []string {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			have[k] = true
		}
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		if !have[k] {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	var add strings.Builder
	if !bytes.HasSuffix(b, []byte("\n")) {
		add.WriteString("\n")
	}
	add.WriteString("\n# " + mod + "\n")
	for _, k := range keys {
		add.WriteString(k + "=" + env[k] + "\n")
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(add.String()); err != nil {
		return nil
	}
	return keys
}

type uninstallCommand struct{}

func (*uninstallCommand) Signature() string {
	return `uninstall
		{package : The module path of an installed package}`
}
func (*uninstallCommand) Description() string {
	return "Unregister a package's service providers and remove it from go.mod"
}

func (*uninstallCommand) Handle(c *console.Context) error {
	p, err := findProject(mustGetwd())
	if err != nil {
		return err
	}
	mod := strings.Split(c.Argument("package"), "@")[0]
	file := p.path("bootstrap", "providers.go")
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	f, err := parser.ParseFile(token.NewFileSet(), file, b, parser.ImportsOnly)
	if err != nil {
		return err
	}
	var aliases []string
	for _, imp := range f.Imports {
		ip := strings.Trim(imp.Path.Value, `"`)
		if ip != mod && !strings.HasPrefix(ip, mod+"/") {
			continue
		}
		alias := path.Base(ip)
		if imp.Name != nil {
			alias = imp.Name.Name
		} else if pkgName, _, err := parsePackageDir(packageDirOf(p, ip)); err == nil {
			alias = pkgName
		}
		aliases = append(aliases, alias)
	}
	var kept []string
	removed := 0
	for _, l := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(l)
		drop := false
		for _, a := range aliases {
			if strings.HasPrefix(t, "&"+a+".") || strings.HasPrefix(t, a+".") {
				drop = true
			}
		}
		if strings.HasSuffix(t, `"`+mod+`"`) || (strings.Contains(t, `"`+mod+"/") && strings.HasSuffix(t, `"`)) {
			drop = true
		}
		if drop {
			removed++
			continue
		}
		kept = append(kept, l)
	}
	out := []byte(strings.Join(kept, "\n"))
	if formatted, err := format.Source(out); err == nil {
		out = formatted
	}
	if err := os.WriteFile(file, out, 0o644); err != nil { //nolint:gosec // the developer's own project
		return err
	}
	if err := run(p.root, "go", "mod", "edit", "-droprequire="+mod, "-dropreplace="+mod); err != nil {
		return err
	}
	if err := run(p.root, "go", "mod", "tidy"); err != nil {
		return err
	}
	if removed == 0 {
		c.Warn("No registration of %s was found in bootstrap/providers.go.", mod)
	}
	c.Success("%s removed. Files it published (config, migrations) are yours; delete them if you no longer need them.", mod)
	return nil
}

func packageDirOf(p *project, importPath string) string {
	cmd := exec.Command("go", "list", "-f", "{{.Dir}}", importPath) //nolint:noctx // a short query
	cmd.Dir = p.root
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
