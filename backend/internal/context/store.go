// Package promptcontext builds and describes the prompt context for a conflicted file.
package promptcontext

import (
	"time"

	git "CommitIssues/internal/git"
	parser "CommitIssues/internal/parser"
	semantic "CommitIssues/internal/semantic"
)

// FileAnalysis bundles everything the API can expose about one analyzed file.
type FileAnalysis struct {
	Repository        string                   `json:"repository,omitempty"`
	File              string                   `json:"file"`
	RepositorySummary string                   `json:"repositorySummary"`
	PromptContext     PromptContextIR          `json:"promptContext"`
	BaseAST           parser.ASTContext        `json:"baseAst"`
	OurAST            parser.ASTContext        `json:"ourAst"`
	TheirAST          parser.ASTContext        `json:"theirAst"`
	SmartDiff         semantic.SmartDiffResult `json:"smartDiff"`
	Kind              git.ConflictKind         `json:"kind,omitempty"`
	Staged            bool                     `json:"staged"`
	// Base, Ours and Theirs hold the full file versions; they stay in memory and never reach the API.
	Base   string `json:"-"`
	Ours   string `json:"-"`
	Theirs string `json:"-"`
	Lines  int    `json:"lines,omitempty"`
	Binary bool   `json:"binary,omitempty"`

	ContentHash         string               `json:"contentHash,omitempty"`
	ConflictRegions     []git.ConflictRegion `json:"conflictRegions,omitempty"`
	RegionContextHashes map[string]string    `json:"regionContextHashes,omitempty"`
	ParserVersion       string               `json:"parserVersion,omitempty"`
	AnalysisTimestamp   time.Time            `json:"analysisTimestamp,omitempty"`
}
