package parser_test

import (
	"testing"

	"CommitIssues/internal/parser"
)

func TestParseImportSpecs_Go(t *testing.T) {
	imports := []parser.CodeElement{
		{
			Content: `import "fmt"`,
			Line:    3,
		},
		{
			Content: `import git "CommitIssues/internal/git"`,
			Line:    5,
		},
		{
			Content: "import (\n\t\"os\"\n\t\"strings\"\n)",
			Line:    10,
		},
	}

	specs := parser.ParseImportSpecs(imports, "go")
	if len(specs) != 4 {
		t.Fatalf("expected 4 Go import specs, got %d", len(specs))
	}

	if specs[0].Path != "fmt" {
		t.Errorf("expected path 'fmt', got %q", specs[0].Path)
	}
	if specs[1].Path != "CommitIssues/internal/git" || specs[1].Alias != "git" {
		t.Errorf("expected aliased git import, got %+v", specs[1])
	}
	if specs[2].Path != "os" || specs[3].Path != "strings" {
		t.Errorf("expected os and strings in grouped import, got %+v, %+v", specs[2], specs[3])
	}
}

func TestParseImportSpecs_JavaScript(t *testing.T) {
	imports := []parser.CodeElement{
		{
			Content: `import { login, logout as signOut } from './auth'`,
			Line:    1,
		},
		{
			Content: `import ApiClient from '../services/api'`,
			Line:    3,
		},
		{
			Content: `const utils = require('./utils')`,
			Line:    5,
		},
	}

	specs := parser.ParseImportSpecs(imports, "javascript")
	if len(specs) != 3 {
		t.Fatalf("expected 3 JS import specs, got %d", len(specs))
	}

	if specs[0].Path != "./auth" || len(specs[0].Symbols) != 2 {
		t.Errorf("expected 2 symbols from './auth', got %+v", specs[0])
	}
	if specs[0].Symbols[0] != "login" || specs[0].Symbols[1] != "logout" {
		t.Errorf("unexpected symbols: %v", specs[0].Symbols)
	}

	if specs[1].Path != "../services/api" || len(specs[1].Symbols) != 1 || specs[1].Symbols[0] != "ApiClient" {
		t.Errorf("expected ApiClient default import, got %+v", specs[1])
	}

	if specs[2].Path != "./utils" || specs[2].Alias != "utils" {
		t.Errorf("expected require alias 'utils', got %+v", specs[2])
	}
}

func TestParseImportSpecs_Python(t *testing.T) {
	imports := []parser.CodeElement{
		{
			Content: `from services.order import OrderProcessingEngine, calculate_tax as tax`,
			Line:    2,
		},
		{
			Content: `import numpy as np`,
			Line:    4,
		},
	}

	specs := parser.ParseImportSpecs(imports, "python")
	if len(specs) != 2 {
		t.Fatalf("expected 2 Python import specs, got %d", len(specs))
	}

	if specs[0].Path != "services.order" || len(specs[0].Symbols) != 2 {
		t.Errorf("expected 2 symbols from services.order, got %+v", specs[0])
	}
	if specs[0].Symbols[0] != "OrderProcessingEngine" || specs[0].Symbols[1] != "calculate_tax" {
		t.Errorf("unexpected symbols: %v", specs[0].Symbols)
	}

	if specs[1].Path != "numpy" || specs[1].Alias != "np" {
		t.Errorf("expected numpy as np, got %+v", specs[1])
	}
}

