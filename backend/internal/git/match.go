package git

import "strings"

// MatchConflictRegion finds the conflict region that a changed symbol belongs to.
// The symbol's own line refers to one parent's version, not the working tree, so content decides first.
func MatchConflictRegion(regions []ConflictRegion, line int, ourContent, theirContent, baseContent string) (ConflictRegion, bool) {
	switch len(regions) {
	case 0:
		return ConflictRegion{}, false
	case 1:
		return regions[0], true
	}
	if region, ok := nearest(regions, line, func(r ConflictRegion) bool {
		return InsideSymbol(r, ourContent, theirContent)
	}); ok {
		return region, true
	}
	for _, r := range regions {
		if line >= r.StartLine && line <= r.EndLine {
			return r, true
		}
	}
	if region, ok := nearest(regions, line, func(r ConflictRegion) bool {
		return sharesLine(r.Ours, ourContent) || sharesLine(r.Theirs, theirContent) || sharesLine(r.Base, baseContent)
	}); ok {
		return region, true
	}
	return nearest(regions, line, func(ConflictRegion) bool { return true })
}

// InsideSymbol reports whether both sides of the region are contained in the symbol's two versions.
func InsideSymbol(r ConflictRegion, ourContent, theirContent string) bool {
	ours, theirs := strings.TrimSpace(r.Ours), strings.TrimSpace(r.Theirs)
	if ours == "" && theirs == "" {
		return false
	}
	return strings.Contains(ourContent, ours) && strings.Contains(theirContent, theirs)
}

func nearest(regions []ConflictRegion, line int, accept func(ConflictRegion) bool) (ConflictRegion, bool) {
	best, bestDistance := ConflictRegion{}, -1
	for _, r := range regions {
		if !accept(r) {
			continue
		}
		distance := line - (r.StartLine+r.EndLine)/2
		if distance < 0 {
			distance = -distance
		}
		if bestDistance < 0 || distance < bestDistance {
			best, bestDistance = r, distance
		}
	}
	return best, bestDistance >= 0
}

// sharesLine ignores punctuation-only lines: a lone brace matches every block in a file.
func sharesLine(regionText, content string) bool {
	wanted := make(map[string]struct{})
	for line := range strings.SplitSeq(content, "\n") {
		if line = strings.TrimSpace(line); isDistinctive(line) {
			wanted[line] = struct{}{}
		}
	}
	for line := range strings.SplitSeq(regionText, "\n") {
		if _, ok := wanted[strings.TrimSpace(line)]; ok {
			return true
		}
	}
	return false
}

func isDistinctive(line string) bool {
	return strings.ContainsFunc(line, func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r > 127
	})
}

// HasConflictMarkers reports leftover marker lines. With allowSeparator, a lone "=======" is
// accepted because it is also a valid Markdown heading underline.
func HasConflictMarkers(content string, allowSeparator bool) bool {
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "<<<<<<<") || strings.HasPrefix(line, ">>>>>>>") {
			return true
		}
		if !allowSeparator && line == "=======" {
			return true
		}
	}
	return false
}
