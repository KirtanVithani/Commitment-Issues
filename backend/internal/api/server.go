// Package api serves the conflict map, the resolution workflow and the embedded web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"CommitIssues/internal/ai"
	"CommitIssues/internal/compare"
	"CommitIssues/internal/engine"
	"CommitIssues/internal/mergemap"
	"CommitIssues/internal/runstate"
	"CommitIssues/internal/settings"
	"CommitIssues/internal/suggestions"
)

const (
	// ShutdownTimeout bounds how long in-flight requests may drain.
	ShutdownTimeout  = 10 * time.Second
	maxJSONBodyBytes = 1 << 20
)

type (
	RepositoryMetadata = runstate.RepositoryMetadata
	SuggestionItem     = runstate.Suggestion
)

// Options configures a Server. Zero values are replaced with working defaults.
type Options struct {
	Run      *runstate.Run
	History  *runstate.History
	Settings *settings.Store
	Engine   *engine.Config
	// OnListen is called with the address of the web app once it accepts connections.
	OnListen func(url string)
}

// Server owns the state of one running workspace.
type Server struct {
	run      *runstate.Run
	history  *runstate.History
	settings *settings.Store
	engine   engine.Config
	events   *hub
	onListen func(url string)

	mapMu       sync.Mutex
	mapRevision int64
	mapJSON     []byte
	lanes       mergemap.Cache

	doneMu sync.Mutex
	done   map[string]mergemap.File

	compareMu  sync.RWMutex
	comparison *compare.Result

	bases sync.Map
}

// NewServer builds a Server.
func NewServer(opts Options) *Server {
	s := &Server{
		run: opts.Run, history: opts.History, settings: opts.Settings, onListen: opts.OnListen,
		events: newHub(), done: make(map[string]mergemap.File), mapRevision: -1,
	}
	if s.run == nil {
		s.run = runstate.NewRun()
	}
	if s.history == nil {
		s.history = runstate.NewHistory(runstate.DefaultHistoryLimit)
	}
	if s.settings == nil {
		s.settings, _ = settings.Open()
	}
	if opts.Engine != nil {
		s.engine = *opts.Engine
	} else {
		s.engine = engine.DefaultConfig()
	}
	return s
}

// Handler returns the full HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	registerStatic(mux)

	mux.HandleFunc("/api/repository", s.handleRepository)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/map", s.handleMap)
	mux.HandleFunc("GET /api/node", s.handleNode)
	mux.HandleFunc("GET /api/usages", s.handleUsages)
	mux.HandleFunc("GET /api/activity", s.handleActivity)
	mux.HandleFunc("POST /api/conflicts/resolve", s.handleResolve)
	mux.HandleFunc("POST /api/conflicts/undo", s.handleUndo)
	mux.HandleFunc("POST /api/conflicts/suggest", s.handleSuggest)
	mux.HandleFunc("POST /api/files/stage", s.handleStage)
	mux.HandleFunc("POST /api/files/choose", s.handleChoose)
	mux.HandleFunc("GET /api/ai", s.handleAISettings)
	mux.HandleFunc("POST /api/ai", s.handleAISave)
	mux.HandleFunc("POST /api/ai/models", s.handleAIModels)
	mux.HandleFunc("POST /api/ai/test", s.handleAITest)
	mux.HandleFunc("POST /api/ai/detect", s.handleAIDetect)
	mux.HandleFunc("POST /api/compare/map", s.handleCompareMap)
	mux.HandleFunc("/api/suggestions", s.handleSuggestions)
	mux.HandleFunc("/api/history", func(w http.ResponseWriter, r *http.Request) {
		writeData(w, s.history.List())
	})
	s.registerResolutionHandlers(mux)
	mux.HandleFunc("/api/analysis/refresh", s.handleAnalysisRefresh)
	registerCompareHandlers(mux, s.run)
	registerGitRefHandlers(mux, s.run)

	return recoverMiddleware(corsMiddleware(securityHeadersMiddleware(mux)))
}

// ListenAndServe blocks until ctx is cancelled, then drains in-flight requests.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	allowedHosts := make(map[string]bool, len(loopbackHostNames)+1)
	for name := range loopbackHostNames {
		allowedHosts[name] = true
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		if host = strings.ToLower(strings.Trim(host, "[]")); host != "" {
			allowedHosts[host] = true
		}
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           hostGuardMiddleware(s.Handler(), allowedHosts),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	srv.RegisterOnShutdown(s.events.close)

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if s.onListen != nil {
		s.onListen("http://" + listener.Addr().String())
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()

	select {
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		defer cancel()
		return srv.Shutdown(drain)
	case err := <-failed:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func (s *Server) handleRepository(w http.ResponseWriter, r *http.Request) {
	s.awaitFirstAnalysis(r.Context())
	writeJSON(w, http.StatusOK, struct {
		Success    bool               `json:"success"`
		Data       RepositoryMetadata `json:"data"`
		CacheStats any                `json:"cacheStats,omitempty"`
	}{Success: true, Data: s.run.GetRepositoryMetadata(), CacheStats: s.run.GetCacheStats()})
}

func (s *Server) handleSuggestions(w http.ResponseWriter, r *http.Request) {
	allowSlowResponse(w)
	ctx := r.Context()
	s.awaitFirstAnalysis(ctx)
	generator := &suggestions.Generator{Cfg: s.settings.Config(), History: s.history}
	var (
		result suggestions.Result
		err    error
	)
	if file := r.URL.Query().Get("file"); file != "" {
		result, err = generator.GenerateForFile(ctx, s.run, "", file)
	} else {
		result, err = generator.GenerateForRun(ctx, s.run)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		if !errors.Is(ctxErr, context.Canceled) {
			writeError(w, http.StatusGatewayTimeout, "TIMEOUT", "suggestion generation exceeded its deadline")
		}
		return
	}
	if err != nil {
		writeAIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Success bool              `json:"success"`
		Data    []SuggestionItem  `json:"data"`
		Meta    *suggestions.Meta `json:"meta,omitempty"`
	}{Success: true, Data: result.Suggestions, Meta: &result.Meta})
}

// writeAIError maps provider failures to a status the UI can explain.
func writeAIError(w http.ResponseWriter, err error) {
	typed := ai.AsError(err)
	switch typed.Code {
	case ai.CodeProviderUnavailable, ai.CodeModelMissing, ai.CodeAPIKeyMissing,
		ai.CodeProviderUnsupported, ai.CodeConfigInvalid, ai.CodeBaseURLInvalid:
		writeError(w, http.StatusServiceUnavailable, string(typed.Code), typed.Error())
	case ai.CodeTimeout:
		writeError(w, http.StatusGatewayTimeout, string(typed.Code), typed.Error())
	case ai.CodeHTTPError, ai.CodeMalformedJSON, ai.CodeSchemaInvalid, ai.CodeEmptyResponse, ai.CodeResponseTooLarge, ai.CodePromptTooLarge:
		writeError(w, http.StatusBadGateway, string(typed.Code), typed.Error())
	default:
		if strings.Contains(err.Error(), "no analysis") {
			writeError(w, http.StatusNotFound, "ANALYSIS_NOT_FOUND", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "SUGGESTION_ERROR", typed.Error())
	}
}

// allowSlowResponse lifts the write deadline for calls that wait on a language model.
func allowSlowResponse(w http.ResponseWriter) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
}

type errorResponse struct {
	Success bool `json:"success"`
	Error   struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeData(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, struct {
		Success bool `json:"success"`
		Data    any  `json:"data"`
	}{true, data})
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	response := errorResponse{}
	response.Error.Code, response.Error.Message = code, message
	writeJSON(w, status, response)
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
				fmt.Sprintf("request body exceeds %d byte limit", maxJSONBodyBytes))
			return false
		}
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body: "+err.Error())
		return false
	}
	return true
}
