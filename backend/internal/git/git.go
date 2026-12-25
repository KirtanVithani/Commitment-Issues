package git

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ConflictRegion is a structured, non-lossy representation of a single inline conflict region.
type ConflictRegion struct {
	Index       int    `json:"index"`
	StartLine   int    `json:"startLine"`
	EndLine     int    `json:"endLine"`
	Ours        string `json:"ours"`
	Theirs      string `json:"theirs"`
	Base        string `json:"base,omitempty"`
	HasBase     bool   `json:"hasBase"`
	OursLabel   string `json:"oursLabel,omitempty"`
	TheirsLabel string `json:"theirsLabel,omitempty"`
	BaseLabel   string `json:"baseLabel,omitempty"`
	Malformed   bool   `json:"malformed"`
	// Incomplete is set when a region is never closed before EOF.
	Incomplete bool `json:"incomplete"`
}

// ConflictParseResult is the full, lossless result of parsing a file that may contain zero or more inline
// conflict regions.
type ConflictParseResult struct {
	Regions    []ConflictRegion
	OursText   string
	TheirText  string
	BaseText   string
	Malformed  bool
	Incomplete bool
}

// ConflictData is the payload consumed by the analysis pipeline.
type ConflictData struct {
	FileName     string           `json:"fileName"`
	BaseVersion  string           `json:"baseVersion"`
	OurVersion   string           `json:"ourVersion"`
	TheirVersion string           `json:"theirVersion"`
	Regions      []ConflictRegion `json:"regions"`
	Malformed    bool             `json:"malformed"`
	Incomplete   bool             `json:"incomplete"`
	Source       string           `json:"source"`
	Kind         ConflictKind     `json:"kind"`
}

const (
	SourceStaged = "staged"
	SourceInline = "inline"
)

// MissingStageError is returned when a staged conflict is missing a required Git merge stage (1=base,
// 2=ours, 3=theirs).
type MissingStageError struct {
	Repository string
	File       string
	Stage      int
	Err        error
}

func (e *MissingStageError) Error() string {
	return fmt.Sprintf("missing git merge stage %d (%s) for %s in repository %s: %v",
		e.Stage, stageName(e.Stage), e.File, e.Repository, e.Err)
}

func (e *MissingStageError) Unwrap() error { return e.Err }

func stageName(stage int) string {
	switch stage {
	case 1:
		return "base"
	case 2:
		return "ours"
	case 3:
		return "theirs"
	default:
		return "unknown"
	}
}

// GitError is a structured wrapper for a failed git invocation.
type GitError struct {
	Operation string
	Dir       string
	Args      []string
	Err       error
	Stderr    string
}

func (e *GitError) Error() string {
	if e.Stderr != "" {
		return fmt.Sprintf("git %s failed in %s: %v (stderr: %s)", e.Operation, e.Dir, e.Err, strings.TrimSpace(e.Stderr))
	}
	return fmt.Sprintf("git %s failed in %s: %v", e.Operation, e.Dir, e.Err)
}

func (e *GitError) Unwrap() error { return e.Err }

var conflictedFileExtensions = map[string]struct{}{
	".js": {}, ".jsx": {}, ".mjs": {}, ".cjs": {},
	".ts": {}, ".tsx": {}, ".mts": {}, ".cts": {},
	".go": {}, ".py": {}, ".rs": {}, ".kt": {}, ".kts": {}, ".swift": {}, ".dart": {}, ".scala": {},
	".java": {}, ".c": {}, ".cc": {}, ".cpp": {}, ".cxx": {}, ".h": {}, ".hh": {}, ".hpp": {}, ".hxx": {},
	".cs": {}, ".php": {}, ".rb": {}, ".sh": {}, ".bash": {}, ".sql": {},
	".json": {}, ".yaml": {}, ".yml": {}, ".toml": {}, ".xml": {}, ".md": {}, ".mdx": {}, ".txt": {},
	".html": {}, ".css": {}, ".scss": {}, ".vue": {}, ".svelte": {},
}

func isGitEntry(gitPath string) (bool, error) {
	info, err := os.Stat(gitPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if info.IsDir() {
		return true, nil
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	f, err := os.Open(gitPath)
	if err != nil {
		return false, err
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	return strings.HasPrefix(strings.TrimSpace(string(buf[:n])), "gitdir:"), nil
}

// CurrentBranch returns the current branch name, or "unknown".
func CurrentBranch(repoDir string) string {
	cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	cmd.Dir = repoDir
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "unknown"
	}
	return strings.TrimSpace(out.String())
}

// IncomingBranch returns the branch being merged in, or "unknown".
func IncomingBranch(repoDir string) string {
	if name := incomingBranchFromMergeMsg(filepath.Join(repoDir, ".git", "MERGE_MSG")); name != "" {
		return name
	}
	cmd := exec.Command("git", "rev-parse", "--git-dir")
	cmd.Dir = repoDir
	if out, err := cmd.Output(); err == nil {
		gitDir := strings.TrimSpace(string(out))
		if gitDir != "" && !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(repoDir, gitDir)
		}
		if name := incomingBranchFromMergeMsg(filepath.Join(gitDir, "MERGE_MSG")); name != "" {
			return name
		}
	}
	return "unknown"
}

func incomingBranchFromMergeMsg(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	firstLine := data
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		firstLine = data[:i]
	}
	msg := strings.TrimSpace(string(firstLine))
	patterns := []string{
		"Merge remote-tracking branch '",
		"Merge branch '",
		"Merge tag '",
		"Merge pulled-by '",
	}
	for _, p := range patterns {
		if strings.HasPrefix(msg, p) && strings.HasSuffix(msg, "'") {
			return strings.TrimSuffix(strings.TrimPrefix(msg, p), "'")
		}
	}
	return ""
}

func markerLabel(trimmed, marker string) string {
	if len(trimmed) <= len(marker) {
		return ""
	}
	return strings.TrimSpace(trimmed[len(marker):])
}

// ParseConflictRegions parses zero or more inline conflict regions from content without losing any
// information.
func ParseConflictRegions(content string) ConflictParseResult {
	result := ConflictParseResult{Regions: []ConflictRegion{}}

	lines := strings.Split(content, "\n")
	trailingNewline := false
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
		trailingNewline = true
	}

	var ourLines, theirLines, baseLines []string

	state := 0
	var (
		region                               ConflictRegion
		regionOurs, regionTheirs, regionBase []string
	)

	finish := func(endLine int, incomplete bool) {
		region.Ours = strings.Join(regionOurs, "\n")
		region.Theirs = strings.Join(regionTheirs, "\n")
		region.Base = strings.Join(regionBase, "\n")
		region.EndLine = endLine
		if incomplete {
			region.Incomplete = true
			result.Incomplete = true
		}
		if region.Malformed {
			result.Malformed = true
		}
		region.Index = len(result.Regions)
		result.Regions = append(result.Regions, region)
		ourLines = append(ourLines, regionOurs...)
		theirLines = append(theirLines, regionTheirs...)
		baseLines = append(baseLines, regionBase...)

		region = ConflictRegion{}
		regionOurs, regionTheirs, regionBase = nil, nil, nil
	}

	appendToSection := func(line string) {
		switch state {
		case 1:
			regionOurs = append(regionOurs, line)
		case 2:
			regionBase = append(regionBase, line)
		case 3:
			regionTheirs = append(regionTheirs, line)
		}
	}

	appendToAll := func(line string) {
		ourLines = append(ourLines, line)
		theirLines = append(theirLines, line)
		baseLines = append(baseLines, line)
	}

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		switch {
		case strings.HasPrefix(trimmed, "<<<<<<<"):
			if state != 0 {
				region.Malformed = true
				result.Malformed = true
				appendToSection(line)
				continue
			}
			state = 1
			region = ConflictRegion{StartLine: i + 1, OursLabel: markerLabel(trimmed, "<<<<<<<")}
			regionOurs, regionTheirs, regionBase = nil, nil, nil

		case strings.HasPrefix(trimmed, "|||||||"):
			if state == 0 {
				result.Malformed = true
				appendToAll(line)
				continue
			}
			if state == 3 {
				region.Malformed = true
				result.Malformed = true
			}
			state = 2
			region.HasBase = true
			region.BaseLabel = markerLabel(trimmed, "|||||||")

		case strings.HasPrefix(trimmed, "======="):
			if state == 0 || state == 3 {
				result.Malformed = true
				appendToAll(line)
				continue
			}
			state = 3

		case strings.HasPrefix(trimmed, ">>>>>>>"):
			if state == 0 {
				result.Malformed = true
				appendToAll(line)
				continue
			}
			region.TheirsLabel = markerLabel(trimmed, ">>>>>>>")
			finish(i+1, false)
			state = 0

		default:
			if state == 0 {
				appendToAll(line)
			} else {
				appendToSection(line)
			}
		}
	}

	if state != 0 {
		// Region never closed before EOF — preserve what we captured.
		finish(len(lines), true)
	}

	render := func(lines []string) string {
		s := strings.Join(lines, "\n")
		if trailingNewline {
			s += "\n"
		}
		return s
	}
	result.OursText = render(ourLines)
	result.TheirText = render(theirLines)
	result.BaseText = render(baseLines)

	return result
}

func extractInlineVersions(repoDir, filename string) (ConflictData, error) {
	data := ConflictData{FileName: filename, Source: SourceInline, Kind: KindContent, Regions: []ConflictRegion{}}

	filePath := filepath.Join(repoDir, filepath.FromSlash(filename))
	contentBytes, readErr := os.ReadFile(filePath)
	if readErr != nil {
		return data, fmt.Errorf("failed to read conflicted file %s: %w", filename, readErr)
	}

	parsed := ParseConflictRegions(string(contentBytes))
	if len(parsed.Regions) == 0 {
		return data, fmt.Errorf("no conflict markers found in %s", filename)
	}

	data.Regions = parsed.Regions
	data.Malformed = parsed.Malformed
	data.Incomplete = parsed.Incomplete
	data.BaseVersion = parsed.BaseText
	data.OurVersion = parsed.OursText
	data.TheirVersion = parsed.TheirText
	return data, nil
}
