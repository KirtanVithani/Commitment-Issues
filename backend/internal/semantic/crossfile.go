package semantic

import (
	"strings"

	parser "CommitIssues/internal/parser"
)

// SymbolRef identifies a call site in the repository that references
// a conflicted symbol.
type SymbolRef struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Symbol string `json:"symbol"`
}

// BlastRadiusResult identifies all call sites in the repository that
// reference a conflicted symbol, so the developer knows which other
// files may need changes after the conflict is resolved.
type BlastRadiusResult struct {
	ConflictedSymbol string      `json:"conflictedSymbol"`
	Kind             string      `json:"kind"`
	Callers          []SymbolRef `json:"callers"`
	CallerCount      int         `json:"callerCount"`
	Risk             string      `json:"risk"` // "low" | "medium" | "high"
}

// ComputeBlastRadius finds all callers of the given conflicted symbols
// across a set of parsed AST contexts (one per repo file). It returns
// results only for COLLISION-type diff items, as those are the symbols
// whose semantics changed on both sides and may affect callers.
//
// allFiles maps a file path to its parsed ASTContext. Files without
// parsed contexts (binaries, unsupported languages) are silently skipped.
func ComputeBlastRadius(conflicted []DiffItem, allFiles map[string]parser.ASTContext) []BlastRadiusResult {
	results := make([]BlastRadiusResult, 0, len(conflicted))
	for _, col := range conflicted {
		if col.Type != "COLLISION" {
			continue
		}
		var callers []SymbolRef
		for filePath, ctx := range allFiles {
			for _, fn := range ctx.Functions {
				for _, call := range fn.Calls {
					if matchesSymbol(call, col.Name) {
						callers = append(callers, SymbolRef{
							File:   filePath,
							Line:   fn.Line,
							Symbol: fn.Name,
						})
						break // only one ref per function
					}
				}
			}
		}
		risk := riskLevel(len(callers))
		results = append(results, BlastRadiusResult{
			ConflictedSymbol: col.Name,
			Kind:             col.Kind,
			Callers:          callers,
			CallerCount:      len(callers),
			Risk:             risk,
		})
	}
	return results
}

// matchesSymbol returns true when call matches the symbol name exactly
// or as a qualified suffix (e.g. "pkg.Authenticate" matches "Authenticate").
func matchesSymbol(call, symbol string) bool {
	if call == symbol {
		return true
	}
	if strings.HasSuffix(call, "."+symbol) {
		return true
	}
	return false
}

// riskLevel maps caller count to a human-readable risk label.
func riskLevel(count int) string {
	switch {
	case count > 10:
		return "high"
	case count > 3:
		return "medium"
	default:
		return "low"
	}
}
