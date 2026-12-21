package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindGitRepositoryRoots_SupportsWorktreeDotGitFile(t *testing.T) {
	parent := t.TempDir()
	wt := filepath.Join(parent, "wt-feature")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	dotGitFile := filepath.Join(wt, ".git")
	if err := os.WriteFile(dotGitFile, []byte("gitdir: /some/main/.git/worktrees/wt-feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	roots, err := FindGitRepositoryRoots(context.Background(), parent)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(roots) != 1 || roots[0] != wt {
		t.Fatalf("expected [%s], got %v", wt, roots)
	}

	// Direct call on worktree root itself must also discover wt.
	directRoots, err := FindGitRepositoryRoots(context.Background(), wt)
	if err != nil {
		t.Fatalf("unexpected error on direct root: %v", err)
	}
	if len(directRoots) != 1 || directRoots[0] != wt {
		t.Fatalf("expected direct [%s], got %v", wt, directRoots)
	}
}

func TestExtractConflictVersions_NormalizesBackslashes(t *testing.T) {
	dir := initRepo(t)
	subDir := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	relSlash := "pkg/file.go"
	absFile := filepath.Join(dir, "pkg", "file.go")

	writeFile(t, absFile, "package pkg\nfunc X() int { return 1 }\n")
	runGit(t, dir, "add", relSlash)
	runGit(t, dir, "commit", "-m", "base")

	runGit(t, dir, "checkout", "-b", "feature")
	writeFile(t, absFile, "package pkg\nfunc X() int { return 2 }\n")
	runGit(t, dir, "commit", "-am", "theirs")

	runGit(t, dir, "checkout", "-")
	writeFile(t, absFile, "package pkg\nfunc X() int { return 3 }\n")
	runGit(t, dir, "commit", "-am", "ours")

	// Merging feature causes an index unmerged conflict on "pkg/file.go".
	runGitAllowFail(t, dir, "merge", "feature")

	// Pass backslash path (Windows caller style).
	data, err := ExtractConflictVersions(context.Background(), dir, `pkg\file.go`)
	if err != nil {
		t.Fatalf("unexpected error with backslash path: %v", err)
	}
	if data.Source != SourceStaged {
		t.Fatalf("expected staged git Source=%q (backslash normalized to match git index), got %q", SourceStaged, data.Source)
	}
	if data.OurVersion == "" || data.TheirVersion == "" || data.BaseVersion == "" {
		t.Fatalf("expected base/ours/theirs populated, got %+v", data)
	}

	// Inline fallback must also resolve backslash-separated paths cleanly.
	inlineDir := t.TempDir()
	inlineFile := filepath.Join(inlineDir, "pkg", "inline.go")
	writeFile(t, inlineFile, "<<<<<<< ours\nreturn 1\n=======\nreturn 2\n>>>>>>> theirs\n")
	inlineData, err := ExtractConflictVersions(context.Background(), inlineDir, `pkg\inline.go`)
	if err != nil {
		t.Fatalf("unexpected inline backslash error: %v", err)
	}
	if inlineData.Source != SourceInline || inlineData.FileName != "pkg/inline.go" {
		t.Fatalf("expected inline source & forward-slash filename, got %+v", inlineData)
	}
}

func runGitAllowFail(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	_ = cmd.Run()
}

func TestCompare_RejectsLeadingDashRefsAndPaths(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	outFile := filepath.Join(t.TempDir(), "should-not-exist.txt")

	assertRejected := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: expected error for leading-dash argument, got nil", name)
		}
		if !strings.Contains(err.Error(), "cannot start with '-'") {
			t.Fatalf("%s: expected explicit validation error before executing git, got: %v", name, err)
		}
	}

	_, err := ResolveRef(ctx, dir, "--upload-pack=evil")
	assertRejected("ResolveRef", err)
	_, err = FindMergeBase(ctx, dir, "-n", "HEAD")
	assertRejected("FindMergeBase ref1", err)
	_, err = FindMergeBase(ctx, dir, "HEAD", "--all")
	assertRejected("FindMergeBase ref2", err)
	_, err = ListCommitFiles(ctx, dir, "--full-name")
	assertRejected("ListCommitFiles", err)
	_, err = DiffTrees(ctx, dir, "--output="+outFile, "HEAD")
	assertRejected("DiffTrees", err)
	if _, statErr := os.Stat(outFile); !os.IsNotExist(statErr) {
		t.Fatalf("expected %s never to be created by git diff --output", outFile)
	}
	_, err = ShowFileAtCommit(ctx, dir, "HEAD", "-evil.txt")
	assertRejected("ShowFileAtCommit", err)
	_, err = FileHashAtCommit(ctx, dir, "HEAD", "-evil.txt")
	assertRejected("FileHashAtCommit", err)
	_, err = DetectRenames(ctx, dir, "--no-renames", "HEAD")
	assertRejected("DetectRenames", err)
	_, _, err = CheckRepositoriesSharedHistory(ctx, dir, dir, "--all", "HEAD")
	assertRejected("CheckRepositoriesSharedHistory", err)
	_, err = ExtractConflictVersions(ctx, dir, "-evil.txt")
	assertRejected("ExtractConflictVersions", err)
}

func TestConflictedFileExtensions_IncludesCommonLanguages(t *testing.T) {
	for _, ext := range []string{".rs", ".kt", ".swift", ".yaml", ".yml", ".toml", ".sh", ".hpp", ".h", ".vue", ".sql"} {
		if _, ok := conflictedFileExtensions[ext]; !ok {
			t.Errorf("conflictedFileExtensions missing %q", ext)
		}
	}
}
