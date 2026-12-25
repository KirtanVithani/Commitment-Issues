package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	ai "CommitIssues/internal/ai"
	"CommitIssues/internal/cache"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/fileutil"
	git "CommitIssues/internal/git"
	parser "CommitIssues/internal/parser"
	"CommitIssues/internal/patch"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/runstate"
	semantic "CommitIssues/internal/semantic"
	verification "CommitIssues/internal/verification"
)

// FileOutcome is the result of processing a single conflicted file.
type FileOutcome struct {
	File   string
	Output string
	Err    error
}

// RunResult summarizes one repository processing pass.
type RunResult struct {
	RunID      string
	Repository string
	Duration   time.Duration
	Outcomes   []FileOutcome
	Succeeded  []FileOutcome
	Failed     []FileOutcome
}

// Summary renders a deterministic, human-readable run summary.
func (r *RunResult) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "run %s: %d file(s) processed (%d succeeded, %d failed) in %s\n",
		r.RunID, len(r.Outcomes), len(r.Succeeded), len(r.Failed), formatDuration(r.Duration))
	for _, failed := range r.Failed {
		fmt.Fprintf(&b, "  - failed: %v\n", failed.Err)
	}
	return b.String()
}

var debugLoggingEnabled bool

// EnableDebugLogging toggles verbose pipeline logging.
func EnableDebugLogging(enabled bool) {
	debugLoggingEnabled = enabled
}

func debugPrintf(format string, args ...interface{}) {
	if !debugLoggingEnabled {
		return
	}
	fmt.Printf(format, args...)
}

// ResolveScanRoot resolves a user-supplied path to a scan root directory.
func ResolveScanRoot(argPath string) string {
	if argPath != "" && argPath != "." {
		if filepath.IsAbs(argPath) {
			return argPath
		}
		cwd, err := os.Getwd()
		if err == nil {
			if _, err := os.Stat(filepath.Join(cwd, argPath)); err == nil {
				return filepath.Join(cwd, argPath)
			}
			if _, err := os.Stat(filepath.Join(cwd, "go.mod")); err == nil {
				parent := filepath.Dir(cwd)
				if _, err := os.Stat(filepath.Join(parent, argPath)); err == nil {
					return filepath.Join(parent, argPath)
				}
			}
		}
		return argPath
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	curr := cwd
	for {
		if info, err := os.Stat(filepath.Join(curr, ".git")); err == nil && info.IsDir() {
			return curr
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			break
		}
		curr = parent
	}
	if _, err := os.Stat(filepath.Join(cwd, "go.mod")); err == nil {
		return filepath.Dir(cwd)
	}
	return cwd
}

// FindConflicts returns a map of repoRoot -> conflicted files plus the deterministically sorted repository
// roots.
func FindConflicts(ctx context.Context, scanRoot string) (map[string][]string, []string, error) {
	repoRoots, err := git.FindGitRepositoryRoots(ctx, scanRoot)
	if err != nil {
		return nil, nil, err
	}

	absScanRoot, err := filepath.Abs(scanRoot)
	if err != nil {
		absScanRoot = scanRoot
	}

	conflictsByRepo := make(map[string][]string)
	for _, repoRoot := range repoRoots {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		conflictedFiles, err := git.GetConflictedFiles(ctx, repoRoot)
		if err != nil {
			// A discovery failure (Git error, filesystem error, cancellation) must never be reported as a successful
			// scan.
			return nil, nil, err
		}
		if len(conflictedFiles) == 0 {
			continue
		}

		absRepoRoot, absErr := filepath.Abs(repoRoot)
		if absErr != nil {
			absRepoRoot = repoRoot
		}

		relScan, relErr := filepath.Rel(absRepoRoot, absScanRoot)
		if relErr == nil && relScan != "." && !strings.HasPrefix(relScan, "..") {
			var filtered []string
			relScanSlash := filepath.ToSlash(relScan)
			prefix := relScanSlash + "/"
			for _, f := range conflictedFiles {
				cleanF := filepath.ToSlash(f)
				if cleanF == relScanSlash || strings.HasPrefix(cleanF, prefix) {
					filtered = append(filtered, f)
				}
			}
			conflictedFiles = filtered
		}

		if len(conflictedFiles) > 0 {
			sort.Strings(conflictedFiles)
			conflictsByRepo[repoRoot] = conflictedFiles
		}
	}

	sort.Strings(repoRoots)
	return conflictsByRepo, repoRoots, nil
}

func formatDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d/time.Millisecond)
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	minutes := int(d.Minutes())
	seconds := int(d.Seconds()) % 60
	return fmt.Sprintf("%dm%ds", minutes, seconds)
}

// ProcessRepository analyzes every conflicted file with a bounded worker pool.
func ProcessRepository(ctx context.Context, run *runstate.Run, repoRoot string, conflictedFiles []string, cfg Config, runAI bool) (*RunResult, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.ASTCache == nil {
		cfg.ASTCache = cache.NewDefault()
	}
	if run != nil {
		excerpt := ""
		if cfg.ReadmeContext {
			var err error
			if excerpt, _, err = promptcontext.LoadReadmeContext(repoRoot, cfg.ReadmeMaxBytes); err != nil {
				debugPrintf("[analyze] repo %s: README skipped: %v\n", repoRoot, err)
			}
		}
		run.RegisterReadme(repoRoot, excerpt)
	}

	files := slices.Sorted(slices.Values(conflictedFiles))
	start := time.Now()
	snapshot, err := git.NewSnapshot(ctx, repoRoot, files)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		debugPrintf("[analyze] repo %s: batch read unavailable: %v\n", repoRoot, err)
	}

	result := &RunResult{RunID: runID(run), Repository: repoRoot, Outcomes: make([]FileOutcome, len(files))}
	var wg sync.WaitGroup
	next := make(chan int)
	for range min(cfg.MaxConcurrency, max(len(files), 1)) {
		wg.Go(func() {
			for i := range next {
				if err := ctx.Err(); err != nil {
					result.Outcomes[i] = FileOutcome{File: files[i], Err: err}
					continue
				}
				result.Outcomes[i] = processFile(ctx, run, repoRoot, files[i], cfg, runAI, snapshot)
				if cfg.OnFile != nil {
					cfg.OnFile(result.Outcomes[i])
				}
			}
		})
	}
	for i := range files {
		next <- i
	}
	close(next)
	wg.Wait()
	result.Duration = time.Since(start)

	for _, outcome := range result.Outcomes {
		if outcome.Err != nil {
			result.Failed = append(result.Failed, outcome)
		} else {
			result.Succeeded = append(result.Succeeded, outcome)
		}
	}
	return result, ctx.Err()
}

// ProcessConflictFile analyzes a single conflicted file.
func ProcessConflictFile(ctx context.Context, run *runstate.Run, repoRoot, targetFile string, cfg Config, runAI bool) FileOutcome {
	return processFile(ctx, run, repoRoot, targetFile, cfg, runAI, nil)
}

func processFile(ctx context.Context, run *runstate.Run, repoRoot, targetFile string, cfg Config, runAI bool, snapshot *git.Snapshot) FileOutcome {
	outcome := FileOutcome{File: targetFile}
	fail := func(code ErrorCode, err error) FileOutcome {
		if ctxErr := ctx.Err(); ctxErr != nil {
			outcome.Err = ctxErr
		} else {
			outcome.Err = &FileError{File: targetFile, ErrCode: code, Err: err}
		}
		return outcome
	}
	if err := ctx.Err(); err != nil {
		return fail(CodeCancelled, err)
	}

	var (
		data git.ConflictData
		err  error
	)
	if snapshot != nil {
		data, err = snapshot.Versions(targetFile)
	} else {
		data, err = git.ExtractConflictVersions(ctx, repoRoot, targetFile)
	}
	if err != nil {
		code := CodeFileExtract
		if missing := new(git.MissingStageError); errors.As(err, &missing) {
			code = CodeGitStage
		}
		return fail(code, err)
	}

	absPath := filepath.Join(repoRoot, filepath.FromSlash(data.FileName))
	onDisk, diskErr := fileutil.InspectFile(absPath)
	if diskErr != nil {
		debugPrintf("[analyze] file %s: %v\n", targetFile, diskErr)
	}

	asts, err := parseVersions(ctx, cfg, repoRoot, data)
	if err != nil {
		return fail(CodeFileParse, err)
	}
	base, ours, theirs := asts[0], asts[1], asts[2]

	diff, err := semantic.GenerateSmartDiffContext(ctx, base, ours, theirs)
	if err != nil {
		return fail(CodeInternal, err)
	}
	scope := semantic.ComputeConflictScope(
		semantic.MergeSemanticGraphs(semantic.BuildSemanticGraph(ours), semantic.BuildSemanticGraph(theirs)),
		diff.Collisions,
	)
	summary := "Repository root: " + repoRoot
	promptCtx := promptcontext.ApplyTargetBudget(
		promptcontext.BuildPromptContext(summary, readmeExcerpt(run, repoRoot), []string{data.FileName}, scope, ours, theirs),
		cfg.AITargetPromptTokens,
	)

	regions := onDisk.Regions
	if data.Source == git.SourceInline {
		regions = data.Regions
	}
	analysis := promptcontext.FileAnalysis{
		Repository:          repoRoot,
		File:                data.FileName,
		RepositorySummary:   summary,
		PromptContext:       promptCtx,
		BaseAST:             base,
		OurAST:              ours,
		TheirAST:            theirs,
		SmartDiff:           diff,
		Kind:                data.Kind,
		Staged:              data.Source == git.SourceStaged,
		Base:                data.BaseVersion,
		Ours:                data.OurVersion,
		Theirs:              data.TheirVersion,
		Lines:               onDisk.Lines,
		Binary:              onDisk.Binary,
		ContentHash:         onDisk.ContentHash,
		ConflictRegions:     regions,
		RegionContextHashes: onDisk.RegionHashes,
		ParserVersion:       fileutil.ParserVersion,
		AnalysisTimestamp:   time.Now().UTC(),
	}
	if run != nil {
		run.RegisterAnalysis(repoRoot, analysis)
	}

	var report bytes.Buffer
	writeSummary(&report, analysis)
	if runAI {
		if err := runAIResolution(ctx, run, repoRoot, absPath, &report, targetFile, diff, promptCtx, cfg); err != nil {
			outcome.Output = report.String()
			return fail(CodeInternal, err)
		}
	}
	outcome.Output = report.String()
	return outcome
}

func parseVersions(ctx context.Context, cfg Config, repoRoot string, data git.ConflictData) ([3]parser.ASTContext, error) {
	var (
		asts [3]parser.ASTContext
		errs [3]error
		wg   sync.WaitGroup
	)
	if !parser.IsSupportedLanguage(data.FileName) {
		return asts, nil
	}
	astCache := cfg.ASTCache
	if astCache == nil {
		astCache = cache.NewDefault()
	}
	for i, source := range [...]string{data.BaseVersion, data.OurVersion, data.TheirVersion} {
		if source == "" {
			continue
		}
		wg.Go(func() {
			asts[i], _, errs[i] = astCache.GetOrParse(ctx, repoRoot, data.FileName, []byte(source))
			if errors.Is(errs[i], parser.ErrBinaryFile) || errors.Is(errs[i], parser.ErrFileTooLarge) {
				errs[i] = nil
			}
		})
	}
	wg.Wait()
	return asts, errors.Join(errs[1], errs[2])
}

func writeSummary(w io.Writer, a promptcontext.FileAnalysis) {
	fmt.Fprintf(w, "\n%s\n", a.File)
	switch a.Kind {
	case git.KindDeletedByOurs:
		fmt.Fprintln(w, "  deleted on our side, changed on theirs")
	case git.KindDeletedByTheirs:
		fmt.Fprintln(w, "  changed on our side, deleted on theirs")
	case git.KindAddAdd:
		fmt.Fprintln(w, "  added on both sides")
	}
	fmt.Fprintf(w, "  %d conflict region(s), %d symbol collision(s), %d change(s) on ours, %d on theirs\n",
		len(a.ConflictRegions), len(a.SmartDiff.Collisions), len(a.SmartDiff.OurChanges), len(a.SmartDiff.TheirChanges))
	for _, c := range a.SmartDiff.Collisions {
		fmt.Fprintf(w, "    %-11s %s (line %d)\n", strings.ToLower(c.Kind), c.Name, c.Line)
	}
}

func runAIResolution(ctx context.Context, run *runstate.Run, repoRoot, absFilePath string, buf *bytes.Buffer, targetFile string, smartDiff semantic.SmartDiffResult, promptCtx promptcontext.PromptContextIR, cfg Config) error {
	debugPrintf("[analyze] file %s: starting AI resolution for %d collision(s) via %s\n", targetFile, len(smartDiff.Collisions), cfg.AI.Provider)
	fmt.Fprintf(buf, "\nInitializing AI Provider: %s (model: %s)...\n", cfg.AI.Provider, cfg.AI.Model)

	aiConfig := cfg.AI
	aiConfig.ConfidenceThreshold = cfg.ConfidenceThreshold

	resolver, err := ai.GetResolver(aiConfig)
	if err != nil {
		debugPrintf("[analyze] file %s: AI provider initialization failed: %v\n", targetFile, err)
		fmt.Fprintf(buf, "Failed to initialize AI provider: %v\n", err)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		recordAISetupFailures(run, repoRoot, targetFile, smartDiff, aiConfig, err)
		return nil
	}

	if err := ai.CheckProvider(ctx, aiConfig, nil); err != nil {
		debugPrintf("[analyze] file %s: AI provider health check failed: %v\n", targetFile, err)
		fmt.Fprintf(buf, "AI provider unavailable: %v\n", err)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		recordAISetupFailures(run, repoRoot, targetFile, smartDiff, aiConfig, err)
		return nil
	}

	for i, collision := range smartDiff.Collisions {
		if err := ctx.Err(); err != nil {
			return err
		}
		collisionStart := time.Now()
		fmt.Fprintf(buf, "  -> Requesting AI resolution for [%s] %s (Line %d)...\n", collision.Kind, collision.Name, collision.Line)

		started := time.Now().UTC()
		res, aiErr := ai.ResolveCollisionWithRetry(ctx, aiConfig, resolver, collision, promptCtx)
		duration := formatDuration(time.Since(collisionStart))

		var cachedVerification *verification.Result
		if run != nil {
			analysis, _ := run.GetAnalysis(repoRoot, targetFile)
			region, hasRegion := git.MatchConflictRegion(analysis.ConflictRegions, collision.Line, collision.OurContent, collision.TheirContent, collision.BaseContent)
			var regionID string
			if hasRegion {
				regionID = fmt.Sprintf("%d", region.Index)
			}

			item := runstate.Suggestion{
				ID:           runstate.SuggestionKey(repoRoot, targetFile, semantic.DiffKey(collision)),
				File:         targetFile,
				Repository:   repoRoot,
				Collision:    collision,
				CollisionKey: semantic.DiffKey(collision),
				Revision:     1,
				RegionID:     regionID,
				Provider:     aiConfig.Provider,
				Model:        aiConfig.Model,
				StartedAt:    started,
				CompletedAt:  time.Now().UTC(),
			}
			if aiErr != nil {
				typed := ai.AsError(aiErr)
				if ctxErr := ctx.Err(); ctxErr != nil {
					typed = ai.AsError(ctxErr)
				}
				item.Status = runstate.StatusFailed
				item.ErrorCode = string(typed.Code)
				item.Retryable = typed.Retryable
				item.ErrorMessage = typed.Error()
			} else {
				item.Resolution = *res
				item.Status = runstate.StatusComplete
				verificationRes := verification.EvaluateReplacement(targetFile, res.SuggestedCode, proposedFileFor(absFilePath, region, res.SuggestedCode), region)
				cachedVerification = &verificationRes
				item.Verification = &verificationRes
				if verificationRes.Status == verification.StatusNeedsReview {
					item.Status = runstate.StatusManualReview
				}
				contextHash := ""
				if analysis.RegionContextHashes != nil {
					contextHash = analysis.RegionContextHashes[regionID]
				}
				resolutionRecord := resolutions.Resolution{
					ID:               resolutions.NewID(),
					SuggestionID:     item.ID,
					RunID:            run.ID,
					Repository:       repoRoot,
					File:             targetFile,
					CollisionKey:     semantic.DiffKey(collision),
					Revision:         1,
					RegionID:         regionID,
					StartLine:        region.StartLine,
					EndLine:          region.EndLine,
					ContentHash:      analysis.ContentHash,
					ContextHash:      contextHash,
					Base:             region.Base,
					Ours:             region.Ours,
					Theirs:           region.Theirs,
					Replacement:      res.SuggestedCode,
					Status:           resolutions.StatusProposed,
					ApprovalStatus:   resolutions.ApprovalNone,
					ValidationStatus: resolutions.ValidationNotRun,
					CreatedAt:        time.Now().UTC(),
				}
				if item.Status == runstate.StatusManualReview {
					resolutionRecord.Status = resolutions.StatusManualReview
				}
				savedRes := run.SaveResolution(resolutionRecord)
				item.ResolutionID = savedRes.ID
			}
			run.SaveSuggestion(repoRoot, item)
		}

		if aiErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			debugPrintf("[analyze] file %s: collision %d/%d failed after %s: %v\n", targetFile, i+1, len(smartDiff.Collisions), duration, aiErr)
			fmt.Fprintf(buf, "     ⚠ AI Error: %v\n", aiErr)
			continue
		}

		var verificationRes verification.Result
		if cachedVerification != nil {
			verificationRes = *cachedVerification
		} else {
			verificationRegion := git.ConflictRegion{}
			if run != nil {
				if analysis, ok := run.GetAnalysis(repoRoot, targetFile); ok {
					verificationRegion, _ = git.MatchConflictRegion(analysis.ConflictRegions, collision.Line, collision.OurContent, collision.TheirContent, collision.BaseContent)
				}
			}
			verificationRes = verification.EvaluateReplacement(targetFile, res.SuggestedCode, proposedFileFor(absFilePath, verificationRegion, res.SuggestedCode), verificationRegion)
		}
		debugPrintf("[analyze] file %s: collision %d/%d resolved in %s (local verification score=%d%%)\n", targetFile, i+1, len(smartDiff.Collisions), duration, verificationRes.Score)
		fmt.Fprintf(buf, "     ✓ Resolved (Local Verification Score: %d%%)\n", verificationRes.Score)
		fmt.Fprintf(buf, "       Explanation: %s\n", res.Explanation)
		fmt.Fprintf(buf, "       Suggested Code:\n")
		for _, line := range strings.Split(res.SuggestedCode, "\n") {
			fmt.Fprintf(buf, "         %s\n", line)
		}
	}
	return nil
}

func recordAISetupFailures(run *runstate.Run, repoRoot, targetFile string, smartDiff semantic.SmartDiffResult, cfg ai.Config, err error) {
	if run == nil {
		return
	}
	typed := ai.AsError(err)
	now := time.Now().UTC()
	for _, collision := range smartDiff.Collisions {
		key := semantic.DiffKey(collision)
		run.SaveSuggestion(repoRoot, runstate.Suggestion{
			ID:           runstate.SuggestionKey(repoRoot, targetFile, key),
			File:         targetFile,
			Repository:   repoRoot,
			Collision:    collision,
			CollisionKey: key,
			Provider:     cfg.Provider,
			Model:        cfg.Model,
			Status:       runstate.StatusFailed,
			ErrorCode:    string(typed.Code),
			Retryable:    typed.Retryable,
			ErrorMessage: typed.Error(),
			StartedAt:    now,
			CompletedAt:  now,
		})
	}
}

func runID(run *runstate.Run) string {
	if run == nil {
		return ""
	}
	return run.ID
}

func proposedFileFor(absFilePath string, region git.ConflictRegion, replacement string) string {
	if absFilePath == "" || region.EndLine < region.StartLine {
		return replacement
	}
	original, err := os.ReadFile(absFilePath)
	if err != nil {
		return replacement
	}
	proposed, err := patch.BuildProposedContent(string(original), region, replacement)
	if err != nil {
		return replacement
	}
	return proposed
}

func readmeExcerpt(run *runstate.Run, repoRoot string) string {
	if run == nil {
		return ""
	}
	excerpt, _ := run.Readme(repoRoot)
	return excerpt
}
