package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
)

var skippedDirs = map[string]bool{
	".git": true, "node_modules": true, "dist": true, "build": true, ".next": true, "vendor": true,
}

// FindGitRepositoryRoots returns every repository at or below rootDir, or the one containing it.
func FindGitRepositoryRoots(ctx context.Context, rootDir string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var (
		mu       sync.Mutex
		roots    []string
		firstErr error
		wg       sync.WaitGroup
		slots    = make(chan struct{}, runtime.NumCPU()*2)
	)
	fail := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if firstErr == nil {
			firstErr = err
		}
	}
	var visit func(dir string)
	visit = func(dir string) {
		defer wg.Done()
		if ctx.Err() != nil {
			return
		}
		slots <- struct{}{}
		entries, err := os.ReadDir(dir)
		<-slots
		if err != nil {
			fail(err)
			return
		}
		for _, entry := range entries {
			if entry.Name() != ".git" {
				continue
			}
			isRepo, err := isGitEntry(filepath.Join(dir, ".git"))
			if err != nil {
				fail(fmt.Errorf("inspect git marker in %s: %w", dir, err))
				return
			}
			if isRepo {
				mu.Lock()
				roots = append(roots, dir)
				mu.Unlock()
				if dir != rootDir {
					return
				}
			}
		}
		for _, entry := range entries {
			if entry.IsDir() && !skippedDirs[entry.Name()] {
				wg.Add(1)
				go visit(filepath.Join(dir, entry.Name()))
			}
		}
	}
	wg.Add(1)
	go visit(rootDir)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if firstErr != nil {
		return nil, firstErr
	}
	if len(roots) == 0 {
		root, err := enclosingRepository(rootDir)
		if err != nil {
			return nil, err
		}
		if root != "" {
			roots = append(roots, root)
		}
	}
	slices.Sort(roots)
	return roots, nil
}

func enclosingRepository(dir string) (string, error) {
	current, err := filepath.Abs(dir)
	if err != nil {
		current = dir
	}
	for {
		isRepo, err := isGitEntry(filepath.Join(current, ".git"))
		if err != nil {
			return "", fmt.Errorf("inspect git marker in %s: %w", current, err)
		}
		if isRepo {
			return current, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", nil
		}
		current = parent
	}
}

// GetConflictedFiles lists unmerged paths plus files that still carry conflict markers.
func GetConflictedFiles(ctx context.Context, repoDir string) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type grepResult struct {
		files []string
		err   error
	}
	grep := make(chan grepResult, 1)
	go func() {
		files, err := filesWithMarkers(ctx, repoDir)
		grep <- grepResult{files, err}
	}()
	unmerged, err := listUnmerged(ctx, repoDir)
	marked := <-grep
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	if marked.err != nil {
		return nil, marked.err
	}

	files := make([]string, 0, len(unmerged)+len(marked.files))
	for file := range unmerged {
		files = append(files, filepath.ToSlash(file))
	}
	for _, file := range marked.files {
		if _, staged := unmerged[file]; staged {
			continue
		}
		data, err := os.ReadFile(filepath.Join(repoDir, filepath.FromSlash(file)))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read %s while scanning for conflicts: %w", file, err)
		}
		if len(ParseConflictRegions(string(data)).Regions) > 0 {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// filesWithMarkers uses git grep, which is multi-threaded and honours .gitignore.
func filesWithMarkers(ctx context.Context, repoDir string) ([]string, error) {
	out, stderr, err := runWithStderr(ctx, repoDir, nil, "grep", "--no-color", "-l", "-z", "-I", "-F", "--untracked", "--full-name", "-e", "<<<<<<<")
	if strings.Contains(stderr, "error: ") {
		return nil, fmt.Errorf("scan %s for conflict markers: %s", repoDir, strings.TrimSpace(stderr))
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	for path := range strings.SplitSeq(string(out), "\x00") {
		if path == "" || inSkippedDir(path) {
			continue
		}
		if _, ok := conflictedFileExtensions[strings.ToLower(filepath.Ext(path))]; ok {
			files = append(files, path)
		}
	}
	return files, nil
}

func inSkippedDir(path string) bool {
	parts := strings.Split(path, "/")
	return slices.ContainsFunc(parts[:len(parts)-1], func(part string) bool { return skippedDirs[part] })
}

// listUnmerged maps each unmerged path to its blob id per merge stage.
func listUnmerged(ctx context.Context, repoDir string) (map[string]map[int]string, error) {
	out, err := run(ctx, repoDir, nil, "ls-files", "-u", "-z", "--full-name")
	if err != nil {
		return nil, err
	}
	result := make(map[string]map[int]string)
	for entry := range strings.SplitSeq(string(out), "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) < 3 {
			continue
		}
		stage, err := strconv.Atoi(fields[2])
		if err != nil {
			continue
		}
		if result[path] == nil {
			result[path] = make(map[int]string, 3)
		}
		result[path][stage] = fields[1]
	}
	return result, nil
}

func run(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error) {
	out, _, err := runWithStderr(ctx, dir, stdin, args...)
	return out, err
}

func runWithStderr(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, "", ctxErr
		}
		return nil, stderr.String(), &GitError{Operation: args[0], Dir: dir, Args: args, Err: err, Stderr: stderr.String()}
	}
	return out.Bytes(), stderr.String(), nil
}
