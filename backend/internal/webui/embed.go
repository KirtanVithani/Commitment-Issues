//go:build embedfrontend

// Package webui holds the embedded frontend SPA.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedDir embed.FS

// FS returns the embedded frontend filesystem rooted at the dist directory.
func FS() fs.FS {
	sub, err := fs.Sub(embedDir, "dist")
	if err != nil {
		panic("webui: cannot extract embedded dist subtree: " + err.Error())
	}
	return sub
}
