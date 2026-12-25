package promptcontext

import (
	"fmt"
	"strings"

	"CommitIssues/internal/fileutil"
	git "CommitIssues/internal/git"
)

// ReanchorResult describes the outcome of re-anchoring a stored analysis after one conflict region was
// resolved and written to disk.
type ReanchorResult struct {
	Analysis        FileAnalysis
	MappedRegionIDs map[string]string
	OK              bool
}

func regionSignature(r git.ConflictRegion) string {
	var sb strings.Builder
	sb.WriteString(r.Ours)
	sb.WriteString("\x00")
	sb.WriteString(r.Base)
	sb.WriteString("\x00")
	sb.WriteString(r.Theirs)
	return sb.String()
}

// ReanchorAnalysis re-parses newContent (the file AFTER one region was applied) and produces an updated
// FileAnalysis that keeps the still-present conflict regions valid, so their already-generated AI
// suggestions do NOT need to be regenerated.
func ReanchorAnalysis(prev FileAnalysis, newContent []byte) ReanchorResult {
	res := ReanchorResult{Analysis: prev, MappedRegionIDs: map[string]string{}, OK: false}

	newParsed := git.ParseConflictRegions(string(newContent))
	newRegions := newParsed.Regions

	newBySig := make(map[string][]int, len(newRegions))
	for i, r := range newRegions {
		sig := regionSignature(r)
		newBySig[sig] = append(newBySig[sig], i)
	}

	mapped := make(map[string]string, len(prev.ConflictRegions))
	usedNew := make(map[int]struct{}, len(newRegions))
	unmatched := 0

	for _, old := range prev.ConflictRegions {
		candidates := newBySig[regionSignature(old)]
		var available []int
		for _, idx := range candidates {
			if _, taken := usedNew[idx]; !taken {
				available = append(available, idx)
			}
		}
		if len(available) != 1 {
			unmatched++
			continue
		}
		newIdx := available[0]
		usedNew[newIdx] = struct{}{}
		mapped[fmt.Sprintf("%d", old.Index)] = fmt.Sprintf("%d", newRegions[newIdx].Index)
	}

	if unmatched > 1 {
		return res
	}

	if len(usedNew) != len(newRegions) {
		return res
	}

	if !signatureMultisetsAgree(prev.ConflictRegions, mapped, newRegions) {
		return res
	}

	updated := prev
	updated.ConflictRegions = newRegions
	updated.ContentHash = fileutil.HashContent(newContent)
	updated.RegionContextHashes = regionHashesFor(newContent, newRegions)

	res.Analysis = updated
	res.MappedRegionIDs = mapped
	res.OK = true
	return res
}

func signatureMultisetsAgree(old []git.ConflictRegion, mapped map[string]string, newRegions []git.ConflictRegion) bool {
	oldCount := make(map[string]int)
	for _, o := range old {
		oldCount[regionSignature(o)]++
	}
	for _, n := range newRegions {
		if oldCount[regionSignature(n)] > 1 {
			return false
		}
	}

	matched := make(map[string]int)
	for _, o := range old {
		if _, ok := mapped[fmt.Sprintf("%d", o.Index)]; !ok {
			continue
		}
		matched[regionSignature(o)]++
	}
	for _, n := range newRegions {
		sig := regionSignature(n)
		if matched[sig] == 0 {
			return false
		}
		matched[sig]--
	}
	for _, count := range matched {
		if count != 0 {
			return false
		}
	}
	return true
}

func regionHashesFor(content []byte, regions []git.ConflictRegion) map[string]string {
	out := make(map[string]string, len(regions))
	if len(regions) == 0 {
		return out
	}
	allLines := strings.Split(string(content), "\n")
	if len(allLines) > 0 && allLines[len(allLines)-1] == "" {
		allLines = allLines[:len(allLines)-1]
	}
	for _, r := range regions {
		out[fmt.Sprintf("%d", r.Index)] = fileutil.RegionContextHash(allLines, r)
	}
	return out
}
