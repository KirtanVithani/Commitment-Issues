package verification

import (
	"strings"
	"testing"

	"CommitIssues/internal/git"
)

func TestEvaluateReplacement_LargeFileWithShortFixScores100(t *testing.T) {
	var lines []string
	lines = append(lines, "package large")
	lines = append(lines, "")
	for i := 0; i < 150; i++ {
		lines = append(lines, "func helper"+string(rune('a'+(i%26)))+"() int { return 0 }")
	}
	lines = append(lines, "func target() int {")
	lines = append(lines, "\tx := 3")
	lines = append(lines, "\treturn x")
	lines = append(lines, "}")
	fullFileAfter := strings.Join(lines, "\n")

	region := git.ConflictRegion{
		Index:  0,
		Ours:   "\tx := 1",
		Theirs: "\tx := 2",
	}
	res := EvaluateReplacement("main.go", "\tx := 3", fullFileAfter, region)
	if res.Score != 100 {
		t.Fatalf("expected Score=100 for clean replacement inside large file, got %d (findings=%+v)", res.Score, res.Findings)
	}
}

func TestEvaluateReplacement_MultiRegionFileAllowsOtherUnresolvedRegions(t *testing.T) {
	fullFileAfter := strings.Join([]string{
		"package multi",
		"",
		"func Alpha() int {",
		"\treturn 3",
		"}",
		"",
		"<<<<<<< HEAD",
		"func Beta() int { return 10 }",
		"=======",
		"func Beta() int { return 20 }",
		">>>>>>> feature",
		"",
	}, "\n")

	region := git.ConflictRegion{
		Index:  0,
		Ours:   "func Alpha() int {\n\treturn 1\n}",
		Theirs: "func Alpha() int {\n\treturn 2\n}",
	}
	replacement := "func Alpha() int {\n\treturn 3\n}"

	res := EvaluateReplacement("multi.go", replacement, fullFileAfter, region)
	if res.Score != 100 || res.Status != StatusVerified {
		t.Fatalf("expected Score=100, StatusVerified when other regions remain conflicted, got score=%d status=%s findings=%+v",
			res.Score, res.Status, res.Findings)
	}
}

func TestEvaluateReplacement_DetectsMarkersInReplacement(t *testing.T) {
	region := git.ConflictRegion{
		Index:  0,
		Ours:   "func A() {}",
		Theirs: "func A() { return }",
	}
	bad := "<<<<<<< HEAD\nfunc A() {}\n>>>>>>> feature"
	res := EvaluateReplacement("a.go", bad, bad, region)
	if res.Score >= 100 {
		t.Fatalf("expected penalty when replacement contains conflict markers, got score=%d", res.Score)
	}
}
