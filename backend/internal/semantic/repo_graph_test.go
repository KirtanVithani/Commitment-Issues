package semantic_test

import (
	"reflect"
	"testing"

	"CommitIssues/internal/parser"
	"CommitIssues/internal/semantic"
)

func TestBuildRepoGraph_MultiFile(t *testing.T) {
	// File 1: utils/auth.js defines and exports login
	authCtx := parser.ASTContext{
		Language: "javascript",
		Functions: []parser.CodeElement{
			{
				Name:      "login",
				Kind:      "Function",
				Line:      5,
				EndLine:   12,
				Signature: "(user, token)",
			},
		},
	}

	// File 2: routes/api.js imports login from ../utils/auth and calls it in handleLogin
	apiCtx := parser.ASTContext{
		Language: "javascript",
		Imports: []parser.CodeElement{
			{
				Content: `import { login } from '../utils/auth'`,
				Line:    1,
			},
		},
		Functions: []parser.CodeElement{
			{
				Name:      "handleLogin",
				Kind:      "Function",
				Line:      10,
				EndLine:   20,
				Calls:     []string{"login", "sendResponse"},
				Signature: "(req, res)",
			},
			{
				Name:      "sendResponse",
				Kind:      "Function",
				Line:      25,
				EndLine:   30,
				Signature: "(res, data)",
			},
		},
	}

	files := map[string]parser.ASTContext{
		"utils/auth.js": authCtx,
		"routes/api.js": apiCtx,
	}

	graph := semantic.BuildRepoGraph(files)

	// Verify file nodes exist
	fileNodes := 0
	for _, n := range graph.Nodes {
		if n.Kind == "file" {
			fileNodes++
		}
	}
	if fileNodes != 2 {
		t.Errorf("expected 2 file nodes, got %d", fileNodes)
	}

	// Verify IMPORTS edge
	hasImportEdge := false
	hasLocalCallEdge := false
	hasCrossCallEdge := false

	for _, e := range graph.Edges {
		if e.Type == semantic.EdgeImports {
			hasImportEdge = true
		}
		if e.Type == semantic.EdgeCallsLocal && e.Label == "sendResponse" {
			hasLocalCallEdge = true
		}
		if e.Type == semantic.EdgeCallsCross && e.Label == "login" {
			hasCrossCallEdge = true
		}
	}

	if !hasImportEdge {
		t.Errorf("expected IMPORTS edge between routes/api.js and utils/auth.js")
	}
	if !hasLocalCallEdge {
		t.Errorf("expected local CALLS edge from handleLogin to sendResponse")
	}
	if !hasCrossCallEdge {
		t.Errorf("expected cross CALLS_CROSS edge from handleLogin to login")
	}

	// Test DependenciesOfFile
	deps := graph.DependenciesOfFile("routes/api.js")
	if len(deps) != 1 || deps[0] != "utils/auth.js" {
		t.Errorf("expected dependency on utils/auth.js, got %v", deps)
	}
}

func TestBuildRepoGraph_Determinism(t *testing.T) {
	files := map[string]parser.ASTContext{
		"b.py": {
			Language: "python",
			Functions: []parser.CodeElement{
				{Name: "helper_b", Kind: "Function", Line: 1},
			},
		},
		"a.py": {
			Language: "python",
			Imports: []parser.CodeElement{
				{Content: "import b", Line: 1},
			},
			Functions: []parser.CodeElement{
				{Name: "main_a", Kind: "Function", Line: 3, Calls: []string{"helper_b"}},
			},
		},
		"c.py": {
			Language: "python",
			Functions: []parser.CodeElement{
				{Name: "helper_c", Kind: "Function", Line: 1},
			},
		},
	}

	g1 := semantic.BuildRepoGraph(files)
	g2 := semantic.BuildRepoGraph(files)

	if !reflect.DeepEqual(g1, g2) {
		t.Fatal("BuildRepoGraph is not deterministic across repeated runs")
	}
}

func TestResolveImportToFile(t *testing.T) {
	available := []string{
		"backend/internal/git/git.go",
		"backend/internal/parser/parser.go",
		"src/components/Header.jsx",
		"src/utils/api.ts",
	}

	// Relative import with extension inference
	res := semantic.ResolveImportToFile("./api", "src/utils/auth.ts", available)
	if res != "src/utils/api.ts" {
		t.Errorf("expected src/utils/api.ts, got %q", res)
	}

	// Parent relative import
	res2 := semantic.ResolveImportToFile("../components/Header", "src/utils/auth.ts", available)
	if res2 != "src/components/Header.jsx" {
		t.Errorf("expected src/components/Header.jsx, got %q", res2)
	}

	// Package suffix match
	res3 := semantic.ResolveImportToFile("internal/git", "backend/cmd/serve.go", available)
	if res3 != "backend/internal/git/git.go" {
		t.Errorf("expected backend/internal/git/git.go, got %q", res3)
	}
}

