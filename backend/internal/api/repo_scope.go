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

// resolveRunRepo resolves an omitted or "." repository argument against the
// active run's registered workspace so default frontend requests work when the
// server was started against a repository path outside its current working
// directory. Explicit non-dot paths are preserved verbatim for validation.
func resolveRunRepo(run *runstate.Run, requested string) string {
	if requested != "" && requested != "." {
		return requested
	}
	if run != nil {
		if meta := run.GetRepositoryMetadata(); meta.Path != "" {
			return meta.Path
		}
		if roots := registeredRepoRoots(run); len(roots) > 0 {
			return roots[0]
		}
	}
	return "."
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
