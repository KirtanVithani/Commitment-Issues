// Package apply implements Phase 6 (safe atomic patch application) and
// Phase 7 (rollback) for resolution patches.
//
// The apply workflow mandated by the plan:
//  1. Acquire the per-resolution in-flight lock (APPLY_IN_PROGRESS if busy).
//  2. Re-validate the file, repository, and resolution status.
//  3. Verify approval is current.
//  4. Create a pre-apply snapshot (original file bytes + hash).
//  5. Build the patch in memory.
//  6. Write atomically.
//  7. Verify the resulting file hash matches the expected post-apply hash.
//  8. Record the apply event.
//  9. Return separately: applied status + validation status.
//
// Rollback:
//   - Verify current file matches the stored post-apply hash.
//   - Refuse if the file changed after apply (unrelated user edits).
//   - Restore the exact pre-apply content atomically.
//   - Never uses `git reset --hard`.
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
// Every field is required; the API handler validates them before calling Apply.
type ApplyRequest struct {
	// ResolutionID is the opaque resolution identifier.
	ResolutionID string
	// RepositoryRoot is the canonical repository root supplied by the caller.
	// It must match the root stored in the resolution.
	RepositoryRoot string
	// File is the repository-relative file path.
	File string
	// SuggestionRevision is the caller's expected revision. If it differs
	// from the stored revision, the apply is rejected as ApprovalExpired.
	SuggestionRevision int
	// ExpectedContentHash, when non-empty, must match the working-tree hash
	// before apply proceeds.
	ExpectedContentHash string
}

// ApplyResult is the combined outcome of Apply.
type ApplyResult struct {
	// Resolution is the updated resolution after apply.
	Resolution resolutions.Resolution
	// ValidationResult is the post-apply validation outcome (may be nil when
	// no validation is configured).
	ValidationResult *validation.Result
	// PostApplyHash is the SHA-256 hash of the file after the patch was written.
	PostApplyHash string
	// AppliedResolutionIDs lists every resolution that was written by this
	// apply. A single conflict region can contain several structural
	// collisions; applying one resolution writes the combined replacement for
	// the whole region and marks all contributing resolutions as applied.
	AppliedResolutionIDs []string
}

// Apply executes the full apply workflow for the resolution identified by
// req.ResolutionID. It must be called only after the resolution has been
// previewed and approved.
//
// run is the run-scoped state store. analysis is the stored FileAnalysis
// snapshot for the file. validationCfg is nil when no validation is configured
// (validation is then recorded as not_run, never fails automatically).
func Apply(
	ctx context.Context,
	run *runstate.Run,
	analysis promptcontext.FileAnalysis,
	req ApplyRequest,
	validationCfg *validation.Config,
) (ApplyResult, error) {
	// ── Step 1: acquire per-resolution in-flight lock ─────────────────────
	if !run.TryBeginResolutionApply(req.ResolutionID) {
		return ApplyResult{}, &safeguard.SafeError{
			Code:    resolutions.CodeApplyInProgress,
			Message: fmt.Sprintf("an apply is already in progress for resolution %s", req.ResolutionID),
		}
	}
	defer run.EndResolutionApply(req.ResolutionID)

	// ── Step 2: load and validate the resolution ──────────────────────────
	res, ok := run.GetResolution(req.ResolutionID)
	if !ok {
		return ApplyResult{}, &safeguard.SafeError{
			Code:    resolutions.CodeResolutionNotFound,
			Message: fmt.Sprintf("resolution %s not found", req.ResolutionID),
		}
	}

	// Status check (not stale, applied, reverted, or failed).
	if err := safeguard.VerifyStatus(res); err != nil {
		return ApplyResult{}, err
	}

	// Approval check.
	if err := safeguard.VerifyApproval(res); err != nil {
		return ApplyResult{}, err
	}

	// Revision check.
	if err := safeguard.VerifyRevision(res.Revision, req.SuggestionRevision); err != nil {
		return ApplyResult{}, err
	}

	// ── Step 3: canonicalize repository and verify file path ──────────────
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

	// ── Step 4: verify working tree ───────────────────────────────────────
	wtCheck, err := safeguard.VerifyWorkingTree(absPath, analysis, res.RegionID)
	if err != nil {
		return ApplyResult{}, err
	}
	// Optional caller-supplied content hash assertion.
	if req.ExpectedContentHash != "" && wtCheck.CurrentHash != req.ExpectedContentHash {
		return ApplyResult{}, &safeguard.SafeError{
			Code: resolutions.CodeStaleFile,
			Message: fmt.Sprintf("caller-expected content hash %s does not match working-tree hash %s",
				req.ExpectedContentHash, wtCheck.CurrentHash),
		}
	}

	// ── Step 5: record apply_started event ───────────────────────────────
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

	// ── Step 6: build patch in memory ────────────────────────────────────
	// A conflict region may contain several structural collisions. Build the
	// full-region replacement from every sibling resolution so applying this
	// one can never delete another collision's resolved code.
	combined, participants, combineErr := CombineRegionReplacement(run, analysis, res)
	if combineErr != nil {
		return ApplyResult{}, &safeguard.SafeError{
			Code:    resolutions.CodeInvalidPatch,
			Message: combineErr.Error(),
		}
	}
	// Applying a combined region writes every collision in it. Every
	// contributing sibling must therefore carry an explicit, current
	// approval; otherwise the user would be applying code they never
	// approved.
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

	// Store the pre-apply snapshot on the resolution before writing.
	res.PreviewDiff = previewResult.UnifiedDiff
	// The resolution's ContentHash (pre-apply) is already stored.

	// ── Step 7: atomic write ─────────────────────────────────────────────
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

	// ── Step 8: verify post-apply hash ────────────────────────────────────
	postHash, hashErr := fileutil.HashFile(absPath)
	if hashErr != nil {
		// Non-fatal: we wrote successfully, just can't verify. Record it.
		postHash = ""
	}
	expectedPostHash := fileutil.HashContent([]byte(previewResult.ProposedContent))
	if postHash != "" && postHash != expectedPostHash {
		// The file was modified between write and verify — highly unusual.
		// Mark the resolution as failed so the user is prompted to re-analyze.
		res.Status = resolutions.StatusFailed
		res.ErrorCode = string(resolutions.CodeInvalidPatch)
		res.ErrorMessage = "post-apply hash mismatch; file may have been modified concurrently"
		run.SaveResolution(res)
		return ApplyResult{}, fmt.Errorf("apply: post-apply hash mismatch")
	}

	// ── Step 9: record applied event and update resolution ────────────────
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

	// Mark every sibling resolution whose replacement was written as part of
	// this combined region apply. Without this the UI/CLI would later try to
	// apply the same region again and receive a stale-file or already-applied
	// error even though its code is already on disk.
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

	// ── Step 9b: re-anchor the stored analysis ────────────────────────────
	// Applying one region shifts the line numbers of every later region and
	// changes the file's content hash. Without re-anchoring, the next region's
	// preview/apply would fail the stale-file check and force a full
	// re-analysis + AI regeneration for every remaining region (an O(N^2)
	// LLM cost for N regions). Here we re-parse the freshly written file and,
	// when every remaining region can be matched unambiguously, update the
	// stored snapshot in place so existing suggestions stay valid. When the
	// mapping is ambiguous we leave the snapshot untouched (it will read as
	// stale, which is the safe pre-existing behaviour).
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

	// ── Step 10: run validation (optional) ───────────────────────────────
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
				// Validation failure does NOT revert automatically.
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

	// Keep the sibling records consistent with the one that carried the
	// combined write: they share the same file contents and validation run.
	// Reload each sibling fresh so we never overwrite a status (e.g. Applied)
	// that the participants loop already persisted.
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

// reanchorAnalysis re-parses the file just written and, when every remaining
// conflict region can be matched unambiguously, refreshes the stored analysis
// snapshot (content hash, region line numbers, context hashes) so the other
// regions' existing suggestions remain valid. It also remaps the RegionID of
// every other pending resolution for the same file to the new region index.
//
// Returns true when the snapshot was successfully re-anchored. On false the
// snapshot is left untouched (safe: the file simply reads as stale).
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

	// Remap the RegionID of every still-actionable resolution for this file so
	// its next preview/apply targets the shifted region index. The applied
	// region's own resolution is already StatusApplied and is skipped.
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
	// ResolutionID is the opaque resolution identifier.
	ResolutionID string
	// RepositoryRoot is the current canonical repository root.
	RepositoryRoot string
	// File is the repository-relative file path.
	File string
	// PreApplyContent is the exact original file bytes captured before apply.
	// When omitted or nil, the server-side snapshot stored on the resolution is used.
	PreApplyContent []byte
	// PostApplyHash is the expected current-file hash (the result of apply).
	// When empty, the stored PostApplyContentHash on the resolution is used.
	// Rollback refuses if the file no longer matches this hash.
	PostApplyHash string
}

// Rollback restores the exact pre-apply file content for an applied resolution.
// It refuses to overwrite unrelated user edits (current file must match
// PostApplyHash). It never uses `git reset --hard`.
func Rollback(
	ctx context.Context,
	run *runstate.Run,
	req RollbackRequest,
) (resolutions.Resolution, error) {
	// ── Step 1: acquire per-resolution in-flight lock ─────────────────────
	if !run.TryBeginResolutionRevert(req.ResolutionID) {
		return resolutions.Resolution{}, &safeguard.SafeError{
			Code:    resolutions.CodeApplyInProgress,
			Message: fmt.Sprintf("an apply or rollback is already in progress for resolution %s", req.ResolutionID),
		}
	}
	defer run.EndResolutionRevert(req.ResolutionID)

	// Load resolution.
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

	// Validate repository and path.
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

	// Verify current file matches the expected post-apply hash before
	// overwriting — refuse if there are unrelated user edits or sequential changes.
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

	// Record revert_started.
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

	// Update resolution.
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
