// Package api resolution handlers — Phase 5.
package api

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"CommitIssues/internal/apply"
	"CommitIssues/internal/parser"
	"CommitIssues/internal/patch"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/runstate"
	"CommitIssues/internal/safeguard"
)

// mutationRequest is the body required by all mutation endpoints.
type mutationRequest struct {
	ResolutionID        string `json:"resolutionId"`
	RepositoryRoot      string `json:"repositoryRoot"`
	File                string `json:"file"`
	SuggestionRevision  int    `json:"suggestionRevision"`
	ExpectedContentHash string `json:"expectedContentHash,omitempty"`
	Replacement         string `json:"replacement,omitempty"`
}

type resolutionResponse struct {
	Success bool                   `json:"success"`
	Data    resolutions.Resolution `json:"data"`
}

type validationResponse struct {
	Success bool                          `json:"success"`
	Data    []resolutions.ResolutionEvent `json:"data"`
}

func (s *Server) registerResolutionHandlers(mux *http.ServeMux) {
	run := s.run
	mux.HandleFunc("/api/resolutions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			file := r.URL.Query().Get("file")
			repo := r.URL.Query().Get("repository")
			if file != "" {
				if repo != "" {
					writeJSON(w, http.StatusOK, struct {
						Success bool                     `json:"success"`
						Data    []resolutions.Resolution `json:"data"`
					}{Success: true, Data: run.ResolutionsFor(repo, file)})
					return
				}
				var matched []resolutions.Resolution
				for _, res := range run.AllResolutions() {
					if res.File == file {
						matched = append(matched, res)
					}
				}
				writeJSON(w, http.StatusOK, struct {
					Success bool                     `json:"success"`
					Data    []resolutions.Resolution `json:"data"`
				}{Success: true, Data: matched})
				return
			}
			writeJSON(w, http.StatusOK, struct {
				Success bool                     `json:"success"`
				Data    []resolutions.Resolution `json:"data"`
			}{Success: true, Data: run.AllResolutions()})
			return
		}
		if r.Method == http.MethodPost {
			handleCreateResolution(w, r, run)
			return
		}
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "GET, POST /api/resolutions")
	})

	mux.HandleFunc("/api/resolutions/", func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/resolutions/")
		parts := strings.SplitN(path, "/", 2)
		if len(parts) == 0 || parts[0] == "" {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "resolution ID required")
			return
		}
		resID := parts[0]
		action := ""
		if len(parts) == 2 {
			action = parts[1]
		}

		switch {
		case r.Method == http.MethodGet && action == "":
			handleGetResolution(w, r, run, resID)

		case r.Method == http.MethodGet && action == "validation":
			handleGetValidation(w, r, run, resID)

		case r.Method == http.MethodPost && action == "preview":
			handlePreview(w, r, run, resID)

		case r.Method == http.MethodPost && action == "approve":
			handleApprove(w, r, run, resID)

		case r.Method == http.MethodPost && action == "apply":
			s.handleApply(w, r, run, resID)

		case r.Method == http.MethodPost && action == "revert":
			handleRevert(w, r, run, resID)

		default:
			writeError(w, http.StatusNotFound, "NOT_FOUND",
				fmt.Sprintf("no handler for %s /api/resolutions/%s/%s", r.Method, resID, action))
		}
	})
}

func handleCreateResolution(w http.ResponseWriter, r *http.Request, run *runstate.Run) {
	var req struct {
		SuggestionID   string `json:"suggestionId,omitempty"`
		RepositoryRoot string `json:"repositoryRoot"`
		File           string `json:"file"`
		CollisionKey   string `json:"collisionKey,omitempty"`
		Revision       int    `json:"revision,omitempty"`
		RegionID       string `json:"regionId,omitempty"`
		Replacement    string `json:"replacement,omitempty"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.RepositoryRoot == "" || req.File == "" {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "repositoryRoot and file are required")
		return
	}

	absRepo, err := safeguard.VerifyRepository(req.RepositoryRoot)
	if err != nil {
		writeResolutionError(w, err)
		return
	}
	if !ensureRepoAllowed(w, run, absRepo) {
		return
	}
	if _, err := safeguard.VerifyFilePath(absRepo, req.File); err != nil {
		writeResolutionError(w, err)
		return
	}

	analysis, found := run.GetAnalysis(absRepo, req.File)
	if !found {
		analysis, found = run.FindAnalysis(req.File)
	}
	if !found {
		writeError(w, http.StatusNotFound, "ANALYSIS_NOT_FOUND", fmt.Sprintf("no analysis found for %s", req.File))
		return
	}

	if req.SuggestionID != "" {
		if res, ok := run.FindResolutionBySuggestion(req.SuggestionID); ok {
			writeJSON(w, http.StatusOK, resolutionResponse{Success: true, Data: res})
			return
		}
	}

	rev := req.Revision
	if rev <= 0 {
		rev = 1
	}

	contextHash := ""
	if analysis.RegionContextHashes != nil && req.RegionID != "" {
		contextHash = analysis.RegionContextHashes[req.RegionID]
	}

	initStatus := resolutions.StatusProposed
	if !parser.IsSupportedLanguage(req.File) || req.RegionID == "" {
		initStatus = resolutions.StatusManualReview
	}

	res := resolutions.Resolution{
		ID:               resolutions.NewID(),
		SuggestionID:     req.SuggestionID,
		RunID:            run.ID,
		Repository:       absRepo,
		File:             req.File,
		CollisionKey:     req.CollisionKey,
		Revision:         rev,
		RegionID:         req.RegionID,
		Replacement:      req.Replacement,
		ContentHash:      analysis.ContentHash,
		ContextHash:      contextHash,
		Status:           initStatus,
		ApprovalStatus:   resolutions.ApprovalNone,
		ValidationStatus: resolutions.ValidationNotRun,
		CreatedAt:        time.Now().UTC(),
	}

	for _, reg := range analysis.ConflictRegions {
		if fmt.Sprintf("%d", reg.Index) == req.RegionID {
			res.StartLine = reg.StartLine
			res.EndLine = reg.EndLine
			res.Base = reg.Base
			res.Ours = reg.Ours
			res.Theirs = reg.Theirs
			break
		}
	}

	res = run.SaveResolution(res)

	run.RecordResolutionEvent(resolutions.ResolutionEvent{
		ResolutionID:   res.ID,
		RunID:          res.RunID,
		Repository:     res.Repository,
		File:           res.File,
		Actor:          resolutions.ActorUser,
		Type:           resolutions.EventProposed,
		PreviousStatus: "",
		NewStatus:      res.Status,
	})

	writeJSON(w, http.StatusCreated, resolutionResponse{Success: true, Data: res})
}

func handleGetResolution(w http.ResponseWriter, r *http.Request, run *runstate.Run, resID string) {
	res, ok := run.GetResolution(resID)
	if !ok {
		writeError(w, http.StatusNotFound, string(resolutions.CodeResolutionNotFound),
			fmt.Sprintf("resolution %s not found", resID))
		return
	}
	writeJSON(w, http.StatusOK, resolutionResponse{Success: true, Data: res})
}

func handleGetValidation(w http.ResponseWriter, r *http.Request, run *runstate.Run, resID string) {
	res, ok := run.GetResolution(resID)
	if !ok {
		writeError(w, http.StatusNotFound, string(resolutions.CodeResolutionNotFound),
			fmt.Sprintf("resolution %s not found", resID))
		return
	}
	events := run.ResolutionEvents(resID)
	writeJSON(w, http.StatusOK, struct {
		Success            bool                          `json:"success"`
		Data               []resolutions.ResolutionEvent `json:"data"`
		ValidationStatus   string                        `json:"validationStatus,omitempty"`
		ValidationOutput   string                        `json:"validationOutput,omitempty"`
		ValidationExitCode int                           `json:"validationExitCode,omitempty"`
		ValidationDuration time.Duration                 `json:"validationDuration,omitempty"`
	}{
		Success:            true,
		Data:               events,
		ValidationStatus:   res.ValidationStatus,
		ValidationOutput:   res.ValidationOutput,
		ValidationExitCode: res.ValidationExitCode,
		ValidationDuration: res.ValidationDuration,
	})
}

func handlePreview(w http.ResponseWriter, r *http.Request, run *runstate.Run, resID string) {
	var req mutationRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.ResolutionID == "" || req.ResolutionID != resID {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST",
			"resolutionId in request body is required and must match URL path")
		return
	}
	if req.RepositoryRoot == "" || req.File == "" {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST",
			"repositoryRoot and file are required")
		return
	}

	res, ok := run.GetResolution(resID)
	if !ok {
		writeError(w, http.StatusNotFound, string(resolutions.CodeResolutionNotFound),
			fmt.Sprintf("resolution %s not found", resID))
		return
	}

	if res.Status == resolutions.StatusApplied {
		writeResolutionError(w, &safeguard.SafeError{Code: resolutions.CodeAlreadyApplied, Message: "resolution is already applied"})
		return
	}
	if res.Status == resolutions.StatusStale {
		writeResolutionError(w, &safeguard.SafeError{Code: resolutions.CodeStaleFile, Message: "resolution is stale; re-analyze before previewing"})
		return
	}

	if req.SuggestionRevision != 0 {
		if err := safeguard.VerifyRevision(res.Revision, req.SuggestionRevision); err != nil {
			writeResolutionError(w, err)
			return
		}
	}

	absRepo, err := safeguard.VerifyRepository(req.RepositoryRoot)
	if err != nil {
		writeResolutionError(w, err)
		return
	}
	if err := safeguard.VerifyRepositoryIdentity(res.Repository, absRepo); err != nil {
		writeResolutionError(w, err)
		return
	}
	if filepath.ToSlash(req.File) != filepath.ToSlash(res.File) {
		writeResolutionError(w, &safeguard.SafeError{
			Code:    resolutions.CodePathEscape,
			Message: fmt.Sprintf("request file %q does not match resolution file %q", req.File, res.File),
		})
		return
	}
	absPath, err := safeguard.VerifyFilePath(absRepo, req.File)
	if err != nil {
		writeResolutionError(w, err)
		return
	}

	analysis, found := run.GetAnalysis(absRepo, req.File)
	if !found {
		analysis, found = run.FindAnalysis(req.File)
	}
	if !found {
		writeError(w, http.StatusNotFound, "ANALYSIS_NOT_FOUND",
			fmt.Sprintf("no analysis found for %s", req.File))
		return
	}

	wtCheck, wtErr := safeguard.VerifyWorkingTree(absPath, analysis, res.RegionID)
	if wtErr != nil {
		writeResolutionError(w, wtErr)
		return
	}
	if req.ExpectedContentHash != "" && wtCheck.CurrentHash != req.ExpectedContentHash {
		writeResolutionError(w, &safeguard.SafeError{
			Code:    resolutions.CodeStaleFile,
			Message: fmt.Sprintf("expected content hash %s does not match working-tree hash %s", req.ExpectedContentHash, wtCheck.CurrentHash),
		})
		return
	}

	// Build the preview (read-only, never writes to disk).
	buildRes := res
	if req.Replacement != "" {
		buildRes.Replacement = req.Replacement
	}

	combined, participants, combineErr := apply.CombineRegionReplacement(run, analysis, buildRes)
	if combineErr != nil {
		writeResolutionError(w, &safeguard.SafeError{
			Code:    resolutions.CodeInvalidPatch,
			Message: combineErr.Error(),
		})
		return
	}
	buildRes.Replacement = combined

	previewResult, buildErr := patch.Build(analysis, buildRes, wtCheck.CurrentData)
	if buildErr != nil {
		writeResolutionError(w, buildErr)
		return
	}

	if req.Replacement != "" {
		res.Replacement = req.Replacement
	}
	prevStatus := res.Status
	res.Status = resolutions.StatusPreviewed
	res.PreviewDiff = previewResult.UnifiedDiff
	res = run.SaveResolution(res)

	run.RecordResolutionEvent(resolutions.ResolutionEvent{
		ResolutionID:   res.ID,
		RunID:          res.RunID,
		Repository:     res.Repository,
		File:           res.File,
		Actor:          resolutions.ActorUser,
		Type:           resolutions.EventPreviewed,
		PreviousStatus: prevStatus,
		NewStatus:      resolutions.StatusPreviewed,
	})

	regionIDs := make([]string, 0, len(participants))
	for _, participant := range participants {
		regionIDs = append(regionIDs, participant.ID)
	}

	writeJSON(w, http.StatusOK, struct {
		Success             bool                   `json:"success"`
		Data                resolutions.Resolution `json:"data"`
		ProposedContent     string                 `json:"proposedContent,omitempty"`
		UnifiedDiff         string                 `json:"unifiedDiff,omitempty"`
		RegionResolutionIDs []string               `json:"regionResolutionIds,omitempty"`
	}{
		Success:             true,
		Data:                res,
		ProposedContent:     previewResult.ProposedContent,
		UnifiedDiff:         previewResult.UnifiedDiff,
		RegionResolutionIDs: regionIDs,
	})
}

func handleApprove(w http.ResponseWriter, r *http.Request, run *runstate.Run, resID string) {
	var req mutationRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.ResolutionID == "" || req.ResolutionID != resID {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST",
			"resolutionId in request body is required and must match URL path")
		return
	}
	if req.RepositoryRoot == "" || req.File == "" {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST",
			"repositoryRoot and file are required")
		return
	}

	res, ok := run.GetResolution(resID)
	if !ok {
		writeError(w, http.StatusNotFound, string(resolutions.CodeResolutionNotFound),
			fmt.Sprintf("resolution %s not found", resID))
		return
	}

	if res.Status == resolutions.StatusApplied {
		writeResolutionError(w, &safeguard.SafeError{
			Code:    resolutions.CodeAlreadyApplied,
			Message: fmt.Sprintf("resolution %s is already applied", res.ID),
		})
		return
	}
	if res.Status == resolutions.StatusStale {
		writeResolutionError(w, &safeguard.SafeError{
			Code:    resolutions.CodeStaleFile,
			Message: fmt.Sprintf("resolution %s is stale; re-analyze before approving", res.ID),
		})
		return
	}

	if req.SuggestionRevision != 0 {
		if err := safeguard.VerifyRevision(res.Revision, req.SuggestionRevision); err != nil {
			writeResolutionError(w, err)
			return
		}
	}

	absRepo, err := safeguard.VerifyRepository(req.RepositoryRoot)
	if err != nil {
		writeResolutionError(w, err)
		return
	}
	if err := safeguard.VerifyRepositoryIdentity(res.Repository, absRepo); err != nil {
		writeResolutionError(w, err)
		return
	}
	if filepath.ToSlash(req.File) != filepath.ToSlash(res.File) {
		writeResolutionError(w, &safeguard.SafeError{
			Code:    resolutions.CodePathEscape,
			Message: fmt.Sprintf("request file %q does not match resolution file %q", req.File, res.File),
		})
		return
	}
	absPath, err := safeguard.VerifyFilePath(absRepo, req.File)
	if err != nil {
		writeResolutionError(w, err)
		return
	}

	analysis, found := run.GetAnalysis(absRepo, req.File)
	if !found {
		analysis, found = run.FindAnalysis(req.File)
	}
	if !found {
		writeError(w, http.StatusNotFound, "ANALYSIS_NOT_FOUND",
			fmt.Sprintf("no analysis found for %s", req.File))
		return
	}

	wtCheck, wtErr := safeguard.VerifyWorkingTree(absPath, analysis, res.RegionID)
	if wtErr != nil {
		writeResolutionError(w, wtErr)
		return
	}
	if req.ExpectedContentHash != "" && wtCheck.CurrentHash != req.ExpectedContentHash {
		writeResolutionError(w, &safeguard.SafeError{
			Code:    resolutions.CodeStaleFile,
			Message: fmt.Sprintf("expected content hash %s does not match working-tree hash %s", req.ExpectedContentHash, wtCheck.CurrentHash),
		})
		return
	}

	now := time.Now().UTC()
	prevStatus := res.Status
	res.ApprovalStatus = resolutions.ApprovalApproved
	res.Status = resolutions.StatusApproved
	res.ApprovedAt = now
	res = run.SaveResolution(res)

	run.RecordResolutionEvent(resolutions.ResolutionEvent{
		ResolutionID:   res.ID,
		RunID:          res.RunID,
		Repository:     res.Repository,
		File:           res.File,
		Actor:          resolutions.ActorUser,
		Type:           resolutions.EventApproved,
		PreviousStatus: prevStatus,
		NewStatus:      resolutions.StatusApproved,
	})

	writeJSON(w, http.StatusOK, resolutionResponse{Success: true, Data: res})
}

// handleApply applies an approved resolution atomically.
func (s *Server) handleApply(w http.ResponseWriter, r *http.Request, run *runstate.Run, resID string) {
	var req mutationRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.ResolutionID == "" || req.ResolutionID != resID {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST",
			"resolutionId in request body is required and must match URL path")
		return
	}
	if req.RepositoryRoot == "" || req.File == "" {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST",
			"repositoryRoot and file are required")
		return
	}

	absRepo, err := safeguard.VerifyRepository(req.RepositoryRoot)
	if err != nil {
		writeResolutionError(w, err)
		return
	}
	analysis, found := run.GetAnalysis(absRepo, req.File)
	if !found {
		analysis, found = run.FindAnalysis(req.File)
	}
	if !found {
		writeError(w, http.StatusNotFound, "ANALYSIS_NOT_FOUND",
			fmt.Sprintf("no analysis found for %s", req.File))
		return
	}

	result, applyErr := apply.Apply(r.Context(), run, analysis, apply.ApplyRequest{
		ResolutionID:        resID,
		RepositoryRoot:      req.RepositoryRoot,
		File:                req.File,
		SuggestionRevision:  req.SuggestionRevision,
		ExpectedContentHash: req.ExpectedContentHash,
	}, s.validationConfig(absRepo))

	if applyErr != nil {
		writeResolutionError(w, applyErr)
		return
	}

	writeJSON(w, http.StatusOK, struct {
		Success              bool                   `json:"success"`
		Data                 resolutions.Resolution `json:"data"`
		PostApplyHash        string                 `json:"postApplyHash,omitempty"`
		ValidationStatus     string                 `json:"validationStatus,omitempty"`
		AppliedResolutionIDs []string               `json:"appliedResolutionIds,omitempty"`
	}{
		Success:              true,
		Data:                 result.Resolution,
		PostApplyHash:        result.PostApplyHash,
		ValidationStatus:     result.Resolution.ValidationStatus,
		AppliedResolutionIDs: result.AppliedResolutionIDs,
	})
}

func handleRevert(w http.ResponseWriter, r *http.Request, run *runstate.Run, resID string) {
	var req mutationRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.ResolutionID == "" || req.ResolutionID != resID {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST",
			"resolutionId in request body is required and must match URL path")
		return
	}
	if req.RepositoryRoot == "" || req.File == "" {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST",
			"repositoryRoot and file are required")
		return
	}

	res, rollbackErr := apply.Rollback(r.Context(), run, apply.RollbackRequest{
		ResolutionID:   resID,
		RepositoryRoot: req.RepositoryRoot,
		File:           req.File,
	})

	if rollbackErr != nil {
		writeResolutionError(w, rollbackErr)
		return
	}
	writeJSON(w, http.StatusOK, resolutionResponse{Success: true, Data: res})
}

func (s *Server) handleAnalysisRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "POST /api/analysis/refresh")
		return
	}
	var req target
	if !decodeJSONBody(w, r, &req) {
		return
	}
	repo := req.RepositoryRoot
	if repo == "" || repo == "." {
		repo = resolveRunRepo(s.run, "")
		if analysis, ok := s.run.FindAnalysis(req.File); ok && req.File != "" {
			repo = analysis.Repository
		}
	}
	repo, err := safeguard.VerifyRepository(repo)
	if err != nil {
		writeResolutionError(w, err)
		return
	}
	if !ensureRepoAllowed(w, s.run, repo) {
		return
	}
	if req.File == "" {
		if err := s.Analyze(r.Context(), repo); err != nil {
			writeError(w, http.StatusInternalServerError, "SCAN_ERROR", err.Error())
			return
		}
		writeData(w, struct{}{})
		return
	}
	if _, err := safeguard.VerifyFilePath(repo, req.File); err != nil {
		writeResolutionError(w, err)
		return
	}
	for _, res := range s.run.ResolutionsFor(repo, req.File) {
		switch res.Status {
		case resolutions.StatusProposed, resolutions.StatusPreviewed, resolutions.StatusApproved:
			previous := res.Status
			res.Status, res.ApprovalStatus = resolutions.StatusStale, resolutions.ApprovalExpired
			s.run.SaveResolution(res)
			s.run.RecordResolutionEvent(resolutions.ResolutionEvent{
				ResolutionID: res.ID, RunID: res.RunID, Repository: res.Repository, File: res.File,
				Actor: resolutions.ActorSystem, Type: resolutions.EventStale,
				PreviousStatus: previous, NewStatus: resolutions.StatusStale,
			})
		}
	}
	if err := s.reload(r.Context(), repo, req.File); err != nil {
		writeError(w, http.StatusBadRequest, "REFRESH_FAILED", err.Error())
		return
	}
	writeData(w, struct{}{})
}

func writeResolutionError(w http.ResponseWriter, err error) {
	type coder interface {
		Error() string
	}
	switch e := err.(type) {
	case *safeguard.SafeError:
		status := resolutionHTTPStatus(e.Code)
		writeError(w, status, string(e.Code), e.Message)
	case *patch.PatchError:
		status := resolutionHTTPStatus(e.Code)
		writeError(w, status, string(e.Code), e.Message)
	default:
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
}

func resolutionHTTPStatus(code resolutions.ErrorCode) int {
	switch code {
	case resolutions.CodeResolutionNotFound:
		return http.StatusNotFound
	case resolutions.CodeNotApproved, resolutions.CodeApprovalExpired:
		return http.StatusForbidden
	case resolutions.CodeAlreadyApplied:
		return http.StatusConflict
	case resolutions.CodeStaleFile:
		return http.StatusConflict
	case resolutions.CodePathEscape:
		return http.StatusBadRequest
	case resolutions.CodeRepositoryMismatch:
		return http.StatusBadRequest
	case resolutions.CodeInvalidPatch:
		return http.StatusUnprocessableEntity
	case resolutions.CodeValidationFailure:
		return http.StatusOK
	case resolutions.CodeRollbackFailure:
		return http.StatusConflict
	case resolutions.CodeApplyInProgress:
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}
