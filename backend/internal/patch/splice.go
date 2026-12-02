package patch

import (
	"fmt"
	"sort"
	"strings"
)

// ReplacementEdit is one exact-text replacement inside a larger block of
// source. Old is the original text that must be located; New replaces it. Line
// is a 1-based hint used to disambiguate Old when the same text occurs more
// than once.
type ReplacementEdit struct {
	Old  string
	New  string
	Line int
}

// ErrSplice is returned when one or more edits cannot be applied safely.
var ErrSplice = fmt.Errorf("patch: replacement cannot be safely spliced")

// SpliceReplacements applies every edit to original and returns the combined
// result. It never guesses: when an edit's Old text cannot be located, or two
// edits partially overlap, it returns an error instead of writing a partial
// result.
//
// Fully nested edits are dropped rather than reported as overlaps: when one
// AI replacement already covers an enclosing symbol (e.g. a function that
// contains a colliding variable), the enclosing replacement is the complete
// one and the nested edit is redundant.
func SpliceReplacements(original string, edits []ReplacementEdit) (string, error) {
	if len(edits) == 0 {
		return original, nil
	}

	type span struct {
		start int
		end   int
		text  string
	}

	spans := make([]span, 0, len(edits))
	for _, edit := range edits {
		if strings.TrimSpace(edit.Old) == "" {
			return "", fmt.Errorf("%w: empty replacement target", ErrSplice)
		}
		idx, matched := locateOccurrence(original, edit.Old, edit.Line)
		if idx < 0 {
			return "", fmt.Errorf("%w: cannot locate %q", ErrSplice, summarize(edit.Old))
		}
		spans = append(spans, span{start: idx, end: idx + len(matched), text: edit.New})
	}

	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end > spans[j].end
	})

	kept := make([]span, 0, len(spans))
	for _, s := range spans {
		if len(kept) == 0 {
			kept = append(kept, s)
			continue
		}
		prev := kept[len(kept)-1]
		if s.start < prev.end {
			if s.end <= prev.end {
				// Fully nested inside the previous replacement; the enclosing
				// replacement supersedes it.
				continue
			}
			return "", fmt.Errorf("%w: replacements overlap at byte %d", ErrSplice, s.start)
		}
		kept = append(kept, s)
	}

	var b strings.Builder
	pos := 0
	for _, s := range kept {
		b.WriteString(original[pos:s.start])
		b.WriteString(s.text)
		pos = s.end
	}
	b.WriteString(original[pos:])
	return b.String(), nil
}

// locateOccurrence returns the byte offset and the exact matched text of old
// inside original. The line hint selects the occurrence whose 1-based start
// line is closest to it; without a hint the first occurrence is used.
//
// A single trailing-newline mismatch is tolerated because parser node content
// and conflict-region content often disagree about the final newline. CRLF
// files are matched against a CRLF variant of the needle.
func locateOccurrence(original, old string, lineHint int) (int, string) {
	for _, needle := range needleVariants(original, old) {
		if idx := closestOccurrence(original, needle, lineHint); idx >= 0 {
			return idx, needle
		}
	}
	return -1, ""
}

func needleVariants(original, old string) []string {
	variants := []string{old}
	if strings.HasSuffix(old, "\n") {
		variants = append(variants, strings.TrimSuffix(old, "\n"))
	} else {
		variants = append(variants, old+"\n")
	}
	if strings.Contains(original, "\r\n") && !strings.Contains(old, "\r\n") {
		base := len(variants)
		for i := 0; i < base; i++ {
			v := variants[i]
			variants = append(variants, strings.ReplaceAll(v, "\n", "\r\n"))
		}
	}
	return variants
}

func closestOccurrence(haystack, needle string, lineHint int) int {
	first := -1
	best := -1
	bestDist := 0
	for offset := 0; offset <= len(haystack)-len(needle); {
		rel := strings.Index(haystack[offset:], needle)
		if rel < 0 {
			break
		}
		idx := offset + rel
		if first < 0 {
			first = idx
		}
		if lineHint > 0 {
			line := strings.Count(haystack[:idx], "\n") + 1
			dist := line - lineHint
			if dist < 0 {
				dist = -dist
			}
			if best < 0 || dist < bestDist {
				best = idx
				bestDist = dist
			}
		}
		offset = idx + 1
	}
	if lineHint > 0 && best >= 0 {
		return best
	}
	return first
}

func summarize(s string) string {
	s = strings.TrimSpace(s)
	line := s
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if len(line) > 60 {
		line = line[:57] + "..."
	}
	return line
}
