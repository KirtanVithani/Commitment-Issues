//go:build embedfrontend

package cmd

import (
	"CommitIssues/internal/api"
	"CommitIssues/internal/webui"
)

func init() { api.SetStaticFS(webui.FS()) }
