// Package fileutil provides utilities for working-tree file operations used
// by Phase 3: content hashing, region-context hashing, and atomic writes.
package fileutil

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	git "CommitIssues/internal/git"
)

// ParserVersion is the current analysis schema version. Increment this when
// the FileAnalysis shape or the conflict parser output changes in a way that
// makes old snapshots incompatible.
const ParserVersion = "1"

// MaxFileSize is the maximum accepted file size for source code AST parsing (10 MB).
const MaxFileSize = 10 * 1024 * 1024

// IsBinaryContent reports whether data appears to be binary by scanning the
// first 8000 bytes for null bytes (standard Git heuristic).
func IsBinaryContent(data []byte) bool {
	limit := len(data)
	if limit > 8000 {
		limit = 8000
	}
	return bytes.ContainsRune(data[:limit], 0)
}

// HashContent returns the hex-encoded SHA-256 hash of data.
func HashContent(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HashFile reads the file at absPath and returns its SHA-256 hex hash.
func HashFile(absPath string) (string, error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", fmt.Errorf("fileutil: cannot hash %s: %w", absPath, err)
	}
	return HashContent(data), nil
}

// RegionContextLines is the number of lines of surrounding context included
// in the per-region context hash. Changing this value invalidates all stored
// context hashes.
const RegionContextLines = 3

// RegionContextHash computes the SHA-256 hash of a conflict region's text
// plus up to RegionContextLines lines of surrounding context from the
// working-tree file content. The hash includes the full region markers so it
// is sensitive to both the region content and its position in the file.
//
// allLines must be the working-tree file split on "\n" (no trailing empty
// element). Indices are 1-based (ConflictRegion.StartLine / EndLine).
func RegionContextHash(allLines []string, region git.ConflictRegion) string {
	// Clamp to valid 0-based slice indices.
	start := region.StartLine - 1 - RegionContextLines
	if start < 0 {
		start = 0
	}
	end := region.EndLine + RegionContextLines
	if end > len(allLines) {
		end = len(allLines)
	}

	h := sha256.New()
	for _, line := range allLines[start:end] {
		_, _ = fmt.Fprintln(h, line)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// RegionContextHashesForFile computes per-region context hashes for all
// regions in the working-tree file at absPath, keyed by fmt.Sprintf("%d",
// region.Index). It also returns the raw file content hash.
//
// Returns an empty map (not nil) when no regions are found.
func RegionContextHashesForFile(absPath string) (contentHash string, regionHashes map[string]string, err error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", nil, fmt.Errorf("fileutil: cannot read %s: %w", absPath, err)
	}
	contentHash = HashContent(data)
	content := string(data)

	parsed := git.ParseConflictRegions(content)
	regionHashes = make(map[string]string, len(parsed.Regions))

	if len(parsed.Regions) == 0 {
		return contentHash, regionHashes, nil
	}

	// Build line slice (without trailing empty element from trailing newline).
	allLines := strings.Split(content, "\n")
	if len(allLines) > 0 && allLines[len(allLines)-1] == "" {
		allLines = allLines[:len(allLines)-1]
	}

	for _, region := range parsed.Regions {
		key := fmt.Sprintf("%d", region.Index)
		regionHashes[key] = RegionContextHash(allLines, region)
	}
	return contentHash, regionHashes, nil
}

// IsWithinRoot reports whether target is inside or equal to root using
// path-relative semantics (supporting filesystem/drive roots like "/" and "C:\")
// and case-insensitive comparison on Windows.
func IsWithinRoot(root, target string) bool {
	r := filepath.Clean(root)
	t := filepath.Clean(target)
	if runtime.GOOS == "windows" {
		r = strings.ToLower(r)
		t = strings.ToLower(t)
	}
	rel, err := filepath.Rel(r, t)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

// ResolveCanonicalPath returns the cleaned absolute path of p, resolving any
// symlinks along the existing ancestor chain so targets that do not exist yet
// still catch escaping symlinked parent directories. Dangling or unreadable
// symlinks fail closed with an error.
func ResolveCanonicalPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)

	if resolved, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
		return filepath.Clean(resolved), nil
	} else if info, lErr := os.Lstat(abs); lErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("fileutil: cannot resolve symlink %q: %w", abs, evalErr)
	}

	curr := abs
	var parts []string
	for {
		parent := filepath.Dir(curr)
		if parent == curr {
			return abs, nil
		}
		parts = append(parts, filepath.Base(curr))
		if res, pErr := filepath.EvalSymlinks(parent); pErr == nil {
			out := res
			for i := len(parts) - 1; i >= 0; i-- {
				out = filepath.Join(out, parts[i])
			}
			return filepath.Clean(out), nil
		} else if info, lErr := os.Lstat(parent); lErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("fileutil: cannot resolve parent symlink %q: %w", parent, pErr)
		}
		curr = parent
	}
}

// AbsFilePath returns the absolute path of a repository-relative file,
// verifying it stays inside repoRoot (including drive roots and symlinks).
// Returns an error for path traversal, Windows drive escapes, or other unsafe paths.
func AbsFilePath(repoRoot, relFile string) (string, error) {
	// Reject obviously unsafe inputs before Join.
	if strings.ContainsAny(relFile, "\x00") {
		return "", fmt.Errorf("fileutil: file path contains NUL byte")
	}

	absRepo, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", fmt.Errorf("fileutil: cannot resolve repo root %q: %w", repoRoot, err)
	}
	absRepo = filepath.Clean(absRepo)

	joined := filepath.Join(absRepo, relFile)
	cleaned := filepath.Clean(joined)

	// Ensure the lexical path stays inside the repository root (works for "/" and "C:\").
	if !IsWithinRoot(absRepo, cleaned) {
		return "", fmt.Errorf("fileutil: path %q escapes repository root %q", relFile, absRepo)
	}

	// Ensure symlinks along repo or target cannot resolve outside the canonical root.
	canonRepo, err := ResolveCanonicalPath(absRepo)
	if err != nil {
		return "", fmt.Errorf("fileutil: cannot resolve canonical repo root %q: %w", repoRoot, err)
	}
	canonTarget, err := ResolveCanonicalPath(cleaned)
	if err != nil {
		return "", fmt.Errorf("fileutil: path %q cannot be safely resolved: %w", relFile, err)
	}
	if !IsWithinRoot(canonRepo, canonTarget) {
		return "", fmt.Errorf("fileutil: path %q escapes repository root %q via symlink", relFile, absRepo)
	}

	return cleaned, nil
}

// AtomicWrite writes data to targetPath atomically using a temp file in the
// same directory, then renaming. This ensures either the old or new content
// is visible, never a partial write.
func AtomicWrite(targetPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(targetPath)
	tmp, err := os.CreateTemp(dir, ".commit-issues-tmp-*")
	if err != nil {
		return fmt.Errorf("fileutil: cannot create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()

	// Always attempt cleanup on failure.
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fileutil: cannot write temp file %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fileutil: cannot chmod temp file %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("fileutil: cannot close temp file %s: %w", tmpName, err)
	}
	if err := renameWithFallback(tmpName, targetPath); err != nil {
		return fmt.Errorf("fileutil: cannot rename %s -> %s: %w", tmpName, targetPath, err)
	}
	success = true
	return nil
}

// renameWindowsRetries bounds the retry loop for transient Windows sharing
// violations (antivirus/indexer briefly holding the target open).
const renameWindowsRetries = 10

// renameWindowsRetryDelay is the fixed backoff between rename retries; the
// typical Defender/indexer lock clears within tens of milliseconds.
const renameWindowsRetryDelay = 20 * time.Millisecond

// renameWithFallback renames tmp onto target. On Windows, os.Rename fails
// with "Access is denied" when the target has ANY open handle — antivirus
// scanners, search indexers and editors commonly hold targets open for tens
// of milliseconds. The fallback retries briefly, then removes the locked
// target and renames into the now-free path (still atomic-in-practice for a
// writer that already opened the handle, and strictly safer than failing the
// whole apply). On non-Windows platforms this is a plain os.Rename.
func renameWithFallback(tmpName, targetPath string) error {
	err := os.Rename(tmpName, targetPath)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	for attempt := 0; attempt < renameWindowsRetries; attempt++ {
		time.Sleep(renameWindowsRetryDelay)
		if err = os.Rename(tmpName, targetPath); err == nil {
			return nil
		}
	}
	// Last resort: back up the locked target, unlink it, and rename into place.
	// The backup makes the operation recoverable: if the final rename fails
	// (antivirus still holding the directory, permissions, disk full), the
	// original file is restored instead of being permanently lost. Without
	// this, AtomicWrite's deferred tmp cleanup would delete the only copy once
	// the target had already been unlinked.
	backupPath := targetPath + ".commitissues-bak"
	if backupErr := os.Rename(targetPath, backupPath); backupErr != nil {
		if !os.IsNotExist(backupErr) {
			return err // surface the original rename failure
		}
		// Target vanished between attempts: just try the rename again.
		return os.Rename(tmpName, targetPath)
	}
	if renameErr := os.Rename(tmpName, targetPath); renameErr != nil {
		// Restore the original file so no data is lost.
		if restoreErr := os.Rename(backupPath, targetPath); restoreErr != nil {
			return fmt.Errorf("rename failed (%v) and restore of backup %s failed (%v); original content preserved at %s",
				renameErr, backupPath, restoreErr, backupPath)
		}
		return renameErr
	}
	// Success: drop the backup. A failure here is harmless (a stale .bak).
	_ = os.Remove(backupPath)
	return nil
}
