//go:build embedfrontend

// Package webui holds the embedded frontend SPA. It is only compiled when the
// `embedfrontend` build tag is set (i.e. `make build`), after
// scripts/copy-embed.mjs has copied frontend/dist into backend/internal/webui/dist.
//
// Without the tag the embeddedFS stays nil and the server falls back to serving
// ../frontend/dist from disk, which is the development mode.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedDir embed.FS

// FS returns the embedded frontend filesystem rooted at the dist directory.
// The dist directory is copied into backend/internal/webui/dist by
// scripts/copy-embed.mjs before the tagged build. fs.Sub strips the "dist"
// prefix that go:embed adds so assets are served from the root path.
func FS() fs.FS {
	sub, err := fs.Sub(embedDir, "dist")
	if err != nil {
		panic("webui: cannot extract embedded dist subtree: " + err.Error())
	}
	return sub
}
