package promptcontext

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadReadmeContext_RejectsEscapingSymlink(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("PRIVATE_TOKEN=12345\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	readmeLink := filepath.Join(repo, "README.md")
	if err := os.Symlink(secret, readmeLink); err != nil {
		t.Skipf("symlink creation unavailable on this host: %v", err)
	}

	excerpt, _, err := LoadReadmeContext(repo, 1024)
	if err == nil && excerpt != "" {
		t.Fatalf("expected escaping README symlink to be blocked or error, got excerpt %q", excerpt)
	}
}
