package apply

import (
	"fmt"
	"sort"
	"strings"

	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/patch"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/runstate"
)

// CombineRegionReplacement builds the complete replacement text for one conflict region by merging every
// actionable resolution that targets a collision inside that region.
func CombineRegionReplacement(
	run *runstate.Run,
	analysis promptcontext.FileAnalysis,
	res resolutions.Resolution,
) (string, []resolutions.Resolution, error) {
	if res.RegionID == "" || res.CollisionKey == "" {
		return res.Replacement, []resolutions.Resolution{res}, nil
	}
	if run == nil {
		return "", nil, fmt.Errorf("apply: no run state available to combine region %s", res.RegionID)
	}

	byKey := map[string]resolutions.Resolution{}
	for _, cand := range run.ResolutionsFor(res.Repository, res.File) {
		if cand.RegionID != res.RegionID || cand.CollisionKey == "" || !actionableResolution(cand) {
			continue
		}
		if res.Revision != 0 && cand.Revision != 0 && cand.Revision != res.Revision {
			continue
		}
		prev, exists := byKey[cand.CollisionKey]
		if !exists || preferResolution(cand, prev) {
			byKey[cand.CollisionKey] = cand
		}
	}
	byKey[res.CollisionKey] = res

	if len(byKey) <= 1 {
		return res.Replacement, []resolutions.Resolution{res}, nil
	}

	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	regionOurs := res.Ours
	if regionOurs == "" {
		for _, region := range analysis.ConflictRegions {
			if fmt.Sprintf("%d", region.Index) == res.RegionID {
				regionOurs = region.Ours
				break
			}
		}
	}
	if regionOurs == "" {
		return "", nil, fmt.Errorf("apply: region %s has no stored ours content", res.RegionID)
	}

	// With multiple collisions in one region every sibling must be mappable to its original ours text;
	// otherwise combining would silently drop a collision.
	edits := make([]patch.ReplacementEdit, 0, len(keys))
	participants := make([]resolutions.Resolution, 0, len(keys))
	for _, key := range keys {
		cand := byKey[key]
		sugg, found := run.FindSuggestion(res.Repository, res.File, key)
		if !found || strings.TrimSpace(sugg.Collision.OurContent) == "" {
			return "", nil, fmt.Errorf("apply: cannot locate collision %q in region %s; refusing to combine without suggestion metadata", key, res.RegionID)
		}
		if strings.TrimSpace(cand.Replacement) == "" {
			return "", nil, fmt.Errorf("apply: resolution %s has an empty replacement", cand.ID)
		}
		edits = append(edits, patch.ReplacementEdit{
			Old:  sugg.Collision.OurContent,
			New:  cand.Replacement,
			Line: sugg.Collision.Line,
		})
		participants = append(participants, cand)
	}

	combined, err := patch.SpliceReplacements(regionOurs, edits)
	if err != nil {
		return "", nil, fmt.Errorf("apply: combine region %s: %w", res.RegionID, err)
	}
	return combined, participants, nil
}

func actionableResolution(res resolutions.Resolution) bool {
	switch res.Status {
	case resolutions.StatusApplied,
		resolutions.StatusReverted,
		resolutions.StatusStale,
		resolutions.StatusFailed,
		resolutions.StatusValidationFailed:
		return false
	default:
		return true
	}
}

func preferResolution(a, b resolutions.Resolution) bool {
	if a.Revision != b.Revision {
		return a.Revision > b.Revision
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ID > b.ID
}
