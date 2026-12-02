package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/fileutil"
	"CommitIssues/internal/git"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/runstate"
	"CommitIssues/internal/semantic"
)

func TestCORS_LoopbackOnlyAndVaryOrigin(t *testing.T) {
	handler := NewHandler(runstate.NewRun(), runstate.NewHistory(10))

	routes := []string{
		"/api/repository",
		"/api/compare",
		"/api/analysis/refresh",
		"/api/resolutions",
		"/api/git/branches",
	}
	for _, path := range routes {
		reqAllow := httptest.NewRequest(http.MethodGet, path, nil)
		reqAllow.Header.Set("Origin", "http://localhost:5173")
		rrAllow := httptest.NewRecorder()
		handler.ServeHTTP(rrAllow, reqAllow)
		if got := rrAllow.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
			t.Errorf("%s loopback origin: got ACAO=%q, want %q", path, got, "http://localhost:5173")
		}
		if vary := rrAllow.Header().Get("Vary"); !strings.Contains(vary, "Origin") {
			t.Errorf("%s expected Vary: Origin, got %q", path, vary)
		}

		reqEvil := httptest.NewRequest(http.MethodGet, path, nil)
		reqEvil.Header.Set("Origin", "https://evil.example")
		rrEvil := httptest.NewRecorder()
		handler.ServeHTTP(rrEvil, reqEvil)
		if got := rrEvil.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("%s untrusted origin: expected empty ACAO, got %q", path, got)
		}
	}
}

func TestSecurityHeaders_IncludesCSP(t *testing.T) {
	handler := NewHandler(runstate.NewRun(), runstate.NewHistory(10))
	req := httptest.NewRequest(http.MethodGet, "/api/repository", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if csp := rr.Header().Get("Content-Security-Policy"); csp == "" {
		t.Fatal("expected Content-Security-Policy header on responses")
	}
}

func TestJSONBodyLimit_RejectsOversizedPayload(t *testing.T) {
	handler := NewHandler(runstate.NewRun(), runstate.NewHistory(10))
	big := bytes.Repeat([]byte("a"), 3*1024*1024)
	body := append([]byte(`{"repositoryRoot":"`), big...)
	body = append(body, []byte(`","oursRef":"a","theirsRef":"b"}`)...)

	req := httptest.NewRequest(http.MethodPost, "/api/compare", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest && rr.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 400 or 413 for oversized JSON body, got %d", rr.Code)
	}
}

func TestHandleRevert_IgnoresClientPreApplyContent(t *testing.T) {
	content := "<<<<<<< ours\nfn_ours();\n=======\nfn_theirs();\n>>>>>>> theirs\n"
	repo, run, handler, _ := setupTestServerWithConflict(t, "revert.js", content)

	analysis, _ := run.GetAnalysis(repo, "revert.js")
	res := resolutions.Resolution{
		ID:             resolutions.NewID(),
		SuggestionID:   "sug-revert",
		RunID:          run.ID,
		Repository:     repo,
		File:           "revert.js",
		Revision:       1,
		RegionID:       "0",
		Replacement:    "fn_merged();\n",
		ContentHash:    analysis.ContentHash,
		ContextHash:    analysis.RegionContextHashes["0"],
		Status:         resolutions.StatusApproved,
		ApprovalStatus: resolutions.ApprovalApproved,
		CreatedAt:      time.Now().UTC(),
	}
	res = run.SaveResolution(res)

	recApply := doPostJSON(t, handler, "/api/resolutions/"+res.ID+"/apply", map[string]any{
		"resolutionId":       res.ID,
		"repositoryRoot":     repo,
		"file":               "revert.js",
		"suggestionRevision": 1,
	})
	if recApply.Code != http.StatusOK {
		t.Fatalf("apply failed: %d: %s", recApply.Code, recApply.Body.String())
	}

	// Attacker supplies arbitrary preApplyContent and postApplyHash.
	recRevert := doPostJSON(t, handler, "/api/resolutions/"+res.ID+"/revert", map[string]any{
		"resolutionId":    res.ID,
		"repositoryRoot":  repo,
		"file":            "revert.js",
		"preApplyContent": []byte("PWND_OVERWRITE"),
		"postApplyHash":   "bogus",
	})
	if recRevert.Code != http.StatusOK {
		t.Fatalf("expected revert using server snapshot to succeed (ignoring attacker fields), got %d: %s", recRevert.Code, recRevert.Body.String())
	}

	onDisk, err := os.ReadFile(filepath.Join(repo, "revert.js"))
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != content {
		t.Fatalf("expected server snapshot restored, got on-disk content:\n%s", string(onDisk))
	}
}

func TestHandleApply_ReturnsAppliedResolutionIDs(t *testing.T) {
	content := "<<<<<<< ours\nfn_one();\nfn_two();\n=======\nfn_t1();\nfn_t2();\n>>>>>>> theirs\n"
	repo, run, handler, _ := setupTestServerWithConflict(t, "pair.js", content)
	analysis, _ := run.GetAnalysis(repo, "pair.js")

	s1 := runstate.Suggestion{
		ID:           runstate.SuggestionKey(repo, "pair.js", "k1"),
		Repository:   repo,
		File:         "pair.js",
		CollisionKey: "k1",
		RegionID:     "0",
		Status:       runstate.StatusComplete,
		Collision:    semantic.DiffItem{OurContent: "fn_one();"},
	}
	s2 := runstate.Suggestion{
		ID:           runstate.SuggestionKey(repo, "pair.js", "k2"),
		Repository:   repo,
		File:         "pair.js",
		CollisionKey: "k2",
		RegionID:     "0",
		Status:       runstate.StatusComplete,
		Collision:    semantic.DiffItem{OurContent: "fn_two();"},
	}
	run.SaveSuggestion(repo, s1)
	run.SaveSuggestion(repo, s2)

	r1 := run.SaveResolution(resolutions.Resolution{
		ID:             resolutions.NewID(),
		SuggestionID:   s1.ID,
		RunID:          run.ID,
		Repository:     repo,
		File:           "pair.js",
		CollisionKey:   "k1",
		Revision:       1,
		RegionID:       "0",
		Replacement:    "fn_one_merged();",
		ContentHash:    analysis.ContentHash,
		ContextHash:    analysis.RegionContextHashes["0"],
		Status:         resolutions.StatusApproved,
		ApprovalStatus: resolutions.ApprovalApproved,
		CreatedAt:      time.Now().UTC(),
	})
	r2 := run.SaveResolution(resolutions.Resolution{
		ID:             resolutions.NewID(),
		SuggestionID:   s2.ID,
		RunID:          run.ID,
		Repository:     repo,
		File:           "pair.js",
		CollisionKey:   "k2",
		Revision:       1,
		RegionID:       "0",
		Replacement:    "fn_two_merged();",
		ContentHash:    analysis.ContentHash,
		ContextHash:    analysis.RegionContextHashes["0"],
		Status:         resolutions.StatusApproved,
		ApprovalStatus: resolutions.ApprovalApproved,
		CreatedAt:      time.Now().UTC(),
	})

	rec := doPostJSON(t, handler, "/api/resolutions/"+r1.ID+"/apply", map[string]any{
		"resolutionId":       r1.ID,
		"repositoryRoot":     repo,
		"file":               "pair.js",
		"suggestionRevision": 1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("apply failed: %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Success              bool     `json:"success"`
		AppliedResolutionIDs []string `json:"appliedResolutionIds"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.AppliedResolutionIDs) != 2 {
		t.Fatalf("expected 2 appliedResolutionIds ([%s, %s]), got %v", r1.ID, r2.ID, resp.AppliedResolutionIDs)
	}
}

func TestHandlePreview_RecordsActualPreviousStatus(t *testing.T) {
	content := "<<<<<<< ours\nfn_ours();\n=======\nfn_theirs();\n>>>>>>> theirs\n"
	repo, run, handler, _ := setupTestServerWithConflict(t, "prev.js", content)
	analysis, _ := run.GetAnalysis(repo, "prev.js")

	res := run.SaveResolution(resolutions.Resolution{
		ID:          resolutions.NewID(),
		RunID:       run.ID,
		Repository:  repo,
		File:        "prev.js",
		Revision:    1,
		RegionID:    "0",
		Replacement: "fn_ok();\n",
		ContentHash: analysis.ContentHash,
		ContextHash: analysis.RegionContextHashes["0"],
		Status:      resolutions.StatusPreviewed,
		CreatedAt:   time.Now().UTC(),
	})

	rec := doPostJSON(t, handler, "/api/resolutions/"+res.ID+"/preview", map[string]any{
		"resolutionId":       res.ID,
		"repositoryRoot":     repo,
		"file":               "prev.js",
		"suggestionRevision": 1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("preview failed: %d: %s", rec.Code, rec.Body.String())
	}
	events := run.ResolutionEvents(res.ID)
	if len(events) == 0 || events[len(events)-1].PreviousStatus != resolutions.StatusPreviewed {
		t.Fatalf("expected audit event PreviousStatus=%q, got %+v", resolutions.StatusPreviewed, events)
	}
}

func TestHandleAnalysisRefresh_RejectsEscapeAndPropagatesErrors(t *testing.T) {
	content := "<<<<<<< ours\na\n=======\nb\n>>>>>>> theirs\n"
	repo, _, handler, _ := setupTestServerWithConflict(t, "f.js", content)

	recEscape := doPostJSON(t, handler, "/api/analysis/refresh", map[string]any{
		"repositoryRoot": repo,
		"file":           "../outside.js",
	})
	if recEscape.Code == http.StatusOK {
		t.Fatalf("expected path escape rejected on /api/analysis/refresh, got 200")
	}

	recMissing := doPostJSON(t, handler, "/api/analysis/refresh", map[string]any{
		"repositoryRoot": repo,
		"file":           "does-not-exist.js",
	})
	if recMissing.Code == http.StatusOK {
		t.Fatalf("expected missing file error on /api/analysis/refresh, got 200")
	}

	otherRepo := t.TempDir()
	recForeign := doPostJSON(t, handler, "/api/analysis/refresh", map[string]any{
		"repositoryRoot": otherRepo,
		"file":           "f.js",
	})
	if recForeign.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unregistered repository on /api/analysis/refresh, got %d (%s)", recForeign.Code, recForeign.Body.String())
	}

	recCompare := doPostJSON(t, handler, "/api/compare", map[string]any{
		"repositoryRoot": otherRepo,
		"oursRef":        "main",
		"theirsRef":      "feature",
	})
	if recCompare.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unregistered repository on /api/compare, got %d", recCompare.Code)
	}

	reqBranches := httptest.NewRequest(http.MethodGet, "/api/git/branches?repositoryRoot="+otherRepo, nil)
	rrBranches := httptest.NewRecorder()
	handler.ServeHTTP(rrBranches, reqBranches)
	if rrBranches.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unregistered repository on /api/git/branches, got %d", rrBranches.Code)
	}

	_ = fileutil.ParserVersion
	_ = git.SourceInline
	_ = promptcontext.FileAnalysis{}
}
