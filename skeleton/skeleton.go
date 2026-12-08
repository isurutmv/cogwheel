// Package skeleton holds the project template used by `cogwheel new`.
//
// Files under files/ are copied into the new project. Names ending in ".tmpl" are
// rendered with text/template using [[ ]] delimiters (so Go and html/template syntax
// passes through untouched) and lose the suffix. Path segments starting with "dot."
// become dotfiles (dot.gitignore -> .gitignore); they are stored that way so they
// don't affect this repository's own git and Go tooling.
package skeleton

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/isurutmv/cogwheel/internal/naming"
)

//go:embed files
var files embed.FS

//go:embed all:stacks
var stacks embed.FS

// Stacks are the starter kits cogwheel new offers: the base skeleton plus an
// overlay of files.
var Stacks = []string{"web", "htmx", "react", "vue", "api"}

// Data is available to templates.
type Data struct {
	Name            string // display name, e.g. "My Blog"
	Module          string // Go module path, e.g. "github.com/you/my-blog"
	Package         string // root package identifier, e.g. "my_blog"
	GoVersion       string // e.g. "1.25"
	CogwheelVersion string
	Database        string // default connection: "sqlite", "postgres" or "mysql"
	Stack           string // starter kit: "web" (default), "htmx", "react", "vue" or "api"
}

// DriverImport returns the database/sql driver package for the database.
func (d Data) DriverImport() string {
	switch d.Database {
	case "postgres":
		return "github.com/jackc/pgx/v5/stdlib"
	case "mysql":
		return "github.com/go-sql-driver/mysql"
	}
	return "modernc.org/sqlite"
}

// Render writes the skeleton into dir and returns the relative paths it created.
func Render(dir string, data Data) ([]string, error) {
	return renderFS(files, "files", dir, data)
}

// RenderStack writes the overlay of files for a starter kit (stacks/<name>,
// if it has one) over a rendered skeleton.
func RenderStack(dir, name string, data Data) ([]string, error) {
	root := "stacks/" + name
	if _, err := fs.Stat(stacks, root); errors.Is(err, fs.ErrNotExist) {
		return nil, nil // a stack with nothing of its own (web)
	} else if err != nil {
		return nil, err
	}
	return renderFS(stacks, root, dir, data)
}

// RenderFS renders any template tree with the same rules (used for stubs and tests).
func renderFS(fsys fs.FS, root, dir string, data Data) ([]string, error) {
	var created []string
	err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
		if rel == "" {
			return nil
		}
		target := filepath.Join(dir, filepath.FromSlash(OutputPath(rel)))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		content, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(p, ".tmpl") {
			if content, err = Execute(path.Base(p), string(content), data); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if path.Base(rel) == "dot.env.example.tmpl" {
			mode = 0o600
		}
		if err := os.WriteFile(target, content, mode); err != nil {
			return err
		}
		created = append(created, OutputPath(rel))
		return nil
	})
	return created, err
}

// OutputPath maps a template path to the file it produces.
func OutputPath(rel string) string {
	parts := strings.Split(strings.TrimSuffix(rel, ".tmpl"), "/")
	for i, part := range parts {
		if rest, ok := strings.CutPrefix(part, "dot."); ok {
			parts[i] = "." + rest
		}
	}
	return strings.Join(parts, "/")
}

// funcs are available in templates.
var funcs = template.FuncMap{
	"plural": naming.Plural,
	"snake":  naming.Snake,
	// tableVar is the variable `cogwheel generate` declares for a model's table.
	"tableVar": func(model string) string {
		if p := naming.Plural(model); p != model {
			return p
		}
		return model + "Records"
	},
}

// Execute renders a template with [[ ]] delimiters.
func Execute(name, src string, data any) ([]byte, error) {
	t, err := template.New(name).Delims("[[", "]]").Option("missingkey=error").Funcs(funcs).Parse(src)
	if err != nil {
		return nil, fmt.Errorf("skeleton: parsing %s: %w", name, err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("skeleton: rendering %s: %w", name, err)
	}
	return buf.Bytes(), nil
}
