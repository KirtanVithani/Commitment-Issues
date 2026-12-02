package safeguard

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVerifyRepositoryIdentity_WindowsCaseInsensitive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-specific case-insensitivity check")
	}
	dir := t.TempDir()
	upper := strings.ToUpper(dir)
	lower := strings.ToLower(dir)
	if err := VerifyRepositoryIdentity(upper, lower); err != nil {
		t.Fatalf("expected case-variant paths %q and %q to match on Windows, got: %v", upper, lower, err)
	}
}

func TestVerifyFilePath_RejectsSymlinkEscape(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(repo, "evil.txt")
	if err := os.Symlink(secret, linkPath); err != nil {
		t.Skipf("symlink creation unavailable on this host: %v", err)
	}

	if _, err := VerifyFilePath(repo, "evil.txt"); err == nil {
		t.Fatal("expected VerifyFilePath to reject symlink escaping repo")
	}
}
