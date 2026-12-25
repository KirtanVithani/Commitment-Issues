// Package verification computes an objective, deterministic Local Verification Score (0-100) for a proposed
// conflict resolution.
package verification

import (
	"fmt"
	"strings"

	git "CommitIssues/internal/git"
	parser "CommitIssues/internal/parser"
)

const (
	StatusVerified       = "verified"
	StatusNeedsReview    = "needs_review"
	StatusUnconfigurable = "unconfigurable"
)

// Result is the deterministic verification verdict for one replacement.
type Result struct {
	Score    int       `json:"score"`
	Status   string    `json:"status"`
	Findings []Finding `json:"findings,omitempty"`
}

// Finding is one failed local verification check.
type Finding struct {
	Check   string `json:"check"`
	Weight  int    `json:"weight"`
	Details string `json:"details,omitempty"`
}

// Evaluate computes the Local Verification Score for proposed replacement of a single conflict region.
func Evaluate(file, proposed string, region git.ConflictRegion) Result {
	return EvaluateReplacement(file, proposed, proposed, region)
}

func EvaluateReplacement(file, replacement, fullFileAfter string, region git.ConflictRegion) Result {
	findings := make([]Finding, 0, 4)
	score := 100

	if hasConflictMarkers(strings.TrimSpace(replacement)) {
		score -= 15
		findings = append(findings, Finding{Check: "markers", Weight: 15, Details: "proposed content still contains conflict markers"})
	}

	if parser.IsSupportedLanguage(file) {
		syntaxInput := syntaxCheckInput(replacement, fullFileAfter)
		if err := parser.ParseAndCheckSyntax(file, []byte(syntaxInput)); err != nil {
			score -= 35
			findings = append(findings, Finding{Check: "syntax", Weight: 35, Details: err.Error()})
		}
	}

	if w, details := sanityExcess(region, replacement); w > 0 {
		score -= w
		findings = append(findings, Finding{Check: "sanity", Weight: w, Details: details})
	}

	if w, details := preservationLoss(region, replacement); w > 0 {
		score -= w
		findings = append(findings, Finding{Check: "preservation", Weight: w, Details: details})
	}

	if score < 0 {
		score = 0
	}
	status := StatusVerified
	if score < 70 {
		status = StatusNeedsReview
	}
	return Result{Score: score, Status: status, Findings: findings}
}

func syntaxCheckInput(replacement, fullFileAfter string) string {
	if !hasConflictMarkers(fullFileAfter) || hasConflictMarkers(replacement) || fullFileAfter == replacement {
		return fullFileAfter
	}
	parsed := git.ParseConflictRegions(fullFileAfter)
	if len(parsed.Regions) == 0 {
		return fullFileAfter
	}
	lines := strings.Split(fullFileAfter, "\n")
	out := make([]string, 0, len(lines))
	idx := 0
	for _, r := range parsed.Regions {
		for idx < r.StartLine-1 && idx < len(lines) {
			out = append(out, lines[idx])
			idx++
		}
		oursTrimmed := strings.TrimSuffix(r.Ours, "\n")
		if oursTrimmed != "" {
			out = append(out, strings.Split(oursTrimmed, "\n")...)
		}
		if r.EndLine > idx {
			idx = r.EndLine
		}
	}
	for idx < len(lines) {
		out = append(out, lines[idx])
		idx++
	}
	return strings.Join(out, "\n")
}

func hasConflictMarkers(content string) bool { return git.HasConflictMarkers(content, false) }

func sanityExcess(region git.ConflictRegion, fullFileAfter string) (int, string) {
	ours, theirs := len(strings.TrimSpace(region.Ours)), len(strings.TrimSpace(region.Theirs))
	proposed := len(strings.TrimSpace(fullFileAfter))
	replacementIsRegion := strings.TrimSpace(region.Ours) != "" || strings.TrimSpace(region.Theirs) != ""
	if !replacementIsRegion {
		return 0, ""
	}
	if proposed == 0 {
		return 20, "replacement is empty"
	}
	smallestSide := ours
	if theirs < smallestSide {
		smallestSide = theirs
	}
	if smallestSide >= 60 && proposed < smallestSide/3 {
		return 10, fmt.Sprintf("replacement is %d bytes, far below the conflicted content sizes (%d/%d)", proposed, ours, theirs)
	}
	largest := ours
	if theirs > largest {
		largest = theirs
	}
	if largest > 0 && proposed > largest*10 {
		return 10, fmt.Sprintf("replacement is %d bytes, far larger than the conflicted content sizes (%d/%d)", proposed, ours, theirs)
	}
	return 0, ""
}

func preservationLoss(region git.ConflictRegion, fullFileAfter string) (int, string) {
	ours := countNonBlankLines(region.Ours)
	theirs := countNonBlankLines(region.Theirs)
	proposed := countNonBlankLines(fullFileAfter)
	expectedMin := ours
	if theirs < expectedMin {
		expectedMin = theirs
	}
	if expectedMin > 2 && proposed*3 < expectedMin {
		return 15, fmt.Sprintf("replacement keeps %d of ~%d content lines — likely truncated or discarded", proposed, expectedMin)
	}
	return 0, ""
}

func countNonBlankLines(text string) int {
	n := 0
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}
