package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"CommitIssues/internal/ai"
	"CommitIssues/internal/apply"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/git"
	"CommitIssues/internal/mergemap"
	"CommitIssues/internal/parser"
	"CommitIssues/internal/patch"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/safeguard"
	"CommitIssues/internal/semantic"
	"CommitIssues/internal/validation"
	"CommitIssues/internal/verification"
)

type target struct {
	RepositoryRoot string `json:"repositoryRoot"`
	File           string `json:"file"`
}

type mapResponse struct {
	Success    bool               `json:"success"`
	Revision   int64              `json:"revision"`
	Repository RepositoryMetadata `json:"repository"`
	Data       mergemap.Map       `json:"data"`
}

func (s *Server) handleMap(w http.ResponseWriter, r *http.Request) {
	revision := s.run.Revision()
	if r.URL.Query().Get("since") == strconv.FormatInt(revision, 10) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mapMu.Lock()
	defer s.mapMu.Unlock()
	if s.mapRevision != revision {
		m := s.lanes.Build(s.run.AllAnalyses(), s.run.AllResolutions())
		s.doneMu.Lock()
		for _, file := range s.done {
			m.Files = append(m.Files, file)
		}
		s.doneMu.Unlock()
		body, err := json.Marshal(mapResponse{true, revision, s.run.GetRepositoryMetadata(), m})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "MAP_ERROR", err.Error())
			return
		}
		s.mapRevision, s.mapJSON = revision, body
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(s.mapJSON)
}

// nodeDetail carries the source text the inspector shows for one node.
type nodeDetail struct {
	File        string              `json:"file"`
	Repo        string              `json:"repo"`
	Name        string              `json:"name"`
	Region      string              `json:"region,omitempty"`
	Line        int                 `json:"line"`
	EndLine     int                 `json:"endLine,omitempty"`
	OursLabel   string              `json:"oursLabel,omitempty"`
	TheirsLabel string              `json:"theirsLabel,omitempty"`
	Base        string              `json:"base"`
	Ours        string              `json:"ours"`
	Theirs      string              `json:"theirs"`
	Result      string              `json:"result,omitempty"`
	HasBase     bool                `json:"hasBase"`
	Before      []string            `json:"before,omitempty"`
	After       []string            `json:"after,omitempty"`
	ContentHash string              `json:"contentHash,omitempty"`
	CanUndo     bool                `json:"canUndo,omitempty"`
	Diagnostics []parser.Diagnostic `json:"diagnostics,omitempty"`
}

const contextLines = 8

func (s *Server) handleNode(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	id, file, repo := query.Get("id"), query.Get("file"), query.Get("repo")
	if query.Get("view") == "compare" {
		s.handleCompareNode(w, id, file)
		return
	}
	if resolution, ok := s.run.GetResolution(query.Get("resolution")); ok {
		writeData(w, nodeDetail{
			File: resolution.File, Repo: resolution.Repository, Line: resolution.StartLine,
			Base: resolution.Base, Ours: resolution.Ours, Theirs: resolution.Theirs, Result: resolution.Replacement,
			HasBase: resolution.Base != "", CanUndo: s.canUndo(resolution),
		})
		return
	}
	analysis, ok := s.run.GetAnalysis(repo, file)
	if !ok {
		writeError(w, http.StatusNotFound, "NODE_NOT_FOUND", file+" is no longer in conflict")
		return
	}
	detail := nodeDetail{File: file, Repo: repo, ContentHash: analysis.ContentHash}
	if regionID := query.Get("region"); regionID != "" {
		region, ok := mergemap.FindRegion(analysis.ConflictRegions, regionID)
		if !ok {
			writeError(w, http.StatusNotFound, "NODE_NOT_FOUND", "this conflict no longer exists")
			return
		}
		name, _, _ := mergemap.Enclosing(analysis, region)
		detail.Name, detail.Region = name, regionID
		detail.Line, detail.EndLine = region.StartLine, region.EndLine
		detail.OursLabel, detail.TheirsLabel = region.OursLabel, region.TheirsLabel
		detail.Ours, detail.Theirs = region.Ours, region.Theirs
		detail.Base, detail.HasBase = s.baseOf(r.Context(), analysis, region)
		detail.Before, detail.After = surrounding(filepath.Join(repo, filepath.FromSlash(file)), region)
		writeData(w, detail)
		return
	}
	if item, ok := mergemap.FindSymbol(analysis, id); ok {
		detail.Name, detail.Line = item.Name, item.Line
		detail.Base, detail.HasBase = item.BaseContent, item.BaseContent != ""
		detail.Ours, detail.Theirs = item.OurContent, item.TheirContent
		writeData(w, detail)
		return
	}
	if mergemap.NeedsFileChoice(analysis) && !analysis.Binary {
		detail.Base, detail.HasBase = analysis.Base, analysis.Base != ""
		detail.Ours, detail.Theirs = analysis.Ours, analysis.Theirs
	}
	detail.Name, detail.Line = filepath.Base(file), 1
	writeData(w, detail)
}

func (s *Server) baseOf(ctx context.Context, analysis promptcontext.FileAnalysis, region git.ConflictRegion) (string, bool) {
	if region.HasBase {
		return region.Base, true
	}
	if !analysis.Staged || analysis.Kind != git.KindContent {
		return "", false
	}
	key := analysis.Repository + "|" + analysis.File + "|" + analysis.ContentHash
	cached, ok := s.bases.Load(key)
	if !ok {
		bases, err := git.BaseSections(ctx, analysis.Base, analysis.Ours, analysis.Theirs, analysis.ConflictRegions)
		if err != nil {
			return "", false
		}
		cached = bases
		s.bases.Store(key, bases)
	}
	bases := cached.([]string)
	if region.Index >= len(bases) {
		return "", false
	}
	return bases[region.Index], true
}

func surrounding(path string, region git.ConflictRegion) (before, after []string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if region.StartLine < 1 || region.EndLine > len(lines) {
		return nil, nil
	}
	return lines[max(0, region.StartLine-1-contextLines) : region.StartLine-1], lines[region.EndLine:min(len(lines), region.EndLine+contextLines)]
}

func (s *Server) handleUsages(w http.ResponseWriter, r *http.Request) {
	repo := resolveRunRepo(s.run, r.URL.Query().Get("repo"))
	if !ensureRepoAllowed(w, s.run, repo) {
		return
	}
	usages, err := git.FindUsages(r.Context(), repo, r.URL.Query().Get("name"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "USAGES_ERROR", err.Error())
		return
	}
	writeData(w, usages)
}

// locate validates a client-supplied file and returns its analysis.
func (s *Server) locate(w http.ResponseWriter, t target) (promptcontext.FileAnalysis, string, bool) {
	fail := func(err error) (promptcontext.FileAnalysis, string, bool) {
		writeResolutionError(w, err)
		return promptcontext.FileAnalysis{}, "", false
	}
	repo, err := safeguard.VerifyRepository(t.RepositoryRoot)
	if err != nil {
		return fail(err)
	}
	if !ensureRepoAllowed(w, s.run, repo) {
		return promptcontext.FileAnalysis{}, "", false
	}
	path, err := safeguard.VerifyFilePath(repo, t.File)
	if err != nil {
		return fail(err)
	}
	analysis, ok := s.run.GetAnalysis(repo, t.File)
	if !ok {
		writeError(w, http.StatusNotFound, "ANALYSIS_NOT_FOUND", t.File+" is not in conflict")
		return promptcontext.FileAnalysis{}, "", false
	}
	return analysis, path, true
}

var resolveSources = []string{"ours", "theirs", "both", "base", "manual", "ai"}

// handleResolve writes the user's choice for one conflict. The request itself is the approval;
// every staleness and path check of the resolution workflow still applies.
func (s *Server) handleResolve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		target
		Region      string `json:"region"`
		ContentHash string `json:"contentHash"`
		Source      string `json:"source"`
		Content     string `json:"content"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if !slices.Contains(resolveSources, req.Source) {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "source must be one of "+strings.Join(resolveSources, ", "))
		return
	}
	analysis, path, ok := s.locate(w, req.target)
	if !ok {
		return
	}
	region, ok := mergemap.FindRegion(analysis.ConflictRegions, req.Region)
	if !ok {
		writeError(w, http.StatusConflict, string(resolutions.CodeStaleFile), "this conflict no longer exists; reload to see the current state")
		return
	}
	base, _ := s.baseOf(r.Context(), analysis, region)
	content := chosenText(req.Source, req.Content, region, base)

	saved := s.run.SaveResolution(resolutions.Resolution{
		RunID: s.run.ID, Repository: analysis.Repository, File: analysis.File, Revision: 1,
		RegionID: strconv.Itoa(region.Index), StartLine: region.StartLine, EndLine: region.EndLine,
		ContentHash: analysis.ContentHash, ContextHash: analysis.RegionContextHashes[strconv.Itoa(region.Index)],
		Base: base, Ours: region.Ours, Theirs: region.Theirs, Replacement: content, Exact: true, Source: req.Source,
		Status: resolutions.StatusApproved, ApprovalStatus: resolutions.ApprovalApproved,
		ValidationStatus: resolutions.ValidationNotRun, CreatedAt: time.Now().UTC(), ApprovedAt: time.Now().UTC(),
	})
	result, err := apply.Apply(r.Context(), s.run, analysis, apply.ApplyRequest{
		ResolutionID: saved.ID, RepositoryRoot: analysis.Repository, File: analysis.File,
		SuggestionRevision: 1, ExpectedContentHash: req.ContentHash,
	}, s.validationConfig(analysis.Repository))
	if err != nil {
		saved.Status, saved.ErrorMessage = resolutions.StatusFailed, err.Error()
		s.run.SaveResolution(saved)
		writeResolutionError(w, err)
		return
	}
	if err := s.reload(r.Context(), analysis.Repository, analysis.File); err != nil {
		writeError(w, http.StatusInternalServerError, "REFRESH_FAILED", err.Error())
		return
	}
	writeData(w, struct {
		ResolutionID     string `json:"resolutionId"`
		Remaining        int    `json:"remaining"`
		SyntaxWarning    string `json:"syntaxWarning,omitempty"`
		ValidationStatus string `json:"validationStatus,omitempty"`
		ValidationOutput string `json:"validationOutput,omitempty"`
	}{saved.ID, s.remaining(analysis), syntaxWarning(path, analysis.File), result.Resolution.ValidationStatus, result.Resolution.ValidationOutput})
}

func (s *Server) remaining(a promptcontext.FileAnalysis) int {
	current, _ := s.run.GetAnalysis(a.Repository, a.File)
	return len(current.ConflictRegions)
}

func chosenText(source, content string, region git.ConflictRegion, base string) string {
	switch source {
	case "ours":
		return region.Ours
	case "theirs":
		return region.Theirs
	case "base":
		return base
	case "both":
		if region.Ours == "" || region.Theirs == "" {
			return region.Ours + region.Theirs
		}
		return region.Ours + "\n" + region.Theirs
	}
	content = strings.TrimSuffix(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if strings.HasSuffix(region.Ours, "\r") || strings.HasSuffix(region.Theirs, "\r") {
		if content != "" {
			content = strings.ReplaceAll(content, "\n", "\r\n") + "\r"
		}
	}
	return content
}

func syntaxWarning(path, file string) string {
	data, err := os.ReadFile(path)
	if err != nil || git.HasConflictMarkers(string(data), true) {
		return ""
	}
	if err := parser.ParseAndCheckSyntax(file, data); err != nil {
		return "The file no longer has conflicts, but the parser reports a syntax error in it."
	}
	return ""
}

func (s *Server) validationConfig(repo string) *validation.Config {
	cfg := s.run.GetValidationConfig()
	if cfg == nil {
		env := validation.ConfigFromEnv()
		if len(env.AllowList) == 0 {
			return nil
		}
		cfg = &env
	}
	if cfg.RepoRoot == "" {
		cfg.RepoRoot = repo
	}
	if cfg.WorkDir == "" {
		cfg.WorkDir = repo
	}
	return cfg
}

// canUndo is true only for the newest write to a file, because undo restores that file's previous bytes.
func (s *Server) canUndo(r resolutions.Resolution) bool {
	if r.Status != resolutions.StatusApplied && r.Status != resolutions.StatusValidationFailed {
		return false
	}
	for _, other := range s.run.ResolutionsFor(r.Repository, r.File) {
		if other.ID != r.ID && other.Status == resolutions.StatusApplied && other.AppliedAt.After(r.AppliedAt) {
			return false
		}
	}
	_, open := s.run.GetAnalysis(r.Repository, r.File)
	return open
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		target
		ResolutionID string `json:"resolutionId"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	analysis, _, ok := s.locate(w, req.target)
	if !ok {
		return
	}
	if resolution, found := s.run.GetResolution(req.ResolutionID); found && !s.canUndo(resolution) {
		writeError(w, http.StatusConflict, string(resolutions.CodeRollbackFailure), "undo the most recent change to this file first")
		return
	}
	if _, err := apply.Rollback(r.Context(), s.run, apply.RollbackRequest{
		ResolutionID: req.ResolutionID, RepositoryRoot: analysis.Repository, File: analysis.File,
	}); err != nil {
		writeResolutionError(w, err)
		return
	}
	if err := s.reload(r.Context(), analysis.Repository, analysis.File); err != nil {
		writeError(w, http.StatusInternalServerError, "REFRESH_FAILED", err.Error())
		return
	}
	writeData(w, struct{}{})
}

func (s *Server) handleStage(w http.ResponseWriter, r *http.Request) {
	var req target
	if !decodeJSONBody(w, r, &req) {
		return
	}
	analysis, path, ok := s.locate(w, req)
	if !ok {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		writeError(w, http.StatusConflict, string(resolutions.CodeStaleFile), err.Error())
		return
	}
	if len(git.ParseConflictRegions(string(data)).Regions) > 0 && !bytes.ContainsRune(data, 0) {
		writeError(w, http.StatusConflict, "STILL_CONFLICTED", analysis.File+" still has unresolved conflicts")
		return
	}
	if mergemap.NeedsFileChoice(analysis) {
		writeError(w, http.StatusConflict, "STILL_CONFLICTED", "choose which side of "+analysis.File+" to keep")
		return
	}
	if err := git.Stage(r.Context(), analysis.Repository, analysis.File); err != nil {
		writeError(w, http.StatusInternalServerError, "STAGE_FAILED", err.Error())
		return
	}
	s.finish(analysis, "")
	writeData(w, struct{}{})
}

func (s *Server) handleChoose(w http.ResponseWriter, r *http.Request) {
	var req struct {
		target
		Side string `json:"side"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	analysis, _, ok := s.locate(w, req.target)
	if !ok {
		return
	}
	if !mergemap.NeedsFileChoice(analysis) {
		writeError(w, http.StatusConflict, "BAD_REQUEST", "resolve the conflicts inside "+analysis.File+" instead")
		return
	}
	if err := git.ChooseSide(r.Context(), analysis.Repository, analysis.File, req.Side); err != nil {
		writeError(w, http.StatusInternalServerError, "CHOOSE_FAILED", err.Error())
		return
	}
	s.finish(analysis, req.Side)
	writeData(w, struct{}{})
}

// finish keeps a settled file on the map after Git no longer reports it.
func (s *Server) finish(analysis promptcontext.FileAnalysis, source string) {
	lane := mergemap.Build([]promptcontext.FileAnalysis{analysis}, s.run.AllResolutions()).Files[0]
	lane.Kind = "done"
	lane.Resolved += lane.Conflicts
	lane.Conflicts = 0
	for i := range lane.Nodes {
		if lane.Nodes[i].Type == mergemap.TypeConflict {
			lane.Nodes[i].Type, lane.Nodes[i].Source = mergemap.TypeResolved, source
		}
	}
	s.doneMu.Lock()
	s.done[analysis.Repository+"|"+analysis.File] = lane
	s.doneMu.Unlock()
	s.run.RemoveAnalysis(analysis.Repository, analysis.File)
	s.changed()
}

type activityItem struct {
	ID     string    `json:"id"`
	File   string    `json:"file"`
	Line   int       `json:"line"`
	Source string    `json:"source"`
	Status string    `json:"status"`
	At     time.Time `json:"at"`
}

func (s *Server) handleActivity(w http.ResponseWriter, _ *http.Request) {
	items := []activityItem{}
	for _, r := range s.run.AllResolutions() {
		if r.AppliedAt.IsZero() {
			continue
		}
		at := r.AppliedAt
		if r.RevertedAt.After(at) {
			at = r.RevertedAt
		}
		source := r.Source
		if source == "" {
			source = "ai"
		}
		items = append(items, activityItem{r.ID, r.File, r.StartLine, source, r.Status, at})
	}
	slices.SortFunc(items, func(a, b activityItem) int { return b.At.Compare(a.At) })
	writeData(w, struct {
		Changes []activityItem `json:"changes"`
		Runs    any            `json:"runs"`
	}{items, s.history.List()})
}

// handleSuggest asks the chosen model to merge one conflict. Nothing is written to disk.
func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		target
		Region  string `json:"region"`
		Preview bool   `json:"preview"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	allowSlowResponse(w)
	analysis, path, ok := s.locate(w, req.target)
	if !ok {
		return
	}
	region, ok := mergemap.FindRegion(analysis.ConflictRegions, req.Region)
	if !ok {
		writeError(w, http.StatusConflict, string(resolutions.CodeStaleFile), "this conflict no longer exists")
		return
	}
	region.Base, _ = s.baseOf(r.Context(), analysis, region)
	collision, prompt := regionPrompt(analysis, region, path, s.engine.AITargetPromptTokens)
	if req.Preview {
		writeData(w, struct {
			Prompt string `json:"prompt"`
			Tokens int    `json:"tokens"`
		}{prompt.Context, prompt.EstimatedTokens + promptcontext.EstimateTokens(collision.BaseContent+collision.OurContent+collision.TheirContent)})
		return
	}
	cfg := s.settings.Config()
	if err := ai.CheckProvider(r.Context(), cfg, nil); err != nil {
		writeAIError(w, err)
		return
	}
	resolver, err := ai.GetResolver(cfg)
	if err != nil {
		writeAIError(w, err)
		return
	}
	start := time.Now()
	answer, err := ai.ResolveCollisionWithRetry(r.Context(), cfg, resolver, collision, prompt)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			writeAIError(w, err)
		}
		return
	}
	full := answer.SuggestedCode
	if data, err := os.ReadFile(path); err == nil {
		if proposed, err := patch.BuildProposedContent(string(data), region, answer.SuggestedCode); err == nil {
			full = proposed
		}
	}
	check := verification.EvaluateReplacement(analysis.File, answer.SuggestedCode, full, region)
	writeData(w, struct {
		Code        string                 `json:"code"`
		Explanation string                 `json:"explanation"`
		Score       int                    `json:"score"`
		Findings    []verification.Finding `json:"findings,omitempty"`
		Provider    string                 `json:"provider"`
		Model       string                 `json:"model"`
		Millis      int64                  `json:"millis"`
	}{answer.SuggestedCode, answer.Explanation, check.Score, check.Findings, cfg.Provider, cfg.Model, time.Since(start).Milliseconds()})
}

// regionPrompt gives the model the exact lines to replace plus the symbol around them and what it calls.
func regionPrompt(a promptcontext.FileAnalysis, region git.ConflictRegion, path string, budget int) (semantic.DiffItem, promptcontext.PromptContextIR) {
	name, kind, scope := mergemap.Enclosing(a, region)
	collision := semantic.DiffItem{
		Type: "COLLISION", Kind: kind, Name: name, File: a.File, Line: region.StartLine,
		BaseContent: region.Base, OurContent: region.Ours, TheirContent: region.Theirs,
	}
	var sections []string
	before, after := surrounding(path, region)
	sections = append(sections, fmt.Sprintf("File: %s\nLines directly before the conflict:\n%s\n\nLines directly after the conflict:\n%s",
		a.File, strings.Join(before, "\n"), strings.Join(after, "\n")))
	if symbol, ok := mergemap.EnclosingSymbol(a, region); ok {
		sections = append(sections,
			fmt.Sprintf("Complete %s %s on our side:\n%s", strings.ToLower(kind), name, symbol.OurContent),
			fmt.Sprintf("Complete %s %s on their side:\n%s", strings.ToLower(kind), name, symbol.TheirContent))
	}
	called := make(map[string]bool)
	for _, functions := range [][]parser.CodeElement{a.OurAST.Functions, a.TheirAST.Functions} {
		for _, fn := range functions {
			if fn.Name == name && fn.Scope == scope {
				for _, call := range fn.Calls {
					called[call[strings.LastIndexAny(call, ".:>")+1:]] = true
				}
			}
		}
	}
	for _, fn := range a.OurAST.Functions {
		if called[fn.Name] && fn.Name != name {
			sections = append(sections, fmt.Sprintf("Called %s %s:\n%s", strings.ToLower(fn.Kind), fn.Name, fn.Content))
		}
	}
	var text strings.Builder
	for i, section := range sections {
		if i > 0 && budget > 0 && promptcontext.EstimateTokens(text.String())+promptcontext.EstimateTokens(section) > budget {
			break
		}
		text.WriteString(section + "\n\n")
	}
	context := strings.TrimSpace(text.String())
	return collision, promptcontext.PromptContextIR{Files: []string{a.File}, Context: context, EstimatedTokens: promptcontext.EstimateTokens(context)}
}
