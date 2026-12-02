//go:build embedfrontend

package cmd

import (
	"CommitIssues/internal/api"
	"CommitIssues/internal/webui"
)

func init() {
	fsys := webui.FS()
	api.SetStaticFS(fsys)
	embeddedFS = fsys
}
