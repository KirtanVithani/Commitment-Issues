package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	ai "CommitIssues/internal/ai"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/runstate"
	semantic "CommitIssues/internal/semantic"
	"CommitIssues/internal/suggestions"
)

// staticFS is set by SetStaticFS when the binary embeds the frontend.
// When nil, the server falls back to serving from ../frontend/dist on disk.
var staticFS fs.FS

// SetStaticFS configures an embedded filesystem for the SPA.
// Call this before StartGraphServer when the binary embeds the frontend.
func SetStaticFS(fsys fs.FS) {
	staticFS = fsys
}

// serveEmbeddedFile serves the file at path from the embedded filesystem,
// returning true when it was served. Directories and missing files report
// false so the caller can fall back to the SPA shell.
func serveEmbeddedFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, path string) bool {
	f, err := fsys.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	http.ServeContent(w, r, path, info.ModTime(), bytes.NewReader(data))
	return true
}

// RepositoryMetadata and SuggestionItem are aliases to their run-scoped
// counterparts so the JSON shape stays identical while storage lives on the
// run rather than in package-level globals.
type RepositoryMetadata = runstate.RepositoryMetadata

type SuggestionItem = runstate.Suggestion

type suggestionsResponse struct {
	Success bool              `json:"success"`
	Data    []SuggestionItem  `json:"data"`
	Meta    *suggestions.Meta `json:"meta,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorResponse{Success: false, Error: struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{Code: code, Message: message}})
}

// ShutdownTimeout bounds how long in-flight requests are allowed to drain
// during a graceful shutdown.
const ShutdownTimeout = 10 * time.Second

// setSecurityHeaders applies baseline defensive headers to every response.
// The frontend is a static React SPA with no inline scripts beyond its built
// bundles, so a strict-enough CSP improves XSS posture without breaking it.
const maxJSONBodyBytes = 1 << 20 // 1 MiB limit for API JSON payloads

// decodeJSONBody decodes a size-bounded JSON request body and writes an explicit
// 413/400 error if reading or parsing fails.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
				fmt.Sprintf("request body exceeds %d byte limit", maxJSONBodyBytes))
			return false
		}
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body: "+err.Error())
		return false
	}
	return true
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-XSS-Protection", "0")
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data:; font-src 'self' data:; "+
			"connect-src 'self' http://localhost:* http://127.0.0.1:*; "+
			"object-src 'none'; frame-ancestors 'none'; base-uri 'self'")
}

// securityHeadersMiddleware wraps a handler with setSecurityHeaders.
func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		// Repository metadata and analysis are per-run and must never be
		// replayed from a browser or intermediary cache.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackOrigin(raw string) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

// isMutatingMethod reports whether a method can change server or on-disk state.
func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// isSideEffectRoute reports routes that mutate state or invoke expensive/local
// operations (git comparison or AI suggestions) even when triggered via GET.
func isSideEffectRoute(r *http.Request) bool {
	if isMutatingMethod(r.Method) {
		return true
	}
	return r.URL.Path == "/api/suggestions" || r.URL.Path == "/api/compare"
}

// corsMiddleware restricts cross-origin browser requests strictly to loopback
// origins (dev frontend/preview servers) and omits ACAO headers otherwise.
//
// Mutating requests and side-effectful routes carrying a non-loopback Origin or
// Sec-Fetch-Site: cross-site are rejected outright so external sites cannot
// trigger writes, git comparisons, or paid LLM calls via simple requests.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")
		origin := r.Header.Get("Origin")
		if isLoopbackOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			// Preflight: no body, no handler dispatch.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		crossOrigin := origin != "" && !isLoopbackOrigin(origin)
		crossSiteFetch := strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site")
		if (crossOrigin || crossSiteFetch) && isSideEffectRoute(r) {
			writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN",
				"cross-origin state changes are not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// loopbackHostNames are the Host values a browser may legitimately use to reach
// a loopback-only server.
var loopbackHostNames = map[string]bool{
	"localhost": true,
	"127.0.0.1": true,
	"::1":       true,
	"[::1]":     true,
	"":          true, // HTTP/1.0 and tests may omit Host
}

// hostGuardMiddleware rejects requests whose Host header is not the interface
// the server was told to listen on. Without it, a DNS-rebinding page can point
// an attacker-controlled hostname at 127.0.0.1 and reach the API with same-origin
// semantics, which no CORS policy can prevent.
func hostGuardMiddleware(next http.Handler, allowed map[string]bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if !allowed[host] {
			writeError(w, http.StatusForbidden, "FORBIDDEN_HOST",
				"unexpected Host header; this server only answers on its listen address")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				fmt.Printf("API panic recovered on %s %s: %v\n%s\n", r.Method, r.URL.Path, rec, debug.Stack())
				writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// StartGraphServer serves the API and static frontend using the supplied
// run-scoped state and bounded run history. A nil run is treated as an empty
// run; a nil history disables the history endpoint's data (it returns an
// empty list rather than failing).
//
// The server shuts down gracefully when ctx is cancelled: it stops accepting
// new connections and waits (bounded by ShutdownTimeout) for in-flight
// requests to finish. Passing a nil ctx is treated as context.Background().
func StartGraphServer(ctx context.Context, run *runstate.Run, history *runstate.History, addr string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if run == nil {
		run = runstate.NewRun()
	}
	if history == nil {
		history = runstate.NewHistory(runstate.DefaultHistoryLimit)
	}

	handler := NewHandler(run, history)
	// Accept the loopback names plus whichever interface we were told to bind.
	allowedHosts := map[string]bool{}
	for name := range loopbackHostNames {
		allowedHosts[name] = true
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		host = strings.ToLower(strings.Trim(host, "[]"))
		if host != "" {
			allowedHosts[host] = true
		}
	}
	handler = hostGuardMiddleware(handler, allowedHosts)

	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	displayAddr := addr
	if strings.HasPrefix(displayAddr, ":") {
		displayAddr = "127.0.0.1" + displayAddr
	}
	fmt.Printf("listening on http://%s\n", displayAddr)
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		// Graceful shutdown: drain in-flight requests within a bounded window.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			fmt.Printf("Graph server shutdown error: %v\n", err)
			return err
		}
		return nil
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Printf("Graph server error: %v\n", err)
			return err
		}
		return nil
	}
}

// NewHandler builds the API + static-file handler for a run and its bounded
// history. It is exported so handler behavior can be verified through the
// real HTTP interface without starting a listener.
//
// Middleware order (outermost first): CORS (answers preflight before any
// route matching) then security headers.
func NewHandler(run *runstate.Run, history *runstate.History) http.Handler {
	if run == nil {
		run = runstate.NewRun()
	}
	if history == nil {
		history = runstate.NewHistory(runstate.DefaultHistoryLimit)
	}

	mux := http.NewServeMux()

	// Static frontend: prefer the embedded FS (set by SetStaticFS), fall back
	// to the on-disk ../frontend/dist directory for development.
	if staticFS != nil {
		fmt.Println("Serving static files from embedded filesystem")
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, http.StatusNotFound, "NOT_FOUND", "API route not found: "+r.URL.Path)
				return
			}
			// Serve any real asset directly; route all other paths to the SPA
			// shell. Serving index.html through http.FileServer is avoided on
			// purpose: net/http redirects any .../index.html URL to "./",
			// which would loop for the SPA root.
			if serveEmbeddedFile(w, r, staticFS, strings.TrimPrefix(r.URL.Path, "/")) {
				return
			}
			serveEmbeddedFile(w, r, staticFS, "index.html")
		})
	} else {
		staticPath := filepath.Join("..", "frontend", "dist")
		if _, err := os.Stat(staticPath); err == nil {
			fileServer := http.FileServer(http.Dir(staticPath))
			fmt.Printf("Serving static files from %s\n", staticPath)
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/api/") {
					writeError(w, http.StatusNotFound, "NOT_FOUND", "API route not found: "+r.URL.Path)
					return
				}

				assetPath := filepath.Join(staticPath, filepath.Clean(r.URL.Path))
				if r.URL.Path != "/" {
					if info, statErr := os.Stat(assetPath); statErr == nil && !info.IsDir() {
						fileServer.ServeHTTP(w, r)
						return
					}
				}

				http.ServeFile(w, r, filepath.Join(staticPath, "index.html"))
			})
		} else {
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				fmt.Fprint(w, "CommitIssues Graph Server running. Use /api endpoints or build the frontend into ../frontend/dist.")
			})
		}
	}

	mux.HandleFunc("/api/repository", func(w http.ResponseWriter, r *http.Request) {
		// CacheStats is surfaced alongside repository metadata so operators can
		// observe AST cache hit/miss behaviour without an extra endpoint.
		writeJSON(w, http.StatusOK, struct {
			Success    bool               `json:"success"`
			Data       RepositoryMetadata `json:"data"`
			CacheStats interface{}        `json:"cacheStats,omitempty"`
		}{Success: true, Data: run.GetRepositoryMetadata(), CacheStats: run.GetCacheStats()})
	})

	mux.HandleFunc("/api/graph", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, standardResponse{Success: true, Message: "", Data: run.MergedGraphDTO()})
	})

	mux.HandleFunc("/api/graph/repo", func(w http.ResponseWriter, r *http.Request) {
		meta := run.GetRepositoryMetadata()
		repoGraph, ok := run.GetRepoGraph(meta.Path)
		if !ok {
			repoGraph, _ = run.GetRepoGraph("")
		}
		writeJSON(w, http.StatusOK, struct {
			Success bool               `json:"success"`
			Data    semantic.RepoGraph `json:"data"`
		}{Success: true, Data: repoGraph})
	})

	mux.HandleFunc("/api/analysis", func(w http.ResponseWriter, r *http.Request) {
		file := r.URL.Query().Get("file")
		if file != "" {
			analysis, ok := run.FindAnalysis(file)
			if !ok {
				// Note: for multi-repository runs, a bare file name may match more
				// than one repository. Choose the first deterministic match for
				// backward compatibility with the frontend's file-only queries.
				writeError(w, http.StatusNotFound, "ANALYSIS_NOT_FOUND", fmt.Sprintf("No analysis generated yet for %s", file))
				return
			}
			writeJSON(w, http.StatusOK, struct {
				Success bool                       `json:"success"`
				Data    promptcontext.FileAnalysis `json:"data"`
			}{Success: true, Data: analysis})
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Success bool                         `json:"success"`
			Data    []promptcontext.FileAnalysis `json:"data"`
		}{Success: true, Data: run.AllAnalyses()})
	})

	mux.HandleFunc("/api/prompt", func(w http.ResponseWriter, r *http.Request) {
		file := r.URL.Query().Get("file")
		if r.Method == http.MethodPost {
			var body struct {
				File string `json:"file"`
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
			if err := json.NewDecoder(r.Body).Decode(&body); err == nil && body.File != "" {
				file = body.File
			}
		}

		if file != "" {
			ctx, ok := run.FindPromptContext(file)
			if !ok {
				// Note: for multi-repository runs, a bare file name may match more
				// than one repository. Choose the first deterministic match for
				// backward compatibility with the frontend's file-only queries.
				writeError(w, http.StatusNotFound, "CONFLICT_NOT_FOUND", fmt.Sprintf("No prompt context generated yet for %s", file))
				return
			}
			writeJSON(w, http.StatusOK, promptResponse{Success: true, Data: ctx})
			return
		}

		writeJSON(w, http.StatusOK, promptListResponse{Success: true, Data: run.AllPromptContexts()})
	})

	mux.HandleFunc("/api/suggestions", func(w http.ResponseWriter, r *http.Request) {
		handleSuggestions(w, r, run, history)
	})

	mux.HandleFunc("/api/history", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, historyResponse{
			Success: true,
			Data:    history.List(),
		})
	})

	// Graph inspection endpoints operate on the merged run graph. `focus`
	// returns a node and its neighborhood; `expand` returns a node's direct
	// neighbors (for lazy loading); `collapse` returns the graph minus the
	// given node's subtree closure. All accept ?id=<nodeID> (GET) or
	// JSON body {"id": "..."} (POST).
	registerGraphInspectHandlers(mux, run)

	// Phase 5: resolution endpoints and analysis refresh.
	registerResolutionHandlers(mux, run)
	handleAnalysisRefresh(mux, run)

	// Phase 4B: commit and repository comparison endpoints.
	registerCompareHandlers(mux, run)

	// Phase 5B: git ref listing for the compare tab's autocomplete.
	registerGitRefHandlers(mux, run)

	return recoverMiddleware(corsMiddleware(securityHeadersMiddleware(mux)))
}

// handleSuggestions generates run-scoped AI suggestions using the
// request-scoped context (no context.Background()): client disconnects
// cancel generation, per-request timeouts are honored, and provider/model
// metadata is returned alongside the suggestions.
func handleSuggestions(w http.ResponseWriter, r *http.Request, run *runstate.Run, history *runstate.History) {
	ctx := r.Context()
	file := r.URL.Query().Get("file")

	generator := &suggestions.Generator{
		Cfg:     ai.ConfigFromEnv(),
		History: history,
	}

	var (
		result suggestions.Result
		err    error
	)
	if file != "" {
		result, err = generator.GenerateForFile(ctx, run, "", file)
	} else {
		result, err = generator.GenerateForRun(ctx, run)
	}

	// The client is gone: writing a response is pointless and misleading.
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.Canceled) {
			return
		}
		writeError(w, http.StatusGatewayTimeout, "TIMEOUT", "suggestion generation exceeded its deadline")
		return
	}

	if err != nil {
		writeSuggestionError(w, err)
		return
	}

	meta := result.Meta
	writeJSON(w, http.StatusOK, suggestionsResponse{Success: true, Data: result.Suggestions, Meta: &meta})
}

// writeSuggestionError maps typed AI failures to actionable HTTP responses.
// Configuration/provider problems are 503 (the frontend can explain them),
// missing analysis is 404, everything else is 500. API keys never appear in
// messages (all ai errors are redacted at construction).
func writeSuggestionError(w http.ResponseWriter, err error) {
	typed := ai.AsError(err)
	switch typed.Code {
	case ai.CodeProviderUnavailable, ai.CodeModelMissing, ai.CodeAPIKeyMissing,
		ai.CodeProviderUnsupported, ai.CodeConfigInvalid, ai.CodeBaseURLInvalid:
		writeError(w, http.StatusServiceUnavailable, string(typed.Code), typed.Error())
		return
	case ai.CodeTimeout:
		writeError(w, http.StatusGatewayTimeout, string(typed.Code), typed.Error())
		return
	}

	if strings.Contains(err.Error(), "no analysis") {
		writeError(w, http.StatusNotFound, "ANALYSIS_NOT_FOUND", err.Error())
		return
	}
	writeError(w, http.StatusInternalServerError, "SUGGESTION_ERROR", typed.Error())
}

type standardResponse struct {
	Success bool        `json:"success"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

type errorResponse struct {
	Success bool `json:"success"`
	Error   struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type historyResponse struct {
	Success bool                  `json:"success"`
	Data    []runstate.RunHistory `json:"data"`
}

type promptResponse struct {
	Success bool                          `json:"success"`
	Data    promptcontext.PromptContextIR `json:"data"`
}

type promptListResponse struct {
	Success bool                            `json:"success"`
	Data    []promptcontext.PromptContextIR `json:"data"`
}
