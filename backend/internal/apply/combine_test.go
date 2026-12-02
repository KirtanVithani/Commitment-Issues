package apply

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/fileutil"
	git "CommitIssues/internal/git"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/runstate"
	"CommitIssues/internal/semantic"
	"CommitIssues/internal/verification"
)

func makeConflictAnalysis(t *testing.T, repo, file, content string) promptcontext.FileAnalysis {
	t.Helper()
	parsed := git.ParseConflictRegions(content)
	if len(parsed.Regions) == 0 {
		t.Fatalf("test content parsed into zero conflict regions: %q", content)
	}
	ctxHashes := make(map[string]string)
	allLines := strings.Split(content, "\n")
	if len(allLines) > 0 && allLines[len(allLines)-1] == "" {
		allLines = allLines[:len(allLines)-1]
	}
	for _, r := range parsed.Regions {
		ctxHashes[fmt.Sprintf("%d", r.Index)] = fileutil.RegionContextHash(allLines, r)
	}
	return promptcontext.FileAnalysis{
		Repository:          repo,
		File:                file,
		ContentHash:         fileutil.HashContent([]byte(content)),
		ConflictRegions:     parsed.Regions,
		RegionContextHashes: ctxHashes,
	}
}

func newSuggestion(repo, file, key, ourContent, replacement string, regionID string) runstate.Suggestion {
	return runstate.Suggestion{
		ID:           key,
		File:         file,
		Repository:   repo,
		CollisionKey: key,
		Revision:     1,
		RegionID:     regionID,
		Collision: semantic.DiffItem{
			Type:       "COLLISION",
			Kind:       "Function",
			Name:       key,
			Line:       1,
			OurContent: ourContent,
		},
		Verification: &verification.Result{Score: 90},
		Status:       runstate.StatusComplete,
	}
}

func newResolution(sugg runstate.Suggestion, replacement string, created time.Time) resolutions.Resolution {
	return resolutions.Resolution{
		ID:             resolutions.NewID(),
		SuggestionID:   sugg.ID,
		RunID:          sugg.ID + "-run",
		Repository:     sugg.Repository,
		File:           sugg.File,
		CollisionKey:   sugg.CollisionKey,
		Revision:       1,
		RegionID:       sugg.RegionID,
		Replacement:    replacement,
		Status:         resolutions.StatusApproved,
		ApprovalStatus: resolutions.ApprovalApproved,
		CreatedAt:      created,
	}
}

func TestCombineRegionReplacementSplicesEveryCollision(t *testing.T) {
	repo := t.TempDir()
	file := "conflict.js"
	content := "<<<<<<< ours\nfunction add(a, b) {\n    return a;\n}\nfunction greet() {\n    return \"hi\";\n}\n=======\nfunction add(a, b) {\n    return a + b;\n}\nfunction greet() {\n    return \"hi\";\n}\n>>>>>>> theirs\n"
	analysis := makeConflictAnalysis(t, repo, file, content)
	run := runstate.NewRun()

	regionOurs := "function add(a, b) {\n    return a;\n}\nfunction greet() {\n    return \"hi\";\n}\n"

	sugg1 := newSuggestion(repo, file, "add",
		"function add(a, b) {\n    return a;\n}\n",
		"function add(a, b) {\n    return a + b;\n}\n", "0")
	sugg2 := newSuggestion(repo, file, "greet",
		"function greet() {\n    return \"hi\";\n}\n",
		"function greet(name) {\n    return \"hi \" + name;\n}\n", "0")
	run.SaveSuggestion(repo, sugg1)
	run.SaveSuggestion(repo, sugg2)

	now := time.Now().UTC()
	res1 := run.SaveResolution(newResolution(sugg1, "function add(a, b) {\n    return a + b;\n}\n", now))
	run.SaveResolution(newResolution(sugg2, "function greet(name) {\n    return \"hi \" + name;\n}\n", now.Add(time.Second)))

	analysis.ConflictRegions[0].Ours = regionOurs
	run.RegisterAnalysis(repo, analysis)

	combined, participants, err := CombineRegionReplacement(run, analysis, res1)
	if err != nil {
		t.Fatalf("CombineRegionReplacement() error = %v", err)
	}

	if !strings.Contains(combined, "return a + b") {
		t.Errorf("combined missing add replacement: %q", combined)
	}
	if !strings.Contains(combined, "return \"hi \" + name") {
		t.Errorf("combined missing greet replacement: %q", combined)
	}
	if strings.Contains(combined, "return a;\n}") {
		t.Errorf("combined still contains old add body: %q", combined)
	}
	if len(participants) != 2 {
		t.Errorf("expected 2 participants, got %d", len(participants))
	}
}

func TestApply_MultiCollisionRegionPreservesEveryCollision(t *testing.T) {
	content := "// header\n<<<<<<< ours\nfunction add(a, b) {\n    return a;\n}\nfunction greet() {\n    return \"hi\";\n}\n=======\nfunction add(a, b) {\n    return a + b;\n}\nfunction greet() {\n    return \"hi\";\n}\n>>>>>>> theirs\n// footer\n"
	repo, analysis := createTestRepoWithConflict(t, "multi.js", content)
	run := runstate.NewRun()

	regionOurs := "function add(a, b) {\n    return a;\n}\nfunction greet() {\n    return \"hi\";\n}\n"

	addSugg := newSuggestion(repo, "multi.js", "add",
		"function add(a, b) {\n    return a;\n}\n",
		"function add(a, b) {\n    return a + b;\n}\n", "0")
	greetSugg := newSuggestion(repo, "multi.js", "greet",
		"function greet() {\n    return \"hi\";\n}\n",
		"function greet(name) {\n    return \"hi \" + name;\n}\n", "0")
	run.SaveSuggestion(repo, addSugg)
	run.SaveSuggestion(repo, greetSugg)

	now := time.Now().UTC()
	addRes := run.SaveResolution(newResolution(addSugg,
		"function add(a, b) {\n    return a + b;\n}\n", now))
	greetRes := run.SaveResolution(newResolution(greetSugg,
		"function greet(name) {\n    return \"hi \" + name;\n}\n", now.Add(time.Second)))

	analysis.ConflictRegions[0].Ours = regionOurs
	run.RegisterAnalysis(repo, analysis)

	// Apply the add resolution; apply.Apply recombines the whole region from
	// both siblings so greet is not deleted.
	req := ApplyRequest{
		ResolutionID:        addRes.ID,
		RepositoryRoot:      repo,
		File:                "multi.js",
		SuggestionRevision:  1,
		ExpectedContentHash: analysis.ContentHash,
	}
	result, err := Apply(context.Background(), run, analysis, req, nil)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	diskBytes, err := os.ReadFile(filepath.Join(repo, "multi.js"))
	if err != nil {
		t.Fatal(err)
	}
	diskContent := string(diskBytes)
	if !strings.Contains(diskContent, "return a + b") {
		t.Errorf("disk missing add replacement: %s", diskContent)
	}
	if !strings.Contains(diskContent, "return \"hi \" + name") {
		t.Errorf("disk missing greet replacement: %s", diskContent)
	}
	if strings.Contains(diskContent, "<<<<<<<") {
		t.Errorf("disk still contains conflict markers: %s", diskContent)
	}
	if strings.Contains(diskContent, "return a;\n}") {
		t.Errorf("disk still contains old add body: %s", diskContent)
	}
	if result.PostApplyHash != fileutil.HashContent(diskBytes) {
		t.Errorf("post-apply hash mismatch")
	}

	// Both sibling resolutions must be marked applied, not just the one
	// we called Apply on.
	for _, resID := range []string{addRes.ID, greetRes.ID} {
		res, ok := run.GetResolution(resID)
		if !ok {
			t.Fatalf("resolution %s not found", resID)
		}
		if res.Status != resolutions.StatusApplied {
			t.Errorf("resolution %s status = %s, want applied", resID, res.Status)
		}
	}
}
