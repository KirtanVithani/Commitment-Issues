package compare

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"CommitIssues/internal/cache"
	"CommitIssues/internal/fileutil"
	"CommitIssues/internal/git"
	"CommitIssues/internal/parser"
	"CommitIssues/internal/semantic"
)

// FileStatus classifies the nature of change or conflict between Base, Ours, and Theirs.
type FileStatus string

const (
	StatusOursOnly            FileStatus = "ours_only"
	StatusTheirsOnly          FileStatus = "theirs_only"
	StatusIdentical           FileStatus = "identical"
	StatusStructuralCollision FileStatus = "structural_collision"
	StatusContentConflict     FileStatus = "content_conflict"
	StatusAddAdd              FileStatus = "add_add_conflict"
	StatusDeleteModify        FileStatus = "delete_modify_conflict"
	StatusRenameConflict      FileStatus = "rename_conflict"
	StatusBinaryConflict      FileStatus = "binary_conflict"
	StatusUnsupported         FileStatus = "unsupported_language"
	StatusError               FileStatus = "analysis_error"
)

// Options configures a commit or repository comparison.
type Options struct {
	Repo1     string      `json:"repo1"`
	Repo2     string      `json:"repo2,omitempty"`
	BaseRef   string      `json:"baseRef,omitempty"`
	OursRef   string      `json:"oursRef"`
	TheirsRef string      `json:"theirsRef"`
	Cache     cache.Cache `json:"-"`
}

// FileComparison details the 3-way status and semantic diff for one file.
type FileComparison struct {
	Path           string                    `json:"path"`
	OldPath        string                    `json:"oldPath,omitempty"`
	Status         FileStatus                `json:"status"`
	Explanation    string                    `json:"explanation"`
	Recommendation string                    `json:"recommendation"`
	BaseHash       string                    `json:"baseHash,omitempty"`
	OursHash       string                    `json:"oursHash,omitempty"`
	TheirsHash     string                    `json:"theirsHash,omitempty"`
	IsBinary       bool                      `json:"isBinary"`
	IsSupported    bool                      `json:"isSupported"`
	SmartDiff      *semantic.SmartDiffResult `json:"smartDiff,omitempty"`
}

// Result is the deterministic outcome of a 3-way commit or repository comparison.
type Result struct {
	Repo1                 string           `json:"repo1"`
	Repo2                 string           `json:"repo2,omitempty"`
	BaseRef               string           `json:"baseRef,omitempty"`
	OursRef               string           `json:"oursRef"`
	TheirsRef             string           `json:"theirsRef"`
	MergeBaseResolved     bool             `json:"mergeBaseResolved"`
	UnrelatedRepositories bool             `json:"unrelatedRepositories"`
	Files                 []FileComparison `json:"files"`
	Summary               Summary          `json:"summary"`
}

// Summary aggregates counts by file status.
type Summary struct {
	TotalFiles            int `json:"totalFiles"`
	OursOnly              int `json:"oursOnly"`
	TheirsOnly            int `json:"theirsOnly"`
	Identical             int `json:"identical"`
	StructuralCollisions  int `json:"structuralCollisions"`
	ContentConflicts      int `json:"contentConflicts"`
	AddAddConflicts       int `json:"addAddConflicts"`
	DeleteModifyConflicts int `json:"deleteModifyConflicts"`
	RenameConflicts       int `json:"renameConflicts"`
	BinaryConflicts       int `json:"binaryConflicts"`
	Unsupported           int `json:"unsupported"`
	Errors                int `json:"errors"`
}

type fileVersions struct {
	displayPath     string
	basePath        string
	oursPath        string
	theirsPath      string
	renamedOnOurs   bool
	renamedOnTheirs bool
	divergentRename bool
}

// CompareCommits executes hypothetical conflict analysis across commits or repositories without modifying
// any working-tree files.
func CompareCommits(ctx context.Context, opts Options) (*Result, error) {
	if opts.Repo1 == "" {
		return nil, fmt.Errorf("repo1 is required")
	}
	repo1 := opts.Repo1
	repo2 := opts.Repo2
	if repo2 == "" {
		repo2 = repo1
	}

	astCache := opts.Cache
	if astCache == nil {
		if envCache, err := cache.NewFromEnv(); err == nil {
			astCache = envCache
		} else {
			astCache = cache.NewDefault()
		}
	}

	oursSha, err := git.ResolveRef(ctx, repo1, opts.OursRef)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve ours ref %q: %w", opts.OursRef, err)
	}

	theirsSha, err := git.ResolveRef(ctx, repo2, opts.TheirsRef)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve theirs ref %q: %w", opts.TheirsRef, err)
	}

	var baseSha string
	mergeBaseResolved := false
	unrelated := false

	if opts.BaseRef != "" {
		baseSha, err = git.ResolveRef(ctx, repo1, opts.BaseRef)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve base ref %q: %w", opts.BaseRef, err)
		}
		mergeBaseResolved = true
	} else if repo1 == repo2 {
		baseSha, err = git.FindMergeBase(ctx, repo1, oursSha, theirsSha)
		if err != nil {
			if errors.Is(err, git.ErrNoMergeBase) {
				unrelated = true
			} else {
				return nil, fmt.Errorf("failed to resolve merge base for %s and %s: %w", opts.OursRef, opts.TheirsRef, err)
			}
		} else {
			mergeBaseResolved = true
		}
	} else {
		shared, base, sharedErr := git.CheckRepositoriesSharedHistory(ctx, repo1, repo2, oursSha, theirsSha)
		if sharedErr != nil {
			return nil, fmt.Errorf("failed to check shared history: %w", sharedErr)
		}
		if shared && base != "" {
			baseSha = base
			mergeBaseResolved = true
		} else {
			unrelated = true
		}
	}

	fileSet := make(map[string]struct{})

	var renamesOurs, renamesTheirs []git.RenameInfo
	if mergeBaseResolved && baseSha != "" {
		diffOurs, diffErr := git.DiffTrees(ctx, repo1, baseSha, oursSha)
		if diffErr != nil {
			return nil, fmt.Errorf("failed to diff base..ours: %w", diffErr)
		}
		for _, f := range diffOurs {
			fileSet[f] = struct{}{}
		}
		diffTheirs, diffErr := git.DiffTrees(ctx, repo2, baseSha, theirsSha)
		if diffErr != nil {
			return nil, fmt.Errorf("failed to diff base..theirs: %w", diffErr)
		}
		for _, f := range diffTheirs {
			fileSet[f] = struct{}{}
		}

		renamesOurs, diffErr = git.DetectRenames(ctx, repo1, baseSha, oursSha)
		if diffErr != nil {
			return nil, fmt.Errorf("failed to detect renames base..ours: %w", diffErr)
		}
		renamesTheirs, diffErr = git.DetectRenames(ctx, repo2, baseSha, theirsSha)
		if diffErr != nil {
			return nil, fmt.Errorf("failed to detect renames base..theirs: %w", diffErr)
		}
	} else {
		oursFiles, err := git.ListCommitFiles(ctx, repo1, oursSha)
		if err != nil {
			return nil, fmt.Errorf("failed to list files for ours commit: %w", err)
		}
		for _, f := range oursFiles {
			fileSet[f] = struct{}{}
		}

		theirsFiles, err := git.ListCommitFiles(ctx, repo2, theirsSha)
		if err != nil {
			return nil, fmt.Errorf("failed to list files for theirs commit: %w", err)
		}
		for _, f := range theirsFiles {
			fileSet[f] = struct{}{}
		}
	}

	var allFiles []string
	for f := range fileSet {
		allFiles = append(allFiles, f)
	}
	sort.Strings(allFiles)

	logicalFiles := buildLogicalFiles(allFiles, renamesOurs, renamesTheirs)

	result := &Result{
		Repo1:                 repo1,
		Repo2:                 opts.Repo2,
		BaseRef:               baseSha,
		OursRef:               oursSha,
		TheirsRef:             theirsSha,
		MergeBaseResolved:     mergeBaseResolved,
		UnrelatedRepositories: unrelated,
		Files:                 make([]FileComparison, 0, len(logicalFiles)),
	}

	trees, err := loadTrees(ctx, repo1, repo2, baseSha, oursSha, theirsSha, logicalFiles)
	if err != nil {
		return nil, err
	}

	workerCount := runtime.NumCPU() * 2
	if workerCount > 16 {
		workerCount = 16
	}
	sem := make(chan struct{}, workerCount)
	results := make([]FileComparison, len(logicalFiles))
	var wg sync.WaitGroup
	for i, fv := range logicalFiles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, fv fileVersions) {
			defer wg.Done()
			defer func() { <-sem }()
			results[idx] = compareFile(ctx, astCache, repo1, repo2, trees, fv)
		}(i, fv)
	}
	wg.Wait()

	result.Files = results

	for _, comp := range result.Files {
		switch comp.Status {
		case StatusOursOnly:
			result.Summary.OursOnly++
		case StatusTheirsOnly:
			result.Summary.TheirsOnly++
		case StatusIdentical:
			result.Summary.Identical++
		case StatusStructuralCollision:
			result.Summary.StructuralCollisions++
		case StatusContentConflict:
			result.Summary.ContentConflicts++
		case StatusAddAdd:
			result.Summary.AddAddConflicts++
		case StatusDeleteModify:
			result.Summary.DeleteModifyConflicts++
		case StatusRenameConflict:
			result.Summary.RenameConflicts++
		case StatusBinaryConflict:
			result.Summary.BinaryConflicts++
		case StatusUnsupported:
			result.Summary.Unsupported++
		case StatusError:
			result.Summary.Errors++
		}
	}

	result.Summary.TotalFiles = len(result.Files)
	return result, nil
}

func buildLogicalFiles(allFiles []string, renamesOurs, renamesTheirs []git.RenameInfo) []fileVersions {
	oursMap := make(map[string]string, len(renamesOurs))
	for _, r := range renamesOurs {
		oursMap[r.OldPath] = r.NewPath
	}
	theirsMap := make(map[string]string, len(renamesTheirs))
	for _, r := range renamesTheirs {
		theirsMap[r.OldPath] = r.NewPath
	}

	handled := make(map[string]struct{})
	renameSources := make(map[string]struct{}, len(oursMap)+len(theirsMap))
	for old := range oursMap {
		renameSources[old] = struct{}{}
	}
	for old := range theirsMap {
		renameSources[old] = struct{}{}
	}

	var entries []fileVersions
	for old := range renameSources {
		fv := fileVersions{basePath: old, oursPath: old, theirsPath: old}
		newO, okO := oursMap[old]
		newT, okT := theirsMap[old]
		if okO {
			fv.oursPath = newO
			fv.renamedOnOurs = true
			handled[newO] = struct{}{}
		}
		if okT {
			fv.theirsPath = newT
			fv.renamedOnTheirs = true
			handled[newT] = struct{}{}
		}
		switch {
		case okO && okT && newO != newT:
			fv.divergentRename = true
			fv.displayPath = old
		case fv.renamedOnOurs:
			fv.displayPath = fv.oursPath
		case fv.renamedOnTheirs:
			fv.displayPath = fv.theirsPath
		default:
			fv.displayPath = old
		}
		handled[old] = struct{}{}
		entries = append(entries, fv)
	}

	for _, p := range allFiles {
		if _, consumed := handled[p]; consumed {
			continue
		}
		entries = append(entries, fileVersions{
			displayPath: p,
			basePath:    p,
			oursPath:    p,
			theirsPath:  p,
		})
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].displayPath < entries[j].displayPath })
	return entries
}

func fileError(fv fileVersions, format string, args ...interface{}) FileComparison {
	return FileComparison{
		Path:           fv.displayPath,
		Status:         StatusError,
		Explanation:    fmt.Sprintf(format, args...),
		Recommendation: "Re-run the comparison; if the error persists, inspect the repository objects for this file",
	}
}

func compareFile(ctx context.Context, astCache cache.Cache, repo1, repo2 string, trees *treeSet, fv fileVersions) FileComparison {
	comp := FileComparison{
		Path:        fv.displayPath,
		IsSupported: parser.IsSupportedLanguage(fv.displayPath),
	}
	if fv.renamedOnOurs || fv.renamedOnTheirs {
		comp.OldPath = fv.basePath
	}

	if fv.divergentRename {
		comp.Status = StatusRenameConflict
		comp.Explanation = fmt.Sprintf("File %s renamed to %s on ours but to %s on theirs", fv.basePath, fv.oursPath, fv.theirsPath)
		comp.Recommendation = "Conflict: agree on a single target path, then reconcile the file contents"
		return comp
	}

	oursHash, theirsHash, baseHash := trees.ours[fv.oursPath], trees.theirs[fv.theirsPath], trees.base[fv.basePath]

	comp.OursHash = oursHash
	comp.TheirsHash = theirsHash
	comp.BaseHash = baseHash

	inOurs := oursHash != ""
	inTheirs := theirsHash != ""
	inBase := baseHash != ""

	renameNote := ""
	if fv.renamedOnOurs && fv.renamedOnTheirs {
		renameNote = fmt.Sprintf(" (both sides renamed %s to %s)", fv.basePath, fv.oursPath)
	} else if fv.renamedOnOurs {
		renameNote = fmt.Sprintf(" (ours renamed %s to %s)", fv.basePath, fv.oursPath)
	} else if fv.renamedOnTheirs {
		renameNote = fmt.Sprintf(" (theirs renamed %s to %s)", fv.basePath, fv.theirsPath)
	}

	if inBase && inOurs && inTheirs {
		if oursHash == theirsHash {
			comp.Status = StatusIdentical
			comp.Explanation = "Both branches made identical changes to the file" + renameNote
			comp.Recommendation = "Clean merge: identical changes can be combined automatically"
			return comp
		}
		if oursHash == baseHash {
			comp.Status = StatusTheirsOnly
			comp.Explanation = "File modified only on theirs branch" + renameNote
			comp.Recommendation = "Clean merge: adopt changes from theirs"
			return comp
		}
		if theirsHash == baseHash {
			comp.Status = StatusOursOnly
			comp.Explanation = "File modified only on ours branch" + renameNote
			comp.Recommendation = "Clean merge: retain changes from ours"
			return comp
		}
	}

	if !inBase && inOurs && inTheirs {
		if oursHash == theirsHash {
			comp.Status = StatusIdentical
			comp.Explanation = "Identical file added on both sides"
			comp.Recommendation = "Clean merge: identical additions can be combined"
			return comp
		}
		comp.Status = StatusAddAdd
		comp.Explanation = "File added independently on both branches with different content"
		comp.Recommendation = "Resolve addition conflict: decide unified file content"
	}

	if inBase && inOurs && !inTheirs && fv.renamedOnOurs {
		comp.Status = StatusRenameConflict
		comp.Explanation = fmt.Sprintf("File renamed to %s on ours, but deleted on theirs", fv.oursPath)
		comp.Recommendation = "Conflict: decide whether to keep the renamed file or delete it"
		return comp
	}
	if inBase && !inOurs && inTheirs && fv.renamedOnTheirs {
		comp.Status = StatusRenameConflict
		comp.Explanation = fmt.Sprintf("File renamed to %s on theirs, but deleted on ours", fv.theirsPath)
		comp.Recommendation = "Conflict: decide whether to keep the renamed file or delete it"
		return comp
	}

	if inBase && !inOurs && inTheirs {
		if theirsHash == baseHash {
			comp.Status = StatusOursOnly
			comp.Explanation = "File deleted on ours; untouched on theirs"
			comp.Recommendation = "Clean merge: delete file"
			return comp
		}
		comp.Status = StatusDeleteModify
		comp.Explanation = "File deleted on ours branch, but modified on theirs branch"
		comp.Recommendation = "Conflict: decide whether to keep theirs modified version or delete file"
		return comp
	}
	if inBase && inOurs && !inTheirs {
		if oursHash == baseHash {
			comp.Status = StatusTheirsOnly
			comp.Explanation = "File deleted on theirs; untouched on ours"
			comp.Recommendation = "Clean merge: delete file"
			return comp
		}
		comp.Status = StatusDeleteModify
		comp.Explanation = "File modified on ours branch, but deleted on theirs branch"
		comp.Recommendation = "Conflict: decide whether to keep ours modified version or delete file"
		return comp
	}

	if !inBase && inOurs && !inTheirs {
		comp.Status = StatusOursOnly
		comp.Explanation = "File added only on ours branch"
		comp.Recommendation = "Clean merge: retain ours addition"
		return comp
	}
	if !inBase && !inOurs && inTheirs {
		comp.Status = StatusTheirsOnly
		comp.Explanation = "File added only on theirs branch"
		comp.Recommendation = "Clean merge: adopt theirs addition"
		return comp
	}

	var versions [3][]byte
	for i, hash := range [...]string{oursHash, theirsHash, baseHash} {
		if hash == "" {
			continue
		}
		blob, ok := trees.blobs[hash]
		if !ok {
			return fileError(fv, "git object %s of %s could not be read", hash, fv.displayPath)
		}
		versions[i] = blob
	}
	oursBytes, theirsBytes, baseBytes := versions[0], versions[1], versions[2]

	if fileutil.IsBinaryContent(oursBytes) || fileutil.IsBinaryContent(theirsBytes) || fileutil.IsBinaryContent(baseBytes) {
		comp.IsBinary = true
		comp.Status = StatusBinaryConflict
		comp.Explanation = "Binary file modified differently on both branches"
		comp.Recommendation = "Manual resolution required: choose either ours or theirs binary version"
		return comp
	}

	if !comp.IsSupported {
		comp.Status = StatusUnsupported
		comp.Explanation = fmt.Sprintf("Unsupported language (%s); parsed with text fallback", filepath.Ext(fv.displayPath))
		comp.Recommendation = "Review text differences manually to reconcile changes"
		return comp
	}

	baseCtx, _, parseErr := astCache.GetOrParse(ctx, repo1, fv.basePath, baseBytes)
	if parseErr != nil && !errors.Is(parseErr, parser.ErrFileTooLarge) && !errors.Is(parseErr, parser.ErrBinaryFile) {
		return fileError(fv, "failed to parse base version of %s: %v", fv.basePath, parseErr)
	}
	oursCtx, _, parseErr := astCache.GetOrParse(ctx, repo1, fv.oursPath, oursBytes)
	if parseErr != nil && !errors.Is(parseErr, parser.ErrFileTooLarge) && !errors.Is(parseErr, parser.ErrBinaryFile) {
		return fileError(fv, "failed to parse ours version of %s: %v", fv.oursPath, parseErr)
	}
	theirsCtx, _, parseErr := astCache.GetOrParse(ctx, repo2, fv.theirsPath, theirsBytes)
	if parseErr != nil && !errors.Is(parseErr, parser.ErrFileTooLarge) && !errors.Is(parseErr, parser.ErrBinaryFile) {
		return fileError(fv, "failed to parse theirs version of %s: %v", fv.theirsPath, parseErr)
	}

	smartDiff := semantic.GenerateSmartDiff(ctx, baseCtx, oursCtx, theirsCtx)
	comp.SmartDiff = &smartDiff

	if len(smartDiff.Collisions) > 0 {
		comp.Status = StatusStructuralCollision
		var collisionNames []string
		for _, c := range smartDiff.Collisions {
			collisionNames = append(collisionNames, fmt.Sprintf("%s (%s)", c.Name, c.Kind))
		}
		comp.Explanation = fmt.Sprintf("%d structural collision(s) detected: %s%s", len(smartDiff.Collisions), strings.Join(collisionNames, ", "), renameNote)
		comp.Recommendation = "Reconcile conflicting definitions using AST merge suggestions"
	} else if comp.Status == "" {
		comp.Status = StatusContentConflict
		comp.Explanation = "Both branches modified the file without structural AST symbol collisions" + renameNote
		comp.Recommendation = "Text-level merge: combine independent modifications"
	} else {
		comp.Explanation += renameNote
	}

	return comp
}

type treeSet struct {
	base, ours, theirs map[string]string
	blobs              map[string][]byte
}

func loadTrees(ctx context.Context, repo1, repo2, baseSha, oursSha, theirsSha string, files []fileVersions) (*treeSet, error) {
	t := &treeSet{}
	var (
		wg   sync.WaitGroup
		errs [3]error
	)
	wg.Go(func() { t.ours, errs[0] = git.TreeEntries(ctx, repo1, oursSha) })
	wg.Go(func() { t.theirs, errs[1] = git.TreeEntries(ctx, repo2, theirsSha) })
	if baseSha != "" {
		wg.Go(func() { t.base, errs[2] = git.TreeEntries(ctx, repo1, baseSha) })
	}
	wg.Wait()
	if err := errors.Join(errs[:]...); err != nil {
		return nil, fmt.Errorf("failed to read commit trees: %w", err)
	}

	var inFirst, inSecond []string
	for _, f := range files {
		ours, theirs, base := t.ours[f.oursPath], t.theirs[f.theirsPath], t.base[f.basePath]
		if ours == "" || theirs == "" || ours == theirs || ours == base || theirs == base {
			continue
		}
		inFirst = append(inFirst, ours)
		inSecond = append(inSecond, theirs)
		if base != "" {
			inFirst = append(inFirst, base)
		}
	}
	var err error
	if t.blobs, err = git.ReadBlobs(ctx, repo1, inFirst); err != nil {
		return nil, err
	}
	second, err := git.ReadBlobs(ctx, repo2, inSecond)
	if err != nil {
		return nil, err
	}
	maps.Copy(t.blobs, second)
	return t, nil
}
