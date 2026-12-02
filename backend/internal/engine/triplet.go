package engine

import (
	"context"
	"fmt"
	"strings"

	ai "CommitIssues/internal/ai"
	promptcontext "CommitIssues/internal/context"
	git "CommitIssues/internal/git"
	parser "CommitIssues/internal/parser"
	"CommitIssues/internal/patch"
	semantic "CommitIssues/internal/semantic"
	verification "CommitIssues/internal/verification"
)

// resolveTripletCollision and checkTripletProvider are package-level seams so
// tests can exercise multi-collision assembly without contacting a provider.
var (
	resolveTripletCollision = ai.ResolveCollisionWithRetry
	checkTripletProvider    = ai.CheckProvider
)

// TripletResult is the outcome of resolving a conflict from three-way file content.
type TripletResult struct {
	// Resolution is the complete merged file content, built by splicing each
	// collision's replacement into its original location in "ours".
	Resolution string
	// VerificationScore is the deterministic score of Resolution.
	VerificationScore int
	// UnifiedDiff is the informational diff between ours and Resolution.
	UnifiedDiff string
	// Collisions and Resolved report how many structural collisions were
	// found and how many replacements were assembled.
	Collisions int
	Resolved   int
}

// ResolveFileTriplet resolves a conflict from three raw file contents
// (base, ours, theirs) without requiring an existing git repository or working tree.
// This is the direct entry point for git mergetool drivers.
//
// Every structural collision is resolved, not just the first one. Resolutions
// are spliced into the original "ours" content so non-colliding functions and
// statements are always preserved. If any replacement cannot be located
// exactly, the function fails instead of returning a partial file.
func ResolveFileTriplet(ctx context.Context, filename, base, ours, theirs string, cfg Config) (*TripletResult, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config invalid: %w", err)
	}
	if err := cfg.AI.Validate(); err != nil {
		return nil, fmt.Errorf("AI config invalid: %w", err)
	}

	// Parse versions into ASTContext
	baseASTData, baseErr := parser.ParseAndExtract(filename, []byte(base))
	if base != "" && baseErr != nil {
		return nil, fmt.Errorf("parse base %s: %w", filename, baseErr)
	}
	ourASTData, ourErr := parser.ParseAndExtract(filename, []byte(ours))
	if ourErr != nil {
		return nil, fmt.Errorf("parse ours %s: %w", filename, ourErr)
	}
	theirASTData, theirErr := parser.ParseAndExtract(filename, []byte(theirs))
	if theirErr != nil {
		return nil, fmt.Errorf("parse theirs %s: %w", filename, theirErr)
	}

	// Build semantic diff
	smartDiff := semantic.GenerateSmartDiff(ctx, baseASTData, ourASTData, theirASTData)

	conflictRegion := git.ConflictRegion{
		Index:     0,
		StartLine: 1,
		EndLine:   countLines(ours),
		Base:      base,
		Ours:      ours,
		Theirs:    theirs,
		HasBase:   base != "",
	}

	if len(smartDiff.Collisions) == 0 {
		if ours != theirs {
			return nil, fmt.Errorf("manual merge required: no AST collisions found to auto-resolve differences in %s", filename)
		}
		resScore := verification.Evaluate(filename, ours, conflictRegion)
		return &TripletResult{
			Resolution:        ours,
			VerificationScore: resScore.Score,
		}, nil
	}

	if err := checkTripletProvider(ctx, cfg.AI, nil); err != nil {
		return nil, err
	}

	// Build semantic graph & conflict scope
	ourSemanticGraph := semantic.BuildSemanticGraph(ourASTData)
	theirSemanticGraph := semantic.BuildSemanticGraph(theirASTData)
	mergedSemanticGraph := semantic.MergeSemanticGraphs(ourSemanticGraph, theirSemanticGraph)
	conflictScope := semantic.ComputeConflictScope(mergedSemanticGraph, smartDiff.Collisions)

	promptCtx := promptcontext.BuildPromptContext(
		"triplet-resolution",
		"",
		[]string{filename},
		conflictScope,
		ourASTData,
		theirASTData,
	)
	promptCtx = promptcontext.ApplyTargetBudget(promptCtx, cfg.AITargetPromptTokens)

	resolver, err := ai.GetResolver(cfg.AI)
	if err != nil {
		return nil, fmt.Errorf("get AI resolver: %w", err)
	}

	edits := make([]patch.ReplacementEdit, 0, len(smartDiff.Collisions))
	for _, collision := range smartDiff.Collisions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res, aiErr := resolveTripletCollision(ctx, cfg.AI, resolver, collision, promptCtx)
		if aiErr != nil {
			return nil, fmt.Errorf("AI resolution for %s %q: %w", collision.Kind, collision.Name, aiErr)
		}
		edits = append(edits, patch.ReplacementEdit{
			Old:  collision.OurContent,
			New:  res.SuggestedCode,
			Line: collision.Line,
		})
	}

	merged, spliceErr := patch.SpliceReplacements(ours, edits)
	if spliceErr != nil {
		return nil, fmt.Errorf("assemble resolved file: %w", spliceErr)
	}

	vResult := verification.Evaluate(filename, merged, conflictRegion)

	return &TripletResult{
		Resolution:        merged,
		VerificationScore: vResult.Score,
		UnifiedDiff:       buildTripletDiff(filename, ours, merged),
		Collisions:        len(smartDiff.Collisions),
		Resolved:          len(edits),
	}, nil
}

func countLines(content string) int {
	if content == "" {
		return 1
	}
	trimmed := strings.TrimSuffix(content, "\n")
	if trimmed == "" {
		return 1
	}
	return strings.Count(trimmed, "\n") + 1
}

// buildTripletDiff renders a small informational diff without importing the
// patch package's private diff helper.
func buildTripletDiff(filename, before, after string) string {
	if before == after {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", filename, filename)
	for _, line := range strings.Split(before, "\n") {
		b.WriteString("-")
		b.WriteString(line)
		b.WriteString("\n")
	}
	for _, line := range strings.Split(after, "\n") {
		b.WriteString("+")
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}
