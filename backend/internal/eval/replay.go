package eval

import (
	"context"
	"strings"
)

// ReplayCase is one historical conflict extracted from a real repository
// merge commit. All three versions are stored as raw source text.
// The HumanResult is the actual resolution committed by the developer.
type ReplayCase struct {
	Repo          string `json:"repo"`
	CommitSHA     string `json:"commit_sha"`
	File          string `json:"file"`
	Language      string `json:"language"`
	BaseContent   string `json:"base"`
	OursContent   string `json:"ours"`
	TheirsContent string `json:"theirs"`
	HumanResult   string `json:"human_result"`
}

// ReplayResult is the pipeline's output compared to the human resolution.
type ReplayResult struct {
	Case              ReplayCase
	CIResolution      string
	VerificationScore int
	ExactMatch        bool // normalized line comparison
	SyntaxValid       bool
	MarkerFree        bool // no <<<<<<< markers in output
	DiffLines         int  // number of lines that differ from human result
}

// NormalizeSource normalizes source code for comparison by trimming trailing
// whitespace from each line and collapsing consecutive blank lines.
func NormalizeSource(s string) string {
	lines := strings.Split(s, "\n")
	var out []string
	prevBlank := false
	for _, l := range lines {
		trimmed := strings.TrimRight(l, " \t\r")
		isBlank := trimmed == ""
		if isBlank && prevBlank {
			continue
		}
		out = append(out, trimmed)
		prevBlank = isBlank
	}
	// Trim trailing blank lines
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// CountDiffLines returns the number of lines that differ between two
// normalized source strings using a simple line-set comparison.
func CountDiffLines(a, b string) int {
	aLines := strings.Split(NormalizeSource(a), "\n")
	bLines := strings.Split(NormalizeSource(b), "\n")
	maxLen := len(aLines)
	if len(bLines) > maxLen {
		maxLen = len(bLines)
	}
	diff := 0
	for i := 0; i < maxLen; i++ {
		al, bl := "", ""
		if i < len(aLines) {
			al = aLines[i]
		}
		if i < len(bLines) {
			bl = bLines[i]
		}
		if al != bl {
			diff++
		}
	}
	return diff
}

// RunReplayBenchmark runs the CI pipeline against all replay cases and
// returns metrics. It is intentionally not wired to the AI yet — this
// scaffolding establishes the data types and normalization helpers used
// by the benchmark script.
func RunReplayBenchmark(_ context.Context, cases []ReplayCase) []ReplayResult {
	results := make([]ReplayResult, 0, len(cases))
	for _, c := range cases {
		result := ReplayResult{
			Case:         c,
			CIResolution: "", // filled by benchmark runner when AI is wired
			MarkerFree:   true,
			SyntaxValid:  true,
			ExactMatch:   false,
			DiffLines:    CountDiffLines("", c.HumanResult),
		}
		results = append(results, result)
	}
	return results
}
