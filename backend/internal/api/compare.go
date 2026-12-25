package api

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"CommitIssues/internal/compare"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/runstate"
)

type compareRequest struct {
	RepositoryRoot string `json:"repositoryRoot"`
	BaseRef        string `json:"baseRef,omitempty"`
	OursRef        string `json:"oursRef"`
	TheirsRef      string `json:"theirsRef"`
	Activate       bool   `json:"activate,omitempty"`
}

func applyComparisonToRun(run *runstate.Run, repo string, oursRef, theirsRef string, result *compare.Result) {
	if run == nil || result == nil {
		return
	}
	run.SetRepositoryMetadata(runstate.RepositoryMetadata{
		Name:           filepath.Base(repo),
		CurrentBranch:  oursRef,
		IncomingBranch: theirsRef,
		Path:           repo,
	})
	for _, file := range result.Files {
		var fa promptcontext.FileAnalysis
		fa.File = file.Path
		fa.Repository = repo
		fa.RepositorySummary = fmt.Sprintf("Comparing %s ↔ %s: %s", oursRef, theirsRef, file.Status)
		if file.SmartDiff != nil {
			fa.SmartDiff = *file.SmartDiff
		}
		run.RegisterAnalysis(repo, fa)
	}
}

func registerCompareHandlers(mux *http.ServeMux, run *runstate.Run) {
	mux.HandleFunc("/api/compare", func(w http.ResponseWriter, r *http.Request) {
		var opts compare.Options
		activate := false

		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			repo := q.Get("repositoryRoot")
			if repo == "" {
				repo = q.Get("repo")
			}
			repo = resolveRunRepo(run, repo)
			base := q.Get("base")
			if base == "" {
				base = q.Get("baseRef")
			}
			ours := q.Get("ours")
			if ours == "" {
				ours = q.Get("oursRef")
			}
			theirs := q.Get("theirs")
			if theirs == "" {
				theirs = q.Get("theirsRef")
			}
			if q.Get("activate") == "true" || q.Get("activate") == "1" {
				activate = true
			}

			opts = compare.Options{
				Repo1:     repo,
				BaseRef:   base,
				OursRef:   ours,
				TheirsRef: theirs,
			}

		case http.MethodPost:
			var req compareRequest
			if !decodeJSONBody(w, r, &req) {
				return
			}
			repo := resolveRunRepo(run, req.RepositoryRoot)
			activate = req.Activate
			opts = compare.Options{
				Repo1:     repo,
				BaseRef:   req.BaseRef,
				OursRef:   req.OursRef,
				TheirsRef: req.TheirsRef,
			}

		default:
			writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "GET, POST /api/compare")
			return
		}

		if opts.OursRef == "" || opts.TheirsRef == "" {
			writeError(w, http.StatusBadRequest, "MISSING_REF", "both ours and theirs refs are required")
			return
		}
		if !ensureRepoAllowed(w, run, opts.Repo1) {
			return
		}

		result, err := compare.CompareCommits(r.Context(), opts)
		if err != nil {
			writeCompareError(w, err)
			return
		}

		if activate {
			applyComparisonToRun(run, opts.Repo1, opts.OursRef, opts.TheirsRef, result)
		}

		writeJSON(w, http.StatusOK, struct {
			Success bool            `json:"success"`
			Data    *compare.Result `json:"data"`
		}{
			Success: true,
			Data:    result,
		})
	})
}

func writeCompareError(w http.ResponseWriter, err error) {
	message := err.Error()
	switch {
	case strings.Contains(message, "failed to resolve merge base"):
		writeError(w, http.StatusBadRequest, "COMPARE_NO_MERGE_BASE", message)
	case strings.Contains(message, "failed to resolve"), strings.Contains(message, "not found"):
		writeError(w, http.StatusBadRequest, "COMPARE_REF_INVALID", message)
	default:
		writeError(w, http.StatusInternalServerError, "COMPARE_ERROR", message)
	}
}
