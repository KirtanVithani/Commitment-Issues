package api

import (
	"fmt"
	"net/http"

	"CommitIssues/internal/runstate"
	"CommitIssues/internal/safeguard"
)

// registeredRepoRoots returns the distinct repository paths bound to this run
// (metadata root plus any analyzed file repositories). When empty, handlers run
// against arbitrary valid repositories (preserving standalone unit tests); when
// non-empty, API routes must stay within these registered repositories.
func registeredRepoRoots(run *runstate.Run) []string {
	if run == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var roots []string
	add := func(p string) {
		if p == "" {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		roots = append(roots, p)
	}
	if meta := run.GetRepositoryMetadata(); meta.Path != "" {
		add(meta.Path)
	}
	for _, a := range run.AllAnalyses() {
		add(a.Repository)
	}
	return roots
}

// ensureRepoAllowed rejects requests targeting an arbitrary local filesystem
// directory when the run already scopes to one or more registered repositories.
func ensureRepoAllowed(w http.ResponseWriter, run *runstate.Run, targetRepo string) bool {
	allowed := registeredRepoRoots(run)
	if len(allowed) == 0 {
		return true
	}
	for _, root := range allowed {
		if safeguard.VerifyRepositoryIdentity(root, targetRepo) == nil {
			return true
		}
	}
	writeError(w, http.StatusForbidden, "REPOSITORY_NOT_ALLOWED",
		fmt.Sprintf("repository %q is outside the active server workspace", targetRepo))
	return false
}
