package semantic

import (
	"testing"

	parser "CommitIssues/internal/parser"
)

func TestComputeBlastRadius(t *testing.T) {
	diffItems := []DiffItem{
		{
			Type: "COLLISION",
			Name: "Authenticate",
			Kind: "Function",
		},
		{
			Type: "ADDED_OURS",
			Name: "NewFeature",
			Kind: "Function",
		},
	}

	allFiles := map[string]parser.ASTContext{
		"auth/handler.go": {
			Functions: []parser.CodeElement{
				{
					Name:  "HandleLogin",
					Line:  12,
					Calls: []string{"Authenticate"},
				},
			},
		},
		"api/middleware.go": {
			Functions: []parser.CodeElement{
				{
					Name:  "AuthMiddleware",
					Line:  45,
					Calls: []string{"auth.Authenticate"},
				},
			},
		},
	}

	results := ComputeBlastRadius(diffItems, allFiles)
	if len(results) != 1 {
		t.Fatalf("expected 1 blast radius result, got %d", len(results))
	}
	r := results[0]
	if r.ConflictedSymbol != "Authenticate" {
		t.Errorf("expected symbol Authenticate, got %s", r.ConflictedSymbol)
	}
	if r.CallerCount != 2 {
		t.Errorf("expected 2 callers, got %d", r.CallerCount)
	}
	if r.Risk != "low" {
		t.Errorf("expected risk low for 2 callers, got %s", r.Risk)
	}
}
