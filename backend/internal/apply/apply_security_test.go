package apply

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/fileutil"
	"CommitIssues/internal/git"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/runstate"
)

func TestRollback_RejectsMismatchedRepoOrFile(t *testing.T) {
	repo := t.TempDir()
	otherRepo := t.TempDir()
	content := "<<<<<<< ours\na\n=======\nb\n>>>>>>> theirs\n"
	target := filepath.Join(repo, "a.js")
	otherFile := filepath.Join(repo, "other.js")
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherFile, []byte("keep me untouched"), 0o644); err != nil {
		t.Fatal(err)
	}

	parsed := git.ParseConflictRegions(content)
	hash, rHashes, err := fileutil.RegionContextHashesForFile(target)
	if err != nil {
		t.Fatal(err)
	}
	analysis := promptcontext.FileAnalysis{
		Repository:          repo,
		File:                "a.js",
		ContentHash:         hash,
		ConflictRegions:     parsed.Regions,
		RegionContextHashes: rHashes,
	}

	run := runstate.NewRun()
	run.RegisterAnalysis(repo, analysis)
	res := run.SaveResolution(resolutions.Resolution{
		ID:             resolutions.NewID(),
		RunID:          run.ID,
		Repository:     repo,
		File:           "a.js",
		Revision:       1,
		RegionID:       "0",
		Replacement:    "merged;\n",
		ContentHash:    hash,
		ContextHash:    rHashes["0"],
		Status:         resolutions.StatusApproved,
		ApprovalStatus: resolutions.ApprovalApproved,
		CreatedAt:      time.Now().UTC(),
	})

	if _, err := Apply(context.Background(), run, analysis, ApplyRequest{
		ResolutionID:       res.ID,
		RepositoryRoot:     repo,
		File:               "a.js",
		SuggestionRevision: 1,
	}, nil); err != nil {
		t.Fatalf("apply failed: %v", err)
	}

	// Wrong file targeting a completely unrelated file in the same repo must be refused.
	if _, err := Rollback(context.Background(), run, RollbackRequest{
		ResolutionID:   res.ID,
		RepositoryRoot: repo,
		File:           "other.js",
	}); err == nil {
		t.Fatal("expected Rollback to reject mismatched File")
	}
	gotOther, _ := os.ReadFile(otherFile)
	if string(gotOther) != "keep me untouched" {
		t.Fatalf("other.js was overwritten by mismatched Rollback: %q", string(gotOther))
	}

	// Wrong repository root must also be refused.
	if _, err := Rollback(context.Background(), run, RollbackRequest{
		ResolutionID:   res.ID,
		RepositoryRoot: otherRepo,
		File:           "a.js",
	}); err == nil {
		t.Fatal("expected Rollback to reject mismatched RepositoryRoot")
	}
}
