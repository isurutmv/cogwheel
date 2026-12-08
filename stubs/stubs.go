// Package stubs holds the templates used by `cogwheel make:*`. They are rendered
// with text/template using [[ ]] delimiters and then gofmt-ed.
package stubs

import (
	"embed"
	"io/fs"
)

//go:embed *.tmpl
var files embed.FS

//go:embed all:auth
var authFiles embed.FS

// Get returns the stub with the given name, e.g. "controller.resource".
func Get(name string) (string, error) {
	b, err := fs.ReadFile(files, name+".go.tmpl")
	return string(b), err
}

// AuthKit returns the files `cogwheel make:auth` adds to a project, laid out as in
// the project. Names ending in .tmpl are templates.
func AuthKit() fs.FS {
	sub, err := fs.Sub(authFiles, "auth")
	if err != nil {
		panic(err)
	}
	return sub
}

//go:embed deploy
var deployFiles embed.FS

// Deploy returns a deployment template: Dockerfile, dockerignore, app.service,
// worker.service or scheduler.service.
func Deploy(name string) (string, error) {
	b, err := fs.ReadFile(deployFiles, "deploy/"+name+".tmpl")
	return string(b), err
}
