package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Stage marks a file as resolved.
func Stage(ctx context.Context, repoDir, file string) error {
	_, err := run(ctx, repoDir, nil, "--literal-pathspecs", "add", "--", file)
	return err
}

// ChooseSide settles a whole file by keeping one side, deleting the file when that side deleted it.
func ChooseSide(ctx context.Context, repoDir, file, side string) error {
	stage := map[string]int{"ours": 2, "theirs": 3}[side]
	if stage == 0 {
		return fmt.Errorf("side must be ours or theirs, not %q", side)
	}
	unmerged, err := listUnmerged(ctx, repoDir)
	if err != nil {
		return err
	}
	stages, conflicted := unmerged[file]
	if !conflicted {
		return fmt.Errorf("%s is not in conflict", file)
	}
	if _, exists := stages[stage]; !exists {
		_, err := run(ctx, repoDir, nil, "--literal-pathspecs", "rm", "-f", "-q", "--", file)
		return err
	}
	if _, err := run(ctx, repoDir, nil, "--literal-pathspecs", "checkout", "--"+side, "--", file); err != nil {
		return err
	}
	return Stage(ctx, repoDir, file)
}

// BaseSections recovers the common ancestor text of each region, which default markers omit.
func BaseSections(ctx context.Context, base, ours, theirs string, regions []ConflictRegion) ([]string, error) {
	bases := make([]string, len(regions))
	dir, err := os.MkdirTemp("", "ci-merge-")
	if err != nil {
		return bases, err
	}
	defer os.RemoveAll(dir)
	args := []string{"merge-file", "-p", "--diff3"}
	for _, version := range []struct{ name, content string }{{"ours", ours}, {"base", base}, {"theirs", theirs}} {
		path := filepath.Join(dir, version.name)
		if err := os.WriteFile(path, []byte(version.content), 0o600); err != nil {
			return bases, err
		}
		args = append(args, path)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	// merge-file exits with the number of conflicts, so only a missing result is a failure.
	if exit := new(exec.ExitError); err != nil && (!errors.As(err, &exit) || len(out) == 0) {
		return bases, err
	}
	parsed := ParseConflictRegions(string(out)).Regions
	next := 0
	for i, region := range regions {
		for j := next; j < len(parsed); j++ {
			if strings.Contains(parsed[j].Ours, strings.TrimSpace(region.Ours)) && strings.Contains(parsed[j].Theirs, strings.TrimSpace(region.Theirs)) {
				bases[i], next = parsed[j].Base, j
				break
			}
		}
	}
	return bases, nil
}

// Usage is one line that mentions a symbol.
type Usage struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

const (
	maxUsages    = 200
	maxUsageText = 200
)

var identifier = regexp.MustCompile(`^[\p{L}_$][\p{L}\p{N}_$]*$`)

// FindUsages searches tracked files for whole-word mentions of name.
func FindUsages(ctx context.Context, repoDir, name string) ([]Usage, error) {
	if !identifier.MatchString(name) {
		return []Usage{}, nil
	}
	out, err := run(ctx, repoDir, nil, "grep", "--no-color", "-n", "-w", "-F", "-I", "-z", "-m", "20", "-e", name)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return []Usage{}, nil
		}
		return nil, err
	}
	usages := []Usage{}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(nil, 4<<20)
	for scanner.Scan() && len(usages) < maxUsages {
		parts := strings.SplitN(scanner.Text(), "\x00", 3)
		if len(parts) != 3 {
			continue
		}
		line, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		text := strings.TrimSpace(parts[2])
		if len(text) > maxUsageText {
			text = strings.ToValidUTF8(text[:maxUsageText], "")
		}
		usages = append(usages, Usage{File: parts[0], Line: line, Text: text})
	}
	return usages, nil
}

// PredictConflicts lists the files that merging theirs into ours would leave in conflict.
func PredictConflicts(ctx context.Context, repoDir, ours, theirs string) (map[string]bool, error) {
	for _, ref := range []string{ours, theirs} {
		if err := validateGitArg("ref", ref); err != nil {
			return nil, err
		}
	}
	cmd := exec.CommandContext(ctx, "git", "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", ours, theirs)
	cmd.Dir = repoDir
	out, err := cmd.Output()
	if exit := new(exec.ExitError); err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return nil, fmt.Errorf("git merge-tree: %w", err)
	}
	files := make(map[string]bool)
	for i, field := range strings.Split(string(out), "\x00") {
		if i > 0 && field != "" {
			files[field] = true
		}
	}
	return files, nil
}

// MergeInProgress reports whether a merge, rebase, cherry-pick or revert is waiting to be finished.
func MergeInProgress(ctx context.Context, repoDir string) bool {
	for _, ref := range []string{"MERGE_HEAD", "REBASE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
		if _, err := run(ctx, repoDir, nil, "rev-parse", "--verify", "--quiet", ref); err == nil {
			return true
		}
	}
	return false
}
