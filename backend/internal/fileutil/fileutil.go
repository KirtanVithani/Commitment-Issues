// Package fileutil provides utilities for working-tree file operations used by Phase 3: content hashing,
// region-context hashing, and atomic writes.
package fileutil

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	git "CommitIssues/internal/git"
)

const ParserVersion = "1"

const MaxFileSize = 10 * 1024 * 1024

// IsBinaryContent reports whether data appears to be binary by scanning the first 8000 bytes for null bytes
// (standard Git heuristic).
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

const RegionContextLines = 3

// RegionContextHash computes the SHA-256 hash of a conflict region's text plus up to RegionContextLines
// lines of surrounding context from the working-tree file content.
func RegionContextHash(allLines []string, region git.ConflictRegion) string {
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

// WorkingTreeFile describes the conflict markers found in a file on disk.
type WorkingTreeFile struct {
	ContentHash  string
	Regions      []git.ConflictRegion
	RegionHashes map[string]string
	Lines        int
	Binary       bool
}

// InspectFile reads a working-tree file once and locates its conflict regions.
func InspectFile(absPath string) (WorkingTreeFile, error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return WorkingTreeFile{}, fmt.Errorf("fileutil: cannot read %s: %w", absPath, err)
	}
	file := WorkingTreeFile{ContentHash: HashContent(data), RegionHashes: map[string]string{}}
	if IsBinaryContent(data) {
		file.Binary = true
		return file, nil
	}
	content := string(data)
	file.Regions = git.ParseConflictRegions(content).Regions
	file.Lines = strings.Count(content, "\n")
	if len(file.Regions) == 0 {
		return file, nil
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	for _, region := range file.Regions {
		file.RegionHashes[strconv.Itoa(region.Index)] = RegionContextHash(lines, region)
	}
	return file, nil
}

// IsWithinRoot reports whether target is inside or equal to root using path-relative semantics (supporting
// filesystem/drive roots like "/" and "C:\") and case-insensitive comparison on Windows.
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

// ResolveCanonicalPath returns the cleaned absolute path of p, resolving any symlinks along the existing
// ancestor chain so targets that do not exist yet still catch escaping symlinked parent directories.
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

// AbsFilePath returns the absolute path of a repository-relative file, verifying it stays inside repoRoot
// (including drive roots and symlinks).
func AbsFilePath(repoRoot, relFile string) (string, error) {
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

// AtomicWrite writes data to targetPath atomically using a temp file in the same directory, then renaming.
func AtomicWrite(targetPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(targetPath)
	tmp, err := os.CreateTemp(dir, ".commit-issues-tmp-*")
	if err != nil {
		return fmt.Errorf("fileutil: cannot create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()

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

// renameWindowsRetries bounds the retry loop for transient Windows sharing violations (antivirus/indexer
// briefly holding the target open).
const renameWindowsRetries = 10

const renameWindowsRetryDelay = 20 * time.Millisecond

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
	backupPath := targetPath + ".commitissues-bak"
	if backupErr := os.Rename(targetPath, backupPath); backupErr != nil {
		if !os.IsNotExist(backupErr) {
			return err
		}
		return os.Rename(tmpName, targetPath)
	}
	if renameErr := os.Rename(tmpName, targetPath); renameErr != nil {
		if restoreErr := os.Rename(backupPath, targetPath); restoreErr != nil {
			return fmt.Errorf("rename failed (%v) and restore of backup %s failed (%v); original content preserved at %s",
				renameErr, backupPath, restoreErr, backupPath)
		}
		return renameErr
	}
	_ = os.Remove(backupPath)
	return nil
}
