package cmd

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	apply "CommitIssues/internal/apply"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/runstate"
)

// regionGroup collects every actionable suggestion that targets one conflict
// region. Auto-applying one suggestion at a time silently deleted the other
// collisions in the region; grouping them lets apply.Apply write the combined
// replacement once.
type regionGroup struct {
	repoRoot    string
	file        string
	regionID    string
	suggestions []runstate.Suggestion
}

// autoApplyGroups groups all actionable suggestions by region and returns them
// in deterministic order (repo, file, region ID, then collision key).
func autoApplyGroups(run *runstate.Run) []regionGroup {
	groups := map[string]*regionGroup{}
	order := []string{}

	for _, sugg := range run.AllSuggestions() {
		if sugg.RegionID == "" {
			continue
		}
		key := sugg.Repository + "|" + sugg.File + "|" + sugg.RegionID
		if _, exists := groups[key]; !exists {
			groups[key] = &regionGroup{
				repoRoot: sugg.Repository,
				file:     sugg.File,
				regionID: sugg.RegionID,
			}
			order = append(order, key)
		}
		groups[key].suggestions = append(groups[key].suggestions, sugg)
	}

	sort.Strings(order)
	out := make([]regionGroup, 0, len(order))
	for _, key := range order {
		out = append(out, *groups[key])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].repoRoot != out[j].repoRoot {
			return out[i].repoRoot < out[j].repoRoot
		}
		if out[i].file != out[j].file {
			return out[i].file < out[j].file
		}
		ni, errI := strconv.Atoi(out[i].regionID)
		nj, errJ := strconv.Atoi(out[j].regionID)
		if errI == nil && errJ == nil && ni != nj {
			return ni < nj
		}
		return out[i].regionID < out[j].regionID
	})
	return out
}

// applyRegionGroup approves each verified sibling suggestion's resolution (or
// creates one if absent), then applies the region once through apply.Apply.
// apply.Apply recombines every sibling's replacement into the single region
// text before writing, so no collision is silently deleted.
//
// If any sibling is below threshold, failed, or unverified, the whole region
// is left untouched and counted unresolved — never partially rewritten.
func applyRegionGroup(
	ctx context.Context,
	run *runstate.Run,
	group regionGroup,
	minScore int,
) (applied bool, unresolved int, err error) {
	for _, sugg := range group.suggestions {
		if sugg.Verification == nil {
			return false, len(group.suggestions), fmt.Errorf("region %s: collision %q is unverified (status=%s)",
				group.regionID, sugg.Collision.Name, sugg.Status)
		}
		if sugg.Verification.Score < minScore {
			return false, len(group.suggestions), fmt.Errorf("region %s: collision %q below threshold (%d)",
				group.regionID, sugg.Collision.Name, sugg.Verification.Score)
		}
		if strings.TrimSpace(sugg.Resolution.SuggestedCode) == "" {
			return false, len(group.suggestions), fmt.Errorf("region %s: collision %q has empty replacement",
				group.regionID, sugg.Collision.Name)
		}
	}

	analysis, ok := run.GetAnalysis(group.repoRoot, group.file)
	if !ok {
		analysis, ok = run.FindAnalysis(group.file)
	}
	if !ok {
		return false, len(group.suggestions), fmt.Errorf("no analysis for %s", group.file)
	}

	var firstRes *resolutions.Resolution
	for _, sugg := range group.suggestions {
		var (
			res   resolutions.Resolution
			found bool
		)
		if sugg.ResolutionID != "" {
			res, found = run.GetResolution(sugg.ResolutionID)
		}
		if !found && sugg.ID != "" {
			res, found = run.FindResolutionBySuggestion(sugg.ID)
		}

		if found {
			res.Replacement = sugg.Resolution.SuggestedCode
			res.ApprovalStatus = resolutions.ApprovalApproved
			switch res.Status {
			case "", resolutions.StatusProposed, resolutions.StatusPreviewed:
				res.Status = resolutions.StatusApproved
			}
			if res.Revision == 0 {
				res.Revision = max(sugg.Revision, 1)
			}
		} else {
			rev := sugg.Revision
			if rev <= 0 {
				rev = 1
			}
			res = resolutions.Resolution{
				ID:               resolutions.NewID(),
				SuggestionID:     sugg.ID,
				RunID:            run.ID,
				Repository:       sugg.Repository,
				File:             sugg.File,
				CollisionKey:     sugg.CollisionKey,
				Revision:         rev,
				RegionID:         sugg.RegionID,
				Replacement:      sugg.Resolution.SuggestedCode,
				ContentHash:      analysis.ContentHash,
				ContextHash:      analysis.RegionContextHashes[sugg.RegionID],
				Status:           resolutions.StatusApproved,
				ApprovalStatus:   resolutions.ApprovalApproved,
				ValidationStatus: resolutions.ValidationNotRun,
				CreatedAt:        time.Now().UTC(),
			}
			for _, reg := range analysis.ConflictRegions {
				if fmt.Sprintf("%d", reg.Index) == sugg.RegionID {
					res.StartLine = reg.StartLine
					res.EndLine = reg.EndLine
					res.Base = reg.Base
					res.Ours = reg.Ours
					res.Theirs = reg.Theirs
					break
				}
			}
		}
		res = run.SaveResolution(res)
		if firstRes == nil {
			saved := res
			firstRes = &saved
		}
	}

	applyReq := apply.ApplyRequest{
		ResolutionID:        firstRes.ID,
		RepositoryRoot:      group.repoRoot,
		File:                group.file,
		SuggestionRevision:  firstRes.Revision,
		ExpectedContentHash: analysis.ContentHash,
	}
	if _, applyErr := apply.Apply(ctx, run, analysis, applyReq, nil); applyErr != nil {
		// Already-applied means an earlier sibling in this same region was
		// applied and its combined replacement already wrote every collision.
		if strings.Contains(applyErr.Error(), resolutions.StatusApplied) ||
			strings.Contains(applyErr.Error(), string(resolutions.CodeAlreadyApplied)) {
			return true, 0, nil
		}
		return false, len(group.suggestions), applyErr
	}
	return true, 0, nil
}

// countFailedSuggestions counts AI suggestions whose generation failed.
func countFailedSuggestions(run *runstate.Run) int {
	count := 0
	for _, sugg := range run.AllSuggestions() {
		if sugg.Status == runstate.StatusFailed {
			count++
		}
	}
	return count
}

// countUngroupedUnresolved counts suggestions without a RegionID that still
// require attention (manual review, below threshold, or failed) so --auto-apply
// --exit-on-failure cannot report 0 unresolved when autoApplyGroups skips them.
func countUngroupedUnresolved(run *runstate.Run) int {
	count := 0
	for _, sugg := range run.AllSuggestions() {
		if sugg.RegionID != "" {
			continue
		}
		if sugg.Status != runstate.StatusComplete {
			count++
		}
	}
	return count
}
