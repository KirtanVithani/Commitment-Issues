package fileutil

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAbsFilePath_RootDirectoryBoundary(t *testing.T) {
	root := "/"
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(t.TempDir())
		if vol == "" {
			vol = "C:"
		}
		root = vol + `\`
	}

	got, err := AbsFilePath(root, filepath.Join("sub", "file.go"))
	if err != nil {
		t.Fatalf("expected valid path under root %q, got error: %v", root, err)
	}
	wantPrefix := strings.TrimSuffix(root, string(filepath.Separator)) + string(filepath.Separator)
	if !strings.HasPrefix(strings.ToLower(got), strings.ToLower(wantPrefix)) {
		t.Fatalf("got %q, expected prefix %q", got, wantPrefix)
	}

	if _, err := AbsFilePath(root, filepath.Join("..", "escape.txt")); err == nil {
		// Note: cleaning ../ at filesystem root clamps to /escape.txt, which
		// would still be inside root ONLY for "/", whereas ".." at repo subdirs escapes.
	}
}

func TestAbsFilePath_RejectsSymlinkEscape(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	linkPath := filepath.Join(repo, "leak.txt")
	if err := os.Symlink(secret, linkPath); err != nil {
		t.Skipf("symlink creation unavailable on this host: %v", err)
	}

	if _, err := AbsFilePath(repo, "leak.txt"); err == nil {
		t.Fatal("expected symlink escaping repo root to be rejected")
	}

	// Non-existent child beneath an escaping directory symlink must also fail.
	outsideDir := filepath.Join(outside, "dir")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(repo, "linkeddir")
	if err := os.Symlink(outsideDir, dirLink); err != nil {
		t.Skipf("dir symlink creation unavailable: %v", err)
	}
	if _, err := AbsFilePath(repo, filepath.Join("linkeddir", "future.go")); err == nil {
		t.Fatal("expected path through escaping directory symlink to be rejected")
	}
}
