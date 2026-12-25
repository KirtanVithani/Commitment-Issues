// Package patch builds read-only unified diffs and validates proposed replacements for a single conflict
// region.
package patch

import (
	"fmt"
	"strings"

	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/fileutil"
	git "CommitIssues/internal/git"
	parser "CommitIssues/internal/parser"
	"CommitIssues/internal/resolutions"
)

var ErrInvalidPatch = &PatchError{Code: resolutions.CodeInvalidPatch, Message: "replacement cannot be safely mapped to the stored conflict region"}

var ErrStaleFile = &PatchError{Code: resolutions.CodeStaleFile, Message: "working-tree file changed since analysis; re-analyze before applying"}

var ErrAmbiguousRegion = &PatchError{Code: resolutions.CodeInvalidPatch, Message: "ambiguous or missing region match in stored analysis"}

// PatchError is a typed error carrying a stable error code.
type PatchError struct {
	Code    resolutions.ErrorCode
	Message string
}

func (e *PatchError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// PreviewResult is the outcome of a read-only patch build.
type PreviewResult struct {
	ProposedContent      string
	UnifiedDiff          string
	OriginalContent      string
	RegionIndex          int
	RequiresManualReview bool
}

// Build constructs a read-only unified diff and proposed file content for the selected conflict region of a
// resolution.
func Build(
	analysis promptcontext.FileAnalysis,
	res resolutions.Resolution,
	currentData []byte,
) (PreviewResult, error) {
	currentHash := fileutil.HashContent(currentData)
	if analysis.ContentHash != "" && currentHash != analysis.ContentHash {
		return PreviewResult{}, ErrStaleFile
	}

	region, err := findRegion(analysis.ConflictRegions, res.RegionID)
	if err != nil {
		return PreviewResult{}, err
	}

	if storedCtxHash, ok := analysis.RegionContextHashes[res.RegionID]; ok && storedCtxHash != "" {
		content := string(currentData)
		allLines := strings.Split(content, "\n")
		if len(allLines) > 0 && allLines[len(allLines)-1] == "" {
			allLines = allLines[:len(allLines)-1]
		}
		currentCtxHash := fileutil.RegionContextHash(allLines, region)
		if currentCtxHash != storedCtxHash {
			return PreviewResult{}, ErrStaleFile
		}
	}

	replacement := res.Replacement
	if !res.Exact && strings.TrimSpace(replacement) == "" {
		return PreviewResult{}, ErrInvalidPatch
	}

	originalContent := string(currentData)
	proposed, err := applyRegionReplacement(originalContent, region, replacement, res.Exact)
	if err != nil {
		return PreviewResult{}, err
	}

	origLines := strings.Split(originalContent, "\n")
	for _, other := range analysis.ConflictRegions {
		if other.Index == region.Index {
			continue
		}
		if other.StartLine >= 1 && other.EndLine <= len(origLines) {
			otherLines := origLines[other.StartLine-1 : other.EndLine]
			otherText := strings.Join(otherLines, "\n")
			if !strings.Contains(proposed, otherText) {
				return PreviewResult{}, &PatchError{
					Code:    resolutions.CodeInvalidPatch,
					Message: fmt.Sprintf("patch modified or corrupted other conflict region %d", other.Index),
				}
			}
		}
	}

	isSupported := parser.IsSupportedLanguage(res.File)
	if isSupported && !res.Exact {
		toCheck := proposed
		for _, other := range analysis.ConflictRegions {
			if other.Index == region.Index {
				continue
			}
			if other.StartLine >= 1 && other.EndLine <= len(origLines) {
				otherLines := origLines[other.StartLine-1 : other.EndLine]
				markerBlock := strings.Join(otherLines, "\n")
				toCheck = strings.Replace(toCheck, markerBlock, other.Ours, 1)
				markerBlockCRLF := strings.ReplaceAll(markerBlock, "\n", "\r\n")
				toCheck = strings.Replace(toCheck, markerBlockCRLF, other.Ours, 1)
			}
		}
		if err := parser.ParseAndCheckSyntax(res.File, []byte(toCheck)); err != nil {
			return PreviewResult{}, &PatchError{
				Code:    resolutions.CodeInvalidPatch,
				Message: fmt.Sprintf("proposed patch introduces syntax error: %v", err),
			}
		}
	}

	diff := buildUnifiedDiff(res.File, originalContent, proposed)

	return PreviewResult{
		ProposedContent:      proposed,
		UnifiedDiff:          diff,
		OriginalContent:      originalContent,
		RegionIndex:          region.Index,
		RequiresManualReview: !isSupported,
	}, nil
}

func findRegion(regions []git.ConflictRegion, regionID string) (git.ConflictRegion, error) {
	if regionID == "" {
		return git.ConflictRegion{}, ErrAmbiguousRegion
	}
	var matches []git.ConflictRegion
	for _, r := range regions {
		if fmt.Sprintf("%d", r.Index) == regionID {
			matches = append(matches, r)
		}
	}
	switch len(matches) {
	case 0:
		return git.ConflictRegion{}, ErrAmbiguousRegion
	case 1:
		return matches[0], nil
	default:
		return git.ConflictRegion{}, &PatchError{
			Code:    resolutions.CodeInvalidPatch,
			Message: fmt.Sprintf("region ID %q is ambiguous: %d matches found", regionID, len(matches)),
		}
	}
}

// BuildProposedContent splices replacement into originalContent at the given conflict region and returns
// the full resulting file content.
func BuildProposedContent(originalContent string, region git.ConflictRegion, replacement string) (string, error) {
	return applyRegionReplacement(originalContent, region, replacement, false)
}

func applyRegionReplacement(originalContent string, region git.ConflictRegion, replacement string, exact bool) (string, error) {
	if !exact {
		replacement = cleanMarkdownFences(replacement)
	}

	if git.HasConflictMarkers(replacement, exact) {
		return "", &PatchError{
			Code:    resolutions.CodeInvalidPatch,
			Message: "replacement contains unresolved conflict markers",
		}
	}

	lines := strings.Split(originalContent, "\n")
	trailingNewline := len(lines) > 0 && lines[len(lines)-1] == ""
	if trailingNewline {
		lines = lines[:len(lines)-1]
	}

	if !exact && len(lines) > region.EndLine-region.StartLine+1 {
		if strings.TrimSpace(replacement) == strings.TrimSpace(originalContent) {
			return "", &PatchError{
				Code:    resolutions.CodeInvalidPatch,
				Message: "replacement is a whole-file replacement instead of targeting the conflict region",
			}
		}
	}

	if region.StartLine < 1 || region.EndLine < region.StartLine || region.EndLine > len(lines) {
		return "", &PatchError{
			Code: resolutions.CodeInvalidPatch,
			Message: fmt.Sprintf("region [%d,%d] is out of bounds for %d-line file",
				region.StartLine, region.EndLine, len(lines)),
		}
	}

	// Verify the first line of the region still starts with the conflict opener marker so we never blindly
	// overwrite unrelated content.
	firstLine := strings.TrimSpace(lines[region.StartLine-1])
	if !strings.HasPrefix(firstLine, "<<<<<<<") {
		return "", &PatchError{
			Code:    resolutions.CodeInvalidPatch,
			Message: fmt.Sprintf("line %d no longer contains the conflict start marker", region.StartLine),
		}
	}
	lastLine := strings.TrimSpace(lines[region.EndLine-1])
	if !strings.HasPrefix(lastLine, ">>>>>>>") {
		return "", &PatchError{
			Code:    resolutions.CodeInvalidPatch,
			Message: fmt.Sprintf("line %d no longer contains the conflict end marker", region.EndLine),
		}
	}

	if !exact {
		replacement = normalizeToConflictRegion(replacement, region, lines)
	}

	prefix := lines[:region.StartLine-1]
	suffix := lines[region.EndLine:]

	var replacementLines []string
	if replacement != "" || !exact {
		replacementLines = strings.Split(replacement, "\n")
	}

	out := make([]string, 0, len(prefix)+len(replacementLines)+len(suffix))
	out = append(out, prefix...)
	out = append(out, replacementLines...)
	out = append(out, suffix...)

	result := strings.Join(out, "\n")
	if trailingNewline {
		result += "\n"
	}
	return result, nil
}

func buildUnifiedDiff(filename, original, proposed string) string {
	const context = 3
	before, after := strings.Split(original, "\n"), strings.Split(proposed, "\n")
	start := 0
	for start < len(before) && start < len(after) && before[start] == after[start] {
		start++
	}
	endBefore, endAfter := len(before), len(after)
	for endBefore > start && endAfter > start && before[endBefore-1] == after[endAfter-1] {
		endBefore--
		endAfter--
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- a/%s\n+++ b/%s\n", filename, filename)
	if start == endBefore && start == endAfter {
		return sb.String()
	}
	from, tail := max(start-context, 0), min(endBefore+context, len(before))
	if tail == len(before) && before[tail-1] == "" && tail > endBefore {
		tail--
	}
	fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", from+1, tail-from, from+1, tail-from+endAfter-endBefore)
	write := func(prefix string, lines []string) {
		for _, line := range lines {
			sb.WriteString(prefix + line + "\n")
		}
	}
	write(" ", before[from:start])
	write("-", before[start:endBefore])
	write("+", after[start:endAfter])
	write(" ", before[endBefore:tail])
	return sb.String()
}

func normalizeToConflictRegion(replacement string, region git.ConflictRegion, allLines []string) string {
	replacementLines := strings.Split(replacement, "\n")
	firstRep := firstNonEmptyLine(replacementLines)
	if firstRep < 0 {
		return replacement
	}
	if region.StartLine <= 1 {
		return replacement
	}

	lastRep := lastNonEmptyLine(replacementLines)
	if lastRep < firstRep || lastRep == firstRep {
		return replacement
	}
	firstRepLine := strings.TrimSpace(replacementLines[firstRep])
	lastRepLine := strings.TrimSpace(replacementLines[lastRep])
	if firstRepLine == "" || lastRepLine == "" {
		return replacement
	}
	beforeIdx := findLineBefore(allLines, firstRepLine, region.StartLine-1)
	afterIdx := findLineAfter(allLines, lastRepLine, region.EndLine, len(allLines))
	if beforeIdx < 0 || afterIdx < 0 {
		return replacement
	}

	inner := replacementLines[firstRep+1 : lastRep]
	inner = trimTopLevelBraces(inner)

	inner = dropEmbeddedRegion(inner, region)

	if len(inner) == 0 {
		return replacement
	}
	return strings.Join(inner, "\n")
}

func dropEmbeddedRegion(inner []string, region git.ConflictRegion) []string {
	oursLines := strings.Split(region.Ours, "\n")
	if len(oursLines) < 3 || len(inner) < len(oursLines) {
		return inner
	}
	for start := 0; start+len(oursLines) <= len(inner); start++ {
		match := true
		for i, ol := range oursLines {
			if strings.TrimSpace(inner[start+i]) != strings.TrimSpace(ol) {
				match = false
				break
			}
		}
		if match {
			out := make([]string, 0, len(inner)-len(oursLines))
			out = append(out, inner[:start]...)
			out = append(out, inner[start+len(oursLines):]...)
			return out
		}
	}
	return inner
}

func trimTopLevelBraces(inner []string) []string {
	start, end := 0, len(inner)-1
	for start <= end && strings.TrimSpace(inner[start]) == "" {
		start++
	}
	for end >= start && strings.TrimSpace(inner[end]) == "" {
		end--
	}
	if start > end {
		return inner
	}
	if strings.TrimSpace(inner[start]) == "{" {
		start++
	}
	for end >= start {
		t := strings.TrimSpace(inner[end])
		if t == "" {
			end--
			continue
		}
		if t == "}" {
			end--
			break
		}
		break
	}
	if start > end+1 {
		return inner
	}
	return inner[start : end+1]
}

func findLineBefore(lines []string, target string, maxIdx int) int {
	for i := maxIdx - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) == target {
			return i
		}
	}
	return -1
}

func findLineAfter(lines []string, target string, minIdx, maxIdx int) int {
	for i := minIdx; i < maxIdx && i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == target {
			return i
		}
	}
	return -1
}

func firstNonEmptyLine(lines []string) int {
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			return i
		}
	}
	return -1
}

func lastNonEmptyLine(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			return i
		}
	}
	return -1
}

func cleanMarkdownFences(s string) string {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "```") {
		if newlineIdx := strings.Index(trimmed, "\n"); newlineIdx != -1 {
			trimmed = trimmed[newlineIdx+1:]
		} else {
			trimmed = strings.TrimPrefix(trimmed, "```")
		}
		if idx := strings.LastIndex(trimmed, "```"); idx != -1 {
			trimmed = trimmed[:idx]
		}
		return strings.TrimRight(trimmed, " \t\r\n")
	}
	return s
}
