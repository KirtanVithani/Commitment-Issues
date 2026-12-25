package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"CommitIssues/internal/ai"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/semantic"
	"CommitIssues/internal/settings"
)

func (s *Server) handleAISettings(w http.ResponseWriter, _ *http.Request) {
	writeData(w, struct {
		Current   settings.View `json:"current"`
		Providers []ai.Spec     `json:"providers"`
	}{s.settings.View(), ai.Catalog()})
}

func (s *Server) handleAISave(w http.ResponseWriter, r *http.Request) {
	var update settings.Update
	if !decodeJSONBody(w, r, &update) {
		return
	}
	if err := s.settings.Save(update); err != nil {
		writeError(w, http.StatusBadRequest, "AI_CONFIG_INVALID", err.Error())
		return
	}
	writeData(w, s.settings.View())
}

func (s *Server) previewConfig(w http.ResponseWriter, r *http.Request) (ai.Config, bool) {
	var update settings.Update
	if !decodeJSONBody(w, r, &update) {
		return ai.Config{}, false
	}
	cfg, err := s.settings.Preview(update)
	if err != nil {
		writeError(w, http.StatusBadRequest, "AI_CONFIG_INVALID", err.Error())
		return ai.Config{}, false
	}
	return cfg, true
}

func (s *Server) handleAIModels(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.previewConfig(w, r)
	if !ok {
		return
	}
	cfg.RequestTimeout = 15 * time.Second
	models, err := ai.ListModels(r.Context(), cfg)
	if err != nil {
		writeAIError(w, err)
		return
	}
	writeData(w, models)
}

// handleAITest sends one tiny conflict so the user knows the whole path works before relying on it.
func (s *Server) handleAITest(w http.ResponseWriter, r *http.Request) {
	allowSlowResponse(w)
	cfg, ok := s.previewConfig(w, r)
	if !ok {
		return
	}
	cfg.RetryCount = 0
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
	answer, err := ai.ResolveCollisionWithRetry(r.Context(), cfg, resolver, semantic.DiffItem{
		Type: "COLLISION", Kind: "Function", Name: "limit", File: "limit.js",
		BaseContent: "  return 10", OurContent: "  return 20", TheirContent: "  return 10 // per minute",
	}, promptcontext.PromptContextIR{Context: "A connection test. Any valid merge is fine."})
	if err != nil {
		writeAIError(w, err)
		return
	}
	writeData(w, struct {
		Millis int64  `json:"millis"`
		Code   string `json:"code"`
	}{time.Since(start).Milliseconds(), answer.SuggestedCode})
}

type detected struct {
	ID     string   `json:"id"`
	Models []string `json:"models"`
}

// handleAIDetect looks for model servers already running on this computer.
func (s *Server) handleAIDetect(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
	defer cancel()
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		found = []detected{}
	)
	for _, spec := range ai.Catalog() {
		if !spec.Local || spec.ID == "custom" {
			continue
		}
		wg.Go(func() {
			models, err := ai.ListModels(ctx, ai.Default(spec.ID))
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			found = append(found, detected{spec.ID, models})
		})
	}
	wg.Wait()
	writeData(w, found)
}
