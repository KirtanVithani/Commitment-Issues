package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// ListModels asks the provider which models are available right now.
func ListModels(ctx context.Context, cfg Config) ([]string, error) {
	spec, ok := FindSpec(cfg.Provider)
	if !ok {
		return nil, NewError(CodeProviderUnsupported, false, "unsupported AI provider %q", cfg.Provider)
	}
	if spec.NeedsKey && cfg.APIKey == "" {
		return nil, NewError(CodeAPIKeyMissing, false, "%s needs an API key", spec.Label)
	}
	base := cfg.BaseURL
	if base == "" {
		base = spec.BaseURL
	}
	if base == "" {
		base = geminiAPIBaseURL
	}
	if _, err := ValidateBaseURL(base, cfg.Provider); err != nil {
		return nil, NewError(CodeBaseURLInvalid, false, "%v", err)
	}
	url := strings.TrimRight(base, "/") + "/models"
	switch spec.api {
	case apiGemini:
		url += "?pageSize=1000"
	case apiAnthropic:
		url += "?limit=1000"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, NewError(CodeBaseURLInvalid, false, "%v", err)
	}
	authorize(req, cfg)
	body, err := performRequest(ctx, NewClient(cfg), req, spec.ID, 16<<20, cfg.APIKey)
	if err != nil {
		if spec.Local && httpStatus(err) == 0 {
			return nil, WrapError(CodeProviderUnavailable, true, err, "%s is not reachable at %s. %s", spec.Label, base, spec.Setup)
		}
		return nil, err
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			Name    string   `json:"name"`
			Methods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, WrapError(CodeMalformedJSON, false, err, "failed to parse the model list from %s", spec.Label)
	}
	var models []string
	for _, m := range parsed.Data {
		models = append(models, m.ID)
	}
	for _, m := range parsed.Models {
		if slices.Contains(m.Methods, "generateContent") {
			models = append(models, strings.TrimPrefix(m.Name, "models/"))
		}
	}
	slices.Sort(models)
	return slices.Compact(models), nil
}

func authorize(req *http.Request, cfg Config) {
	if cfg.APIKey == "" {
		return
	}
	spec, _ := FindSpec(cfg.Provider)
	switch spec.api {
	case apiAnthropic:
		req.Header.Set("x-api-key", cfg.APIKey)
		req.Header.Set("anthropic-version", anthropicVersion)
	case apiGemini:
		req.Header.Set("x-goog-api-key", cfg.APIKey)
	default:
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
}
