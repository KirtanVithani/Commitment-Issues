package cmd

import "io/fs"

// embeddedFS holds the embedded frontend when compiled with go:embed.
// It is nil when running in development mode (frontend served from disk).
var embeddedFS fs.FS

// SetEmbeddedFS sets the embedded filesystem for the SPA. Called from main.go.
func SetEmbeddedFS(fsys fs.FS) {
	embeddedFS = fsys
}
