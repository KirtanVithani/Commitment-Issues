package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"CommitIssues/internal/api"
	"CommitIssues/internal/runstate"
	"CommitIssues/internal/semantic"
)

func TestRepoGraphAPI(t *testing.T) {
	run := runstate.NewRun()
	run.SetRepositoryMetadata(runstate.RepositoryMetadata{
		Name: "test-repo",
		Path: "/test/repo",
	})

	expectedGraph := semantic.RepoGraph{
		Nodes: []semantic.RepoNode{
			{ID: "file__a_js", Kind: "file", File: "a.js"},
			{ID: "file__b_js", Kind: "file", File: "b.js"},
		},
		Edges: []semantic.RepoEdge{
			{ID: "e1", Source: "file__a_js", Target: "file__b_js", Type: semantic.EdgeImports},
		},
	}
	run.RegisterRepoGraph("/test/repo", expectedGraph)

	handler := api.NewHandler(run, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/graph/repo", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp struct {
		Success bool               `json:"success"`
		Data    semantic.RepoGraph `json:"data"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if !resp.Success {
		t.Errorf("expected success: true")
	}
	if len(resp.Data.Nodes) != 2 || len(resp.Data.Edges) != 1 {
		t.Errorf("unexpected graph payload: %+v", resp.Data)
	}
}

