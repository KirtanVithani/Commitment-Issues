// Package runstate holds all mutable state produced by a single analysis run.
package runstate

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	ai "CommitIssues/internal/ai"
	"CommitIssues/internal/cache"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/resolutions"
	semantic "CommitIssues/internal/semantic"
	"CommitIssues/internal/validation"
	verification "CommitIssues/internal/verification"
)

const DefaultMaxResolutionEvents = 5000

// FileKey builds the repository-safe key used for every per-file collection.
func FileKey(repoRoot, file string) string {
	if repoRoot == "" {
		return file
	}
	return repoRoot + "|" + file
}

// Suggestion is a run-scoped AI suggestion for a single collision.
type Suggestion struct {
	File       string                  `json:"file"`
	Collision  semantic.DiffItem       `json:"collision"`
	Resolution ai.AIResolutionResponse `json:"resolution"`

	ID           string `json:"id,omitempty"`
	Repository   string `json:"repository,omitempty"`
	CollisionKey string `json:"collisionKey,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	Revision     int    `json:"revision,omitempty"`
	RegionID     string `json:"regionId,omitempty"`
	ResolutionID string `json:"resolutionId,omitempty"`
	Status       string `json:"status,omitempty"`
	ErrorCode    string `json:"errorCode,omitempty"`
	Retryable    bool   `json:"retryable,omitempty"`
	// ErrorMessage carries a redacted, human-readable failure summary.
	ErrorMessage string               `json:"errorMessage,omitempty"`
	Verification *verification.Result `json:"verification,omitempty"`
	StartedAt    time.Time            `json:"startedAt,omitempty"`
	CompletedAt  time.Time            `json:"completedAt,omitempty"`
}

const (
	StatusComplete       = "complete"
	StatusBelowThreshold = "below_threshold"
	StatusFailed         = "failed"
	StatusManualReview   = "manual_review"
)

// SuggestionKey builds the run-unique lookup key for one suggestion: repository root + file + stable
// collision identity.
func SuggestionKey(repoRoot, file, collisionKey string) string {
	return FileKey(repoRoot, file) + "|" + collisionKey
}

// RepositoryMetadata describes the repository a run is analysing.
type RepositoryMetadata struct {
	Name           string `json:"name"`
	CurrentBranch  string `json:"currentBranch"`
	IncomingBranch string `json:"incomingBranch"`
	Path           string `json:"path,omitempty"`
}

// Run owns the isolated state for one analysis run.
type Run struct {
	ID        string
	StartedAt time.Time

	revision           atomic.Int64
	mu                 sync.RWMutex
	analyses           map[string]promptcontext.FileAnalysis
	suggestions        map[string][]Suggestion
	inFlight           map[string]struct{}
	resolutions        map[string]resolutions.Resolution
	resolutionEvents   []resolutions.ResolutionEvent
	resolutionInFlight map[string]struct{}
	eventSeq           int64
	repositoryMD       RepositoryMetadata
	validationCfg      *validation.Config
	readmes            map[string]string
	cacheStats         *cache.Stats
}

// NewRun creates a run with a unique identifier.
func NewRun() *Run {
	return NewRunWithID(newRunID())
}

// NewRunWithID creates a run with a caller-supplied identifier.
func NewRunWithID(id string) *Run {
	if id == "" {
		id = newRunID()
	}
	return &Run{
		ID:                 id,
		StartedAt:          time.Now().UTC(),
		analyses:           make(map[string]promptcontext.FileAnalysis),
		suggestions:        make(map[string][]Suggestion),
		inFlight:           make(map[string]struct{}),
		resolutions:        make(map[string]resolutions.Resolution),
		resolutionEvents:   make([]resolutions.ResolutionEvent, 0),
		resolutionInFlight: make(map[string]struct{}),
		readmes:            make(map[string]string),
	}

}

func newRunID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return time.Now().UTC().Format("20060102T150405.000000000")
	}
	return hex.EncodeToString(buf)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func matchesFile(key, file string) bool {
	return key == file || strings.HasSuffix(key, "|"+file)
}

// SetRepositoryMetadata stores the metadata for this run.
func (r *Run) SetRepositoryMetadata(meta RepositoryMetadata) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.repositoryMD = meta
	r.revision.Add(1)
}

// GetRepositoryMetadata returns the metadata for this run.
func (r *Run) GetRepositoryMetadata() RepositoryMetadata {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.repositoryMD
}

// RegisterReadme stores the README excerpt for the given repository root.
func (r *Run) RegisterReadme(repoRoot, excerpt string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.readmes[repoRoot]; !exists {
		r.readmes[repoRoot] = excerpt
	}
}

// Readme returns the stored README excerpt for a repository root and whether one was registered.
func (r *Run) Readme(repoRoot string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.readmes[repoRoot]
	return v, ok
}

// SetCacheStats records the AST cache statistics for this run.
func (r *Run) SetCacheStats(stats cache.Stats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	copyStats := stats
	r.cacheStats = &copyStats
}

// GetCacheStats returns the recorded AST cache statistics, or nil when none were captured.
func (r *Run) GetCacheStats() *cache.Stats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.cacheStats == nil {
		return nil
	}
	copyStats := *r.cacheStats
	return &copyStats
}

// RegisterAnalysis stores the analysis for a repository/file pair, replacing any prior entry so repeated
// scans do not duplicate data.
func (r *Run) RegisterAnalysis(repoRoot string, analysis promptcontext.FileAnalysis) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.analyses[FileKey(repoRoot, analysis.File)] = analysis
	r.revision.Add(1)
}

// RemoveAnalysis forgets a file that is no longer conflicted.
func (r *Run) RemoveAnalysis(repoRoot, file string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.analyses, FileKey(repoRoot, file))
	r.revision.Add(1)
}

// Revision increases whenever an analysis or resolution changes.
func (r *Run) Revision() int64 { return r.revision.Load() }

// GetAnalysis returns the analysis for a repository/file pair.
func (r *Run) GetAnalysis(repoRoot, file string) (promptcontext.FileAnalysis, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	analysis, ok := r.analyses[FileKey(repoRoot, file)]
	return analysis, ok
}

// FindAnalysis returns the first analysis (deterministically ordered) whose file matches, regardless of
// repository.
func (r *Run) FindAnalysis(file string) (promptcontext.FileAnalysis, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, key := range sortedKeys(r.analyses) {
		if matchesFile(key, file) {
			return r.analyses[key], true
		}
	}
	return promptcontext.FileAnalysis{}, false
}

// AllAnalyses returns every analysis sorted by repository-safe key.
func (r *Run) AllAnalyses() []promptcontext.FileAnalysis {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := sortedKeys(r.analyses)
	out := make([]promptcontext.FileAnalysis, 0, len(keys))
	for _, key := range keys {
		out = append(out, r.analyses[key])
	}
	return out
}

// AnalysesFor returns all analyses for a specific repository root.
func (r *Run) AnalysesFor(repoRoot string) []promptcontext.FileAnalysis {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := sortedKeys(r.analyses)
	var out []promptcontext.FileAnalysis
	for _, key := range keys {
		a := r.analyses[key]
		if a.Repository == repoRoot || (repoRoot == "" && !strings.Contains(key, "|")) {
			out = append(out, a)
		}
	}
	return out
}

// SaveSuggestion upserts a single suggestion, keyed by repository + file + collision identity, keeping the
// stored list deterministically ordered.
func (r *Run) SaveSuggestion(repoRoot string, item Suggestion) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fileKey := FileKey(repoRoot, item.File)
	items := r.suggestions[fileKey]

	replaced := false
	for i := range items {
		if items[i].CollisionKey == item.CollisionKey {
			items[i] = item
			replaced = true
			break
		}
	}
	if !replaced {
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].CollisionKey < items[j].CollisionKey
	})
	r.suggestions[fileKey] = items
}

// GetSuggestions returns the suggestions for a repository/file pair.
func (r *Run) GetSuggestions(repoRoot, fileName string) ([]Suggestion, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items, ok := r.suggestions[FileKey(repoRoot, fileName)]
	if !ok {
		return nil, false
	}
	return append([]Suggestion(nil), items...), true
}

// AllSuggestions returns all suggestions stored in the run across all files, deterministically ordered by
// file and collision key.
func (r *Run) AllSuggestions() []Suggestion {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var all []Suggestion
	for _, items := range r.suggestions {
		all = append(all, items...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].File != all[j].File {
			return all[i].File < all[j].File
		}
		return all[i].CollisionKey < all[j].CollisionKey
	})
	return all
}

// FindSuggestion locates one stored suggestion by repository + file + collision identity.
func (r *Run) FindSuggestion(repoRoot, fileName, collisionKey string) (Suggestion, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items, ok := r.suggestions[FileKey(repoRoot, fileName)]
	if !ok {
		return Suggestion{}, false
	}
	for _, item := range items {
		if item.CollisionKey == collisionKey {
			return item, true
		}
	}
	return Suggestion{}, false
}

// TryBeginSuggestion atomically registers an in-flight generation for the given run-unique suggestion key.
func (r *Run) TryBeginSuggestion(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, busy := r.inFlight[key]; busy {
		return false
	}
	r.inFlight[key] = struct{}{}
	return true
}

// EndSuggestion releases an in-flight generation registration.
func (r *Run) EndSuggestion(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.inFlight, key)
}
