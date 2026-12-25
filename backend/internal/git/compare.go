package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

var ErrNoMergeBase = errors.New("no common merge base")

var ErrFileNotInTree = errors.New("file not present in commit tree")

func validateGitArg(kind, value string) error {
	if value == "" {
		return fmt.Errorf("git: %s cannot be empty", kind)
	}
	if strings.ContainsAny(value, "\x00\r\n") {
		return fmt.Errorf("git: invalid %s %q: contains control character", kind, value)
	}
	if strings.HasPrefix(value, "-") {
		return fmt.Errorf("git: invalid %s %q: cannot start with '-'", kind, value)
	}
	return nil
}

// ResolveRef resolves a git reference (branch name, tag, HEAD, commit SHA) to a full 40-character commit
// SHA without mutating working tree.
func ResolveRef(ctx context.Context, repoRoot, ref string) (string, error) {
	if err := validateGitArg("ref", ref); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", ref+"^{commit}")
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("failed to resolve ref %q in %s: %w", ref, repoRoot, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// FindMergeBase finds the common ancestor commit between two commit references.
func FindMergeBase(ctx context.Context, repoRoot, ref1, ref2 string) (string, error) {
	if err := validateGitArg("ref1", ref1); err != nil {
		return "", err
	}
	if err := validateGitArg("ref2", ref2); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "git", "merge-base", ref1, ref2)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", fmt.Errorf("%w: %s and %s in %s", ErrNoMergeBase, ref1, ref2, repoRoot)
		}
		return "", fmt.Errorf("git merge-base %s %s failed in %s: %w", ref1, ref2, repoRoot, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// ListCommitFiles returns a sorted list of all file paths present at commitSha.
func ListCommitFiles(ctx context.Context, repoRoot, commitSha string) ([]string, error) {
	if err := validateGitArg("commit", commitSha); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "ls-tree", "-r", "-z", "--name-only", commitSha)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to list files at %s in %s: %w", commitSha, repoRoot, err)
	}
	return nonEmpty(strings.Split(string(out), "\x00")), nil
}

// DiffTrees returns a list of files modified, added, or deleted between commit1 and commit2.
func DiffTrees(ctx context.Context, repoRoot, commit1, commit2 string) ([]string, error) {
	if err := validateGitArg("commit1", commit1); err != nil {
		return nil, err
	}
	if err := validateGitArg("commit2", commit2); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "diff", "-z", "--name-only", commit1, commit2)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to diff trees %s..%s in %s: %w", commit1, commit2, repoRoot, err)
	}
	return nonEmpty(strings.Split(string(out), "\x00")), nil
}

// CheckRepositoriesSharedHistory tests whether repo1 and repo2 share commit ancestry.
func CheckRepositoriesSharedHistory(ctx context.Context, repo1, repo2, ref1, ref2 string) (bool, string, error) {
	if err := validateGitArg("ref1", ref1); err != nil {
		return false, "", err
	}
	if err := validateGitArg("ref2", ref2); err != nil {
		return false, "", err
	}
	if repo1 == repo2 {
		base, err := FindMergeBase(ctx, repo1, ref1, ref2)
		if err != nil {
			if errors.Is(err, ErrNoMergeBase) {
				return false, "", nil
			}
			return false, "", err
		}
		return true, base, nil
	}

	for _, probe := range []struct{ dir, altRepo string }{{repo1, repo2}, {repo2, repo1}} {
		altObj := getGitObjectsDir(ctx, probe.altRepo)
		if altObj == "" {
			continue
		}
		cmd := exec.CommandContext(ctx, "git", "merge-base", ref1, ref2)
		cmd.Dir = probe.dir
		cmd.Env = append(os.Environ(), "GIT_ALTERNATE_OBJECT_DIRECTORIES="+altObj)
		out, err := cmd.Output()
		if err == nil {
			cand := strings.TrimSpace(string(out))
			if cand != "" {
				return true, cand, nil
			}
			continue
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, "", ctxErr
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			continue
		}
		return false, "", fmt.Errorf("git merge-base %s %s failed in %s: %w", ref1, ref2, probe.dir, err)
	}

	return false, "", nil
}

func getGitObjectsDir(ctx context.Context, repoRoot string) string {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--git-path", "objects")
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		obj := filepath.Join(repoRoot, ".git", "objects")
		if _, statErr := os.Stat(obj); statErr == nil {
			return obj
		}
		return ""
	}
	p := strings.TrimSpace(string(out))
	if !filepath.IsAbs(p) {
		p = filepath.Join(repoRoot, p)
	}
	if _, statErr := os.Stat(p); statErr == nil {
		return p
	}
	return ""
}

// RenameInfo represents a detected git file rename.
type RenameInfo struct {
	OldPath string
	NewPath string
	Score   int
}

// DetectRenames runs git diff -M --name-status to identify renamed files between two commits.
func DetectRenames(ctx context.Context, repoRoot, commit1, commit2 string) ([]RenameInfo, error) {
	if err := validateGitArg("commit1", commit1); err != nil {
		return nil, err
	}
	if err := validateGitArg("commit2", commit2); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "diff", "-M", "-z", "--diff-filter=R", "--name-status", commit1, commit2)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to detect renames %s..%s in %s: %w", commit1, commit2, repoRoot, err)
	}

	fields := nonEmpty(strings.Split(string(out), "\x00"))
	renames := make([]RenameInfo, 0, len(fields)/3)
	for i := 0; i+2 < len(fields); i += 3 {
		score, _ := strconv.Atoi(strings.TrimPrefix(fields[i], "R"))
		renames = append(renames, RenameInfo{OldPath: fields[i+1], NewPath: fields[i+2], Score: score})
	}
	return renames, nil
}

// GitRef is one selectable reference in a repository, surfaced to the compare tab's autocomplete so users
// never have to type a hash from memory.
type GitRef struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Commit string `json:"commit,omitempty"`
}

// ListRefs returns the repository's branches, remote branches and tags in a deterministic order, each with
// the short SHA it resolves to.
func ListRefs(ctx context.Context, repoRoot string) ([]GitRef, error) {
	refs := make([]GitRef, 0)

	branches, err := listRefsByPrefix(ctx, repoRoot, "refs/heads", "branch")
	if err != nil {
		return nil, err
	}
	refs = append(refs, branches...)

	remotes, err := listRefsByPrefix(ctx, repoRoot, "refs/remotes", "remote")
	if err != nil {
		return nil, err
	}
	for _, r := range remotes {
		if strings.HasSuffix(r.Name, "/HEAD") {
			continue
		}
		refs = append(refs, r)
	}

	tags, err := listRefsByPrefix(ctx, repoRoot, "refs/tags", "tag")
	if err != nil {
		return nil, err
	}
	refs = append(refs, tags...)

	if head, err := ResolveRef(ctx, repoRoot, "HEAD"); err == nil && head != "" {
		refs = append([]GitRef{{Name: "HEAD", Type: "head", Commit: shortSHA(head)}}, refs...)
	}

	sort.SliceStable(refs, func(i, j int) bool {
		if refs[i].Type != refs[j].Type {
			return refs[i].Type < refs[j].Type
		}
		return refs[i].Name < refs[j].Name
	})
	return refs, nil
}

func listRefsByPrefix(ctx context.Context, repoRoot, prefix, kind string) ([]GitRef, error) {
	cmd := exec.CommandContext(ctx, "git", "for-each-ref", "--format=%(refname:short) %(objectname)", prefix)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("git for-each-ref %s failed in %s: %w", prefix, repoRoot, err)
	}

	var refs []GitRef
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		refs = append(refs, GitRef{Name: parts[0], Type: kind, Commit: shortSHA(parts[1])})
	}
	return refs, nil
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// TreeEntries maps every file in a commit to its blob id.
func TreeEntries(ctx context.Context, repoRoot, commit string) (map[string]string, error) {
	if err := validateGitArg("commit", commit); err != nil {
		return nil, err
	}
	out, err := run(ctx, repoRoot, nil, "ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return nil, err
	}
	entries := make(map[string]string)
	for entry := range strings.SplitSeq(string(out), "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if ok && len(fields) == 3 && fields[1] == "blob" {
			entries[path] = fields[2]
		}
	}
	return entries, nil
}

func nonEmpty(values []string) []string {
	return slices.DeleteFunc(values, func(v string) bool { return v == "" })
}
