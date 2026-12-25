// Package apply writes approved resolutions to disk atomically and can restore the previous content.
package apply

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/fileutil"
	"CommitIssues/internal/patch"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/runstate"
	"CommitIssues/internal/safeguard"
	"CommitIssues/internal/validation"
)

// ApplyRequest carries the caller-supplied parameters for an apply operation.
type ApplyRequest struct {
	ResolutionID        string
	RepositoryRoot      string
	File                string
	SuggestionRevision  int
	ExpectedContentHash string
}

// ApplyResult is the combined outcome of Apply.
type ApplyResult struct {
	Resolution           resolutions.Resolution
	ValidationResult     *validation.Result
	PostApplyHash        string
	AppliedResolutionIDs []string
}

// Apply executes the full apply workflow for the resolution identified by req.ResolutionID.
func Apply(
	ctx context.Context,
	run *runstate.Run,
	analysis promptcontext.FileAnalysis,
	req ApplyRequest,
	validationCfg *validation.Config,
) (ApplyResult, error) {
	if !run.TryBeginResolutionApply(req.ResolutionID) {
		return ApplyResult{}, &safeguard.SafeError{
			Code:    resolutions.CodeApplyInProgress,
			Message: fmt.Sprintf("an apply is already in progress for resolution %s", req.ResolutionID),
		}
	}
	defer run.EndResolutionApply(req.ResolutionID)

	res, ok := run.GetResolution(req.ResolutionID)
	if !ok {
		return ApplyResult{}, &safeguard.SafeError{
			Code:    resolutions.CodeResolutionNotFound,
			Message: fmt.Sprintf("resolution %s not found", req.ResolutionID),
		}
	}

	if err := safeguard.VerifyStatus(res); err != nil {
		return ApplyResult{}, err
	}

	if err := safeguard.VerifyApproval(res); err != nil {
		return ApplyResult{}, err
	}

	if err := safeguard.VerifyRevision(res.Revision, req.SuggestionRevision); err != nil {
		return ApplyResult{}, err
	}

	absRepo, err := safeguard.VerifyRepository(req.RepositoryRoot)
	if err != nil {
		return ApplyResult{}, err
	}
	if err := safeguard.VerifyRepositoryIdentity(res.Repository, absRepo); err != nil {
		return ApplyResult{}, err
	}
	if filepath.ToSlash(req.File) != filepath.ToSlash(res.File) {
		return ApplyResult{}, &safeguard.SafeError{
			Code:    resolutions.CodePathEscape,
			Message: fmt.Sprintf("request file %q does not match resolution file %q", req.File, res.File),
		}
	}
	absPath, err := safeguard.VerifyFilePath(absRepo, req.File)
	if err != nil {
		return ApplyResult{}, err
	}

	wtCheck, err := safeguard.VerifyWorkingTree(absPath, analysis, res.RegionID)
	if err != nil {
		return ApplyResult{}, err
	}
	if req.ExpectedContentHash != "" && wtCheck.CurrentHash != req.ExpectedContentHash {
		return ApplyResult{}, &safeguard.SafeError{
			Code: resolutions.CodeStaleFile,
			Message: fmt.Sprintf("caller-expected content hash %s does not match working-tree hash %s",
				req.ExpectedContentHash, wtCheck.CurrentHash),
		}
	}

	run.RecordResolutionEvent(resolutions.ResolutionEvent{
		ResolutionID:   res.ID,
		RunID:          res.RunID,
		Repository:     res.Repository,
		File:           res.File,
		Actor:          resolutions.ActorUser,
		Type:           resolutions.EventApplyStarted,
		PreviousStatus: res.Status,
		NewStatus:      resolutions.StatusApplied,
	})

	combined, participants, combineErr := CombineRegionReplacement(run, analysis, res)
	if combineErr != nil {
		return ApplyResult{}, &safeguard.SafeError{
			Code:    resolutions.CodeInvalidPatch,
			Message: combineErr.Error(),
		}
	}
	for _, sibling := range participants {
		if sibling.ID == res.ID {
			continue
		}
		if approvalErr := safeguard.VerifyApproval(sibling); approvalErr != nil {
			return ApplyResult{}, &safeguard.SafeError{
				Code: resolutions.CodeNotApproved,
				Message: fmt.Sprintf(
					"resolution %s targets the same conflict region and is not approved; approve every resolution in region %s before applying",
					sibling.ID, res.RegionID),
			}
		}
	}

	buildRes := res
	buildRes.Replacement = combined
	previewResult, err := patch.Build(analysis, buildRes, wtCheck.CurrentData)
	if err != nil {
		res.Status = resolutions.StatusFailed
		res.ErrorCode = string(resolutions.CodeInvalidPatch)
		res.ErrorMessage = err.Error()
		run.SaveResolution(res)
		run.RecordResolutionEvent(resolutions.ResolutionEvent{
			ResolutionID:   res.ID,
			RunID:          res.RunID,
			Repository:     res.Repository,
			File:           res.File,
			Actor:          resolutions.ActorSystem,
			Type:           resolutions.EventFailed,
			PreviousStatus: resolutions.StatusApproved,
			NewStatus:      resolutions.StatusFailed,
			ErrorCode:      string(resolutions.CodeInvalidPatch),
		})
		return ApplyResult{}, err
	}

	res.PreviewDiff = previewResult.UnifiedDiff

	info, statErr := os.Stat(absPath)
	perm := os.FileMode(0o644)
	if statErr == nil {
		perm = info.Mode().Perm()
	}
	if err := fileutil.AtomicWrite(absPath, []byte(previewResult.ProposedContent), perm); err != nil {
		res.Status = resolutions.StatusFailed
		res.ErrorCode = string(resolutions.CodeInvalidPatch)
		res.ErrorMessage = fmt.Sprintf("atomic write failed: %v", err)
		run.SaveResolution(res)
		run.RecordResolutionEvent(resolutions.ResolutionEvent{
			ResolutionID:   res.ID,
			RunID:          res.RunID,
			Repository:     res.Repository,
			File:           res.File,
			Actor:          resolutions.ActorSystem,
			Type:           resolutions.EventFailed,
			PreviousStatus: resolutions.StatusApproved,
			NewStatus:      resolutions.StatusFailed,
			ErrorCode:      string(resolutions.CodeInvalidPatch),
		})
		return ApplyResult{}, fmt.Errorf("apply: write failed: %w", err)
	}

	postHash, hashErr := fileutil.HashFile(absPath)
	if hashErr != nil {
		postHash = ""
	}
	expectedPostHash := fileutil.HashContent([]byte(previewResult.ProposedContent))
	if postHash != "" && postHash != expectedPostHash {
		res.Status = resolutions.StatusFailed
		res.ErrorCode = string(resolutions.CodeInvalidPatch)
		res.ErrorMessage = "post-apply hash mismatch; file may have been modified concurrently"
		run.SaveResolution(res)
		return ApplyResult{}, fmt.Errorf("apply: post-apply hash mismatch")
	}

	now := time.Now().UTC()
	prevStatus := res.Status
	res.Status = resolutions.StatusApplied
	res.AppliedAt = now
	res.PreApplyContent = previewResult.OriginalContent
	res.OriginalContentHash = wtCheck.CurrentHash
	if res.ContentHash == "" {
		res.ContentHash = wtCheck.CurrentHash
	}
	res.PostApplyHash = expectedPostHash
	res.PostApplyContentHash = expectedPostHash
	res = run.SaveResolution(res)

	appliedIDs := []string{res.ID}
	for _, participant := range participants {
		if participant.ID == res.ID {
			continue
		}
		sibling, ok := run.GetResolution(participant.ID)
		if !ok {
			continue
		}
		siblingPrev := sibling.Status
		sibling.Status = resolutions.StatusApplied
		sibling.AppliedAt = now
		sibling.PreApplyContent = previewResult.OriginalContent
		sibling.OriginalContentHash = wtCheck.CurrentHash
		if sibling.ContentHash == "" {
			sibling.ContentHash = wtCheck.CurrentHash
		}
		sibling.PostApplyHash = expectedPostHash
		sibling.PostApplyContentHash = expectedPostHash
		sibling = run.SaveResolution(sibling)
		run.RecordResolutionEvent(resolutions.ResolutionEvent{
			ResolutionID:   sibling.ID,
			RunID:          sibling.RunID,
			Repository:     sibling.Repository,
			File:           sibling.File,
			Actor:          resolutions.ActorUser,
			Type:           resolutions.EventApplied,
			PreviousStatus: siblingPrev,
			NewStatus:      resolutions.StatusApplied,
		})
		appliedIDs = append(appliedIDs, sibling.ID)
	}

	reanchored := reanchorAnalysis(run, analysis, absRepo, req.File, absPath)

	run.RecordResolutionEvent(resolutions.ResolutionEvent{
		ResolutionID:   res.ID,
		RunID:          res.RunID,
		Repository:     res.Repository,
		File:           res.File,
		Actor:          resolutions.ActorUser,
		Type:           resolutions.EventApplied,
		PreviousStatus: prevStatus,
		NewStatus:      resolutions.StatusApplied,
	})
	_ = reanchored

	var valResult *validation.Result
	if validationCfg != nil && len(validationCfg.AllowList) > 0 {
		runner, runnerErr := validation.NewRunner(*validationCfg)
		if runnerErr == nil {
			run.RecordResolutionEvent(resolutions.ResolutionEvent{
				ResolutionID:   res.ID,
				RunID:          res.RunID,
				Repository:     res.Repository,
				File:           res.File,
				Actor:          resolutions.ActorSystem,
				Type:           resolutions.EventValidationStarted,
				PreviousStatus: resolutions.StatusApplied,
				NewStatus:      resolutions.StatusApplied,
			})
			cmdName := validationCfg.AllowList[0]
			var cmdArgs []string
			if len(validationCfg.Command) > 0 {
				cmdName = validationCfg.Command[0]
				cmdArgs = validationCfg.Command[1:]
			}
			r := runner.Run(ctx, cmdName, cmdArgs)
			valResult = &r

			eventType := resolutions.EventValidationPassed
			valStatus := resolutions.ValidationPassed
			if r.Status != validation.StatusPassed {
				eventType = resolutions.EventValidationFailed
				valStatus = resolutions.ValidationFailed
				if r.Status == validation.StatusTimedOut {
					valStatus = resolutions.ValidationTimedOut
				} else if r.Status == validation.StatusCancelled {
					valStatus = resolutions.ValidationCancelled
				}
				res.Status = resolutions.StatusValidationFailed
				res.ValidationStatus = valStatus
				res.ValidationOutput = r.Output
				res.ValidationExitCode = r.ExitCode
				res.ValidationDuration = r.Duration
				res = run.SaveResolution(res)
			} else {
				res.ValidationStatus = valStatus
				res.ValidationOutput = r.Output
				res.ValidationExitCode = r.ExitCode
				res.ValidationDuration = r.Duration
				res = run.SaveResolution(res)
			}

			run.RecordResolutionEvent(resolutions.ResolutionEvent{
				ResolutionID:   res.ID,
				RunID:          res.RunID,
				Repository:     res.Repository,
				File:           res.File,
				Actor:          resolutions.ActorSystem,
				Type:           eventType,
				PreviousStatus: resolutions.StatusApplied,
				NewStatus:      res.Status,
				ErrorCode: func() string {
					if r.Status != validation.StatusPassed {
						return string(resolutions.CodeValidationFailure)
					}
					return ""
				}(),
			})
		}
	} else {
		res.ValidationStatus = resolutions.ValidationNotRun
		res = run.SaveResolution(res)
	}

	for _, participant := range participants {
		if participant.ID == res.ID {
			continue
		}
		sibling, ok := run.GetResolution(participant.ID)
		if !ok {
			continue
		}
		if res.Status == resolutions.StatusValidationFailed {
			sibling.Status = resolutions.StatusValidationFailed
		}
		sibling.ValidationStatus = res.ValidationStatus
		sibling.ValidationOutput = res.ValidationOutput
		sibling.ValidationExitCode = res.ValidationExitCode
		sibling.ValidationDuration = res.ValidationDuration
		run.SaveResolution(sibling)
	}

	return ApplyResult{
		Resolution:           res,
		ValidationResult:     valResult,
		PostApplyHash:        postHash,
		AppliedResolutionIDs: appliedIDs,
	}, nil
}

func reanchorAnalysis(
	run *runstate.Run,
	prev promptcontext.FileAnalysis,
	repoRoot, file, absPath string,
) bool {
	newContent, err := os.ReadFile(absPath)
	if err != nil {
		return false
	}

	result := promptcontext.ReanchorAnalysis(prev, newContent)
	if !result.OK {
		return false
	}

	run.RegisterAnalysis(repoRoot, result.Analysis)

	for _, other := range run.ResolutionsFor(repoRoot, file) {
		if other.ID == "" {
			continue
		}
		switch other.Status {
		case resolutions.StatusProposed, resolutions.StatusPreviewed, resolutions.StatusApproved:
			newID, ok := result.MappedRegionIDs[other.RegionID]
			if !ok {
				continue
			}
			other.RegionID = newID
			other.ContentHash = result.Analysis.ContentHash
			if result.Analysis.RegionContextHashes != nil {
				other.ContextHash = result.Analysis.RegionContextHashes[newID]
			}
			for _, reg := range result.Analysis.ConflictRegions {
				if fmt.Sprintf("%d", reg.Index) == newID {
					other.StartLine = reg.StartLine
					other.EndLine = reg.EndLine
					other.Base = reg.Base
					other.Ours = reg.Ours
					other.Theirs = reg.Theirs
					break
				}
			}
			run.SaveResolution(other)
		}
	}
	return true
}

// RollbackRequest carries the parameters for a rollback operation.
type RollbackRequest struct {
	ResolutionID    string
	RepositoryRoot  string
	File            string
	PreApplyContent []byte
	PostApplyHash   string
}

// Rollback restores the exact pre-apply file content for an applied resolution.
func Rollback(
	ctx context.Context,
	run *runstate.Run,
	req RollbackRequest,
) (resolutions.Resolution, error) {
	if !run.TryBeginResolutionRevert(req.ResolutionID) {
		return resolutions.Resolution{}, &safeguard.SafeError{
			Code:    resolutions.CodeApplyInProgress,
			Message: fmt.Sprintf("an apply or rollback is already in progress for resolution %s", req.ResolutionID),
		}
	}
	defer run.EndResolutionRevert(req.ResolutionID)

	res, ok := run.GetResolution(req.ResolutionID)
	if !ok {
		return resolutions.Resolution{}, &safeguard.SafeError{
			Code:    resolutions.CodeResolutionNotFound,
			Message: fmt.Sprintf("resolution %s not found", req.ResolutionID),
		}
	}
	if err := resolutions.ValidateTransition(res.Status, resolutions.StatusReverted); err != nil {
		return resolutions.Resolution{}, &safeguard.SafeError{
			Code:    resolutions.CodeRollbackFailure,
			Message: fmt.Sprintf("resolution %s is not in a rollbackable state (status=%s): %v", res.ID, res.Status, err),
		}
	}

	absRepo, err := safeguard.VerifyRepository(req.RepositoryRoot)
	if err != nil {
		return resolutions.Resolution{}, err
	}
	if err := safeguard.VerifyRepositoryIdentity(res.Repository, absRepo); err != nil {
		return resolutions.Resolution{}, err
	}
	if filepath.ToSlash(req.File) != filepath.ToSlash(res.File) {
		return resolutions.Resolution{}, &safeguard.SafeError{
			Code:    resolutions.CodePathEscape,
			Message: fmt.Sprintf("request file %q does not match resolution file %q", req.File, res.File),
		}
	}
	absPath, err := safeguard.VerifyFilePath(absRepo, req.File)
	if err != nil {
		return resolutions.Resolution{}, err
	}

	postApplyHash := req.PostApplyHash
	if postApplyHash == "" {
		postApplyHash = res.PostApplyContentHash
	}
	if postApplyHash == "" {
		postApplyHash = res.PostApplyHash
	}
	preApplyContent := req.PreApplyContent
	if len(preApplyContent) == 0 && res.PreApplyContent != "" {
		preApplyContent = []byte(res.PreApplyContent)
	}
	if len(preApplyContent) == 0 {
		return resolutions.Resolution{}, &safeguard.SafeError{
			Code:    resolutions.CodeRollbackFailure,
			Message: "pre-apply content not available for rollback",
		}
	}

	// Verify current file matches the expected post-apply hash before overwriting — refuse if there are
	// unrelated user edits or sequential changes.
	if postApplyHash != "" {
		currentHash, hashErr := fileutil.HashFile(absPath)
		if hashErr != nil {
			return resolutions.Resolution{}, &safeguard.SafeError{
				Code:    resolutions.CodeRollbackFailure,
				Message: fmt.Sprintf("cannot read current file for rollback verification: %v", hashErr),
			}
		}
		if currentHash != postApplyHash {
			return resolutions.Resolution{}, &safeguard.SafeError{
				Code: resolutions.CodeRollbackFailure,
				Message: fmt.Sprintf("file %s was modified after apply (expected post-apply hash %s, got %s); rollback refused to avoid overwriting unrelated changes",
					req.File, postApplyHash, currentHash),
			}
		}
	}

	prevStatus := res.Status
	run.RecordResolutionEvent(resolutions.ResolutionEvent{
		ResolutionID:   res.ID,
		RunID:          res.RunID,
		Repository:     res.Repository,
		File:           res.File,
		Actor:          resolutions.ActorUser,
		Type:           resolutions.EventRevertStarted,
		PreviousStatus: prevStatus,
		NewStatus:      resolutions.StatusReverted,
	})

	// Atomic restore.
	info, statErr := os.Stat(absPath)
	perm := os.FileMode(0o644)
	if statErr == nil {
		perm = info.Mode().Perm()
	}
	if err := fileutil.AtomicWrite(absPath, preApplyContent, perm); err != nil {
		run.RecordResolutionEvent(resolutions.ResolutionEvent{
			ResolutionID:   res.ID,
			RunID:          res.RunID,
			Repository:     res.Repository,
			File:           res.File,
			Actor:          resolutions.ActorSystem,
			Type:           resolutions.EventFailed,
			PreviousStatus: prevStatus,
			NewStatus:      resolutions.StatusFailed,
			ErrorCode:      string(resolutions.CodeRollbackFailure),
		})
		res.Status = resolutions.StatusFailed
		res.ErrorCode = string(resolutions.CodeRollbackFailure)
		res.ErrorMessage = fmt.Sprintf("atomic rollback write failed: %v", err)
		res = run.SaveResolution(res)
		return res, &safeguard.SafeError{
			Code:    resolutions.CodeRollbackFailure,
			Message: fmt.Sprintf("rollback write failed: %v", err),
		}
	}

	now := time.Now().UTC()
	res.Status = resolutions.StatusReverted
	res.RevertedAt = now
	res = run.SaveResolution(res)

	run.RecordResolutionEvent(resolutions.ResolutionEvent{
		ResolutionID:   res.ID,
		RunID:          res.RunID,
		Repository:     res.Repository,
		File:           res.File,
		Actor:          resolutions.ActorUser,
		Type:           resolutions.EventReverted,
		PreviousStatus: prevStatus,
		NewStatus:      resolutions.StatusReverted,
	})

	return res, nil
}
