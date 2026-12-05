// Package blog embeds the files the application ships with (public
// assets and views), so a production build is a single binary.
package blog

import (
	"embed"
	"io/fs"
	"os"
)

//go:embed public resources/views
var embedded embed.FS

// Public returns the public/ directory.
func Public() fs.FS { return dir("public") }

// Views returns the resources/views/ directory.
func Views() fs.FS { return dir("resources/views") }

// dir reads from disk in local development, so edits show up without rebuilding,
// and from the copy embedded in the binary everywhere else.
func dir(name string) fs.FS {
	if os.Getenv("APP_ENV") == "local" {
		if st, err := os.Stat(name); err == nil && st.IsDir() {
			return os.DirFS(name)
		}
	}
	sub, err := fs.Sub(embedded, name)
	if err != nil {
		panic(err) // the embed directive guarantees the directory exists
	}
	return sub
}
