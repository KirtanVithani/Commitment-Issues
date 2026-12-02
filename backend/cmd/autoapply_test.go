package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"CommitIssues/internal/ai"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/fileutil"
	"CommitIssues/internal/git"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/runstate"
	"CommitIssues/internal/semantic"
	"CommitIssues/internal/verification"
)

func seedAutoApplyRepo(t *testing.T, relFile, content string) (string, string, promptcontext.FileAnalysis) {
	t.Helper()
	repoRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoRoot, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	absFile := filepath.Join(repoRoot, filepath.FromSlash(relFile))
	if err := os.MkdirAll(filepath.Dir(absFile), 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}
	if err := os.WriteFile(absFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	parsed := git.ParseConflictRegions(content)
	contentHash, regionHashes, err := fileutil.RegionContextHashesForFile(absFile)
	if err != nil {
		t.Fatalf("RegionContextHashesForFile: %v", err)
	}
	analysis := promptcontext.FileAnalysis{
		Repository:          repoRoot,
		File:                relFile,
		ContentHash:         contentHash,
		ConflictRegions:     parsed.Regions,
		RegionContextHashes: regionHashes,
	}
	return repoRoot, absFile, analysis
}

func seedSuggestionAndResolution(
	run *runstate.Run,
	repoRoot, relFile string,
	analysis promptcontext.FileAnalysis,
	regionIdx int,
	collisionName, collisionKey, ourContent, suggestedCode string,
	score int,
) (runstate.Suggestion, resolutions.Resolution) {
	regionID := fmt.Sprintf("%d", regionIdx)
	suggID := fmt.Sprintf("%s|%s", relFile, collisionKey)
	res := resolutions.Resolution{
		ID:               resolutions.NewID(),
		SuggestionID:     suggID,
		RunID:            run.ID,
		Repository:       repoRoot,
		File:             relFile,
		CollisionKey:     collisionKey,
		Revision:         1,
		RegionID:         regionID,
		Replacement:      suggestedCode,
		ContentHash:      analysis.ContentHash,
		ContextHash:      analysis.RegionContextHashes[regionID],
		Status:           resolutions.StatusProposed,
		ApprovalStatus:   resolutions.ApprovalNone,
		ValidationStatus: resolutions.ValidationNotRun,
		CreatedAt:        time.Now().UTC(),
	}
	for _, reg := range analysis.ConflictRegions {
		if reg.Index == regionIdx {
			res.StartLine = reg.StartLine
			res.EndLine = reg.EndLine
			res.Base = reg.Base
			res.Ours = reg.Ours
			res.Theirs = reg.Theirs
			break
		}
	}
	res = run.SaveResolution(res)

	sugg := runstate.Suggestion{
		ID:           suggID,
		Repository:   repoRoot,
		File:         relFile,
		CollisionKey: collisionKey,
		Revision:     1,
		RegionID:     regionID,
		ResolutionID: res.ID,
		Status:       runstate.StatusComplete,
		Collision: semantic.DiffItem{
			Type:       "both_modified",
			Kind:       "function",
			Name:       collisionName,
			OurContent: ourContent,
		},
		Resolution: ai.AIResolutionResponse{
			SuggestedCode: suggestedCode,
			Confidence:    score,
		},
		Verification: &verification.Result{
			Score: score,
		},
	}
	run.SaveSuggestion(repoRoot, sugg)
	return sugg, res
}

func TestApplyRegionGroup_NilVerificationDoesNotPanic(t *testing.T) {
	run := runstate.NewRun()
	group := regionGroup{
		repoRoot: "/tmp/repo",
		file:     "main.go",
		regionID: "0",
		suggestions: []runstate.Suggestion{
			{
				File:   "main.go",
				Status: runstate.StatusFailed,
				Collision: semantic.DiffItem{
					Name: "BrokenFunc",
				},
				Verification: nil,
			},
		},
	}

	applied, unresolved, err := applyRegionGroup(context.Background(), run, group, 85)
	if applied {
		t.Fatal("expected applied=false when verification is nil")
	}
	if unresolved != 1 {
		t.Fatalf("expected unresolved=1, got %d", unresolved)
	}
	if err == nil {
		t.Fatal("expected error when verification is nil")
	}
}

func TestAutoApplyGroups_MultiRegionSequential(t *testing.T) {
	content := strings.Join([]string{
		"package demo",
		"",
		"<<<<<<< HEAD",
		"func Alpha() int { return 1 }",
		"=======",
		"func Alpha() int { return 2 }",
		">>>>>>> feature",
		"",
		"// middle divider line",
		"",
		"<<<<<<< HEAD",
		"func Beta() string { return \"a\" }",
		"=======",
		"func Beta() string { return \"b\" }",
		">>>>>>> feature",
		"",
	}, "\n")

	repoRoot, absFile, analysis := seedAutoApplyRepo(t, "multi.go", content)
	run := runstate.NewRun()
	run.RegisterAnalysis(repoRoot, analysis)

	seedSuggestionAndResolution(run, repoRoot, "multi.go", analysis, 0, "Alpha", "func:Alpha", "func Alpha() int { return 1 }", "func Alpha() int { return 3 }", 95)
	seedSuggestionAndResolution(run, repoRoot, "multi.go", analysis, 1, "Beta", "func:Beta", "func Beta() string { return \"a\" }", "func Beta() string { return \"ab\" }", 95)

	groups := autoApplyGroups(run)
	if len(groups) != 2 {
		t.Fatalf("expected 2 region groups, got %d", len(groups))
	}

	for _, g := range groups {
		applied, unresolved, err := applyRegionGroup(context.Background(), run, g, 85)
		if err != nil {
			t.Fatalf("applyRegionGroup(%s) unexpected error: %v", g.regionID, err)
		}
		if !applied || unresolved != 0 {
			t.Fatalf("applyRegionGroup(%s) = (applied=%v, unresolved=%d), want (true, 0)", g.regionID, applied, unresolved)
		}
	}

	afterBytes, err := os.ReadFile(absFile)
	if err != nil {
		t.Fatalf("read after file: %v", err)
	}
	after := string(afterBytes)
	if strings.Contains(after, "<<<<<<<") || strings.Contains(after, "=======") || strings.Contains(after, ">>>>>>>") {
		t.Fatalf("expected no remaining conflict markers, got:\n%s", after)
	}
	if !strings.Contains(after, "return 3") || !strings.Contains(after, `return "ab"`) {
		t.Fatalf("expected both resolved bodies in file, got:\n%s", after)
	}

	allRes := run.AllResolutions()
	if len(allRes) != 2 {
		t.Fatalf("expected 2 resolutions without duplicates, got %d", len(allRes))
	}
	for _, res := range allRes {
		if res.Status != resolutions.StatusApplied {
			t.Fatalf("expected resolution %s status=%s, want %s", res.ID, res.Status, resolutions.StatusApplied)
		}
	}
}

func TestAutoApplyGroups_NumericRegionOrder(t *testing.T) {
	run := runstate.NewRun()
	for _, regID := range []string{"10", "2", "1"} {
		run.SaveSuggestion("/repo", runstate.Suggestion{
			Repository:   "/repo",
			File:         "a.go",
			RegionID:     regID,
			CollisionKey: "k:" + regID,
		})
	}
	groups := autoApplyGroups(run)
	if len(groups) != 3 {
		t.Fatalf("expected 3 groups, got %d", len(groups))
	}
	want := []string{"1", "2", "10"}
	for i, w := range want {
		if groups[i].regionID != w {
			t.Fatalf("group[%d].regionID = %q, want %q", i, groups[i].regionID, w)
		}
	}
}

func TestApplyRegionGroup_ReusesMultiCollisionResolutionsWithoutDuplicates(t *testing.T) {
	content := strings.Join([]string{
		"package demo",
		"",
		"<<<<<<< HEAD",
		"func One() int { return 1 }",
		"func Two() int { return 2 }",
		"=======",
		"func One() int { return 10 }",
		"func Two() int { return 20 }",
		">>>>>>> feature",
		"",
	}, "\n")

	repoRoot, absFile, analysis := seedAutoApplyRepo(t, "pair.go", content)
	run := runstate.NewRun()
	run.RegisterAnalysis(repoRoot, analysis)

	seedSuggestionAndResolution(run, repoRoot, "pair.go", analysis, 0, "One", "func:One", "func One() int { return 1 }", "func One() int { return 11 }", 95)
	seedSuggestionAndResolution(run, repoRoot, "pair.go", analysis, 0, "Two", "func:Two", "func Two() int { return 2 }", "func Two() int { return 22 }", 95)

	groups := autoApplyGroups(run)
	if len(groups) != 1 {
		t.Fatalf("expected 1 group, got %d", len(groups))
	}
	applied, unresolved, err := applyRegionGroup(context.Background(), run, groups[0], 85)
	if err != nil {
		t.Fatalf("applyRegionGroup unexpected error: %v", err)
	}
	if !applied || unresolved != 0 {
		t.Fatalf("expected applied=true, unresolved=0; got (%v, %d)", applied, unresolved)
	}

	afterBytes, err := os.ReadFile(absFile)
	if err != nil {
		t.Fatalf("read after: %v", err)
	}
	after := string(afterBytes)
	if !strings.Contains(after, "return 11") || !strings.Contains(after, "return 22") {
		t.Fatalf("expected both combined sibling functions on disk, got:\n%s", after)
	}
	if len(run.AllResolutions()) != 2 {
		t.Fatalf("expected 2 resolutions without duplicates, got %d", len(run.AllResolutions()))
	}
}

func TestCountFailedAndUngroupedSuggestions(t *testing.T) {
	run := runstate.NewRun()
	run.SaveSuggestion("/repo", runstate.Suggestion{
		File:         "a.go",
		CollisionKey: "k1",
		Status:       runstate.StatusFailed,
	})
	run.SaveSuggestion("/repo", runstate.Suggestion{
		File:         "a.go",
		CollisionKey: "k2",
		Status:       runstate.StatusManualReview,
	})
	run.SaveSuggestion("/repo", runstate.Suggestion{
		File:         "a.go",
		CollisionKey: "k3",
		RegionID:     "0",
		Status:       runstate.StatusComplete,
	})

	if got := countFailedSuggestions(run); got != 1 {
		t.Fatalf("countFailedSuggestions = %d, want 1", got)
	}
	if got := countUngroupedUnresolved(run); got != 2 {
		t.Fatalf("countUngroupedUnresolved = %d, want 2", got)
	}
}
