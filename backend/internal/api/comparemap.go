package api

import (
	"net/http"

	"CommitIssues/internal/compare"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/git"
	"CommitIssues/internal/mergemap"
)

type compareFile struct {
	Path        string `json:"path"`
	Status      string `json:"status"`
	Explanation string `json:"explanation"`
	Conflicts   bool   `json:"conflicts"`
}

// handleCompareMap predicts a merge between two refs and returns it in the same shape as the live map.
func (s *Server) handleCompareMap(w http.ResponseWriter, r *http.Request) {
	var req compareRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	repo := resolveRunRepo(s.run, req.RepositoryRoot)
	if req.OursRef == "" || req.TheirsRef == "" {
		writeError(w, http.StatusBadRequest, "MISSING_REF", "choose both branches")
		return
	}
	if !ensureRepoAllowed(w, s.run, repo) {
		return
	}
	result, err := compare.CompareCommits(r.Context(), compare.Options{
		Repo1: repo, BaseRef: req.BaseRef, OursRef: req.OursRef, TheirsRef: req.TheirsRef, Cache: s.engine.ASTCache,
	})
	if err != nil {
		writeCompareError(w, err)
		return
	}
	predicted, predictErr := git.PredictConflicts(r.Context(), repo, result.OursRef, result.TheirsRef)

	files := make([]compareFile, 0, len(result.Files))
	analyses := make([]promptcontext.FileAnalysis, 0, len(result.Files))
	for _, f := range result.Files {
		conflicts := predicted[f.Path] || predicted[f.OldPath]
		if predictErr != nil {
			// Git before 2.38 cannot simulate a merge, so report every file both sides changed.
			switch f.Status {
			case compare.StatusOursOnly, compare.StatusTheirsOnly, compare.StatusIdentical, compare.StatusError:
			default:
				conflicts = true
			}
		}
		files = append(files, compareFile{f.Path, string(f.Status), f.Explanation, conflicts})
		if f.SmartDiff != nil {
			kind := git.ConflictKind("clean")
			if conflicts {
				kind = "will_conflict"
			}
			analyses = append(analyses, promptcontext.FileAnalysis{Repository: repo, File: f.Path, SmartDiff: *f.SmartDiff, Kind: kind})
		}
	}
	s.compareMu.Lock()
	s.comparison = result
	s.compareMu.Unlock()
	writeData(w, struct {
		Base      string          `json:"base"`
		Unrelated bool            `json:"unrelated"`
		Exact     bool            `json:"exact"`
		Files     []compareFile   `json:"files"`
		Summary   compare.Summary `json:"summary"`
		Map       mergemap.Map    `json:"map"`
	}{result.BaseRef, result.UnrelatedRepositories, predictErr == nil, files, result.Summary, mergemap.Build(analyses, nil)})
}

func (s *Server) handleCompareNode(w http.ResponseWriter, id, file string) {
	s.compareMu.RLock()
	defer s.compareMu.RUnlock()
	if s.comparison != nil {
		for _, f := range s.comparison.Files {
			if f.Path != file || f.SmartDiff == nil {
				continue
			}
			analysis := promptcontext.FileAnalysis{Repository: s.comparison.Repo1, File: f.Path, SmartDiff: *f.SmartDiff}
			if item, ok := mergemap.FindSymbol(analysis, id); ok {
				writeData(w, nodeDetail{
					File: file, Repo: s.comparison.Repo1, Name: item.Name, Line: item.Line,
					Base: item.BaseContent, HasBase: item.BaseContent != "", Ours: item.OurContent, Theirs: item.TheirContent,
				})
				return
			}
		}
	}
	writeError(w, http.StatusNotFound, "NODE_NOT_FOUND", "run the comparison again to see this change")
}
