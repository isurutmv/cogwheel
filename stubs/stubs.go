// Package stubs holds the templates used by `torque make:*`. They are rendered
// with text/template using [[ ]] delimiters and then gofmt-ed.
package stubs

import (
	"embed"
	"io/fs"
)

//go:embed *.tmpl
var files embed.FS

// Get returns the stub with the given name, e.g. "controller.resource".
func Get(name string) (string, error) {
	b, err := fs.ReadFile(files, name+".go.tmpl")
	return string(b), err
}
