package ai

import (
	"context"
	"errors"
	"net/http"
	"strings"

	promptcontext "CommitIssues/internal/context"
	semantic "CommitIssues/internal/semantic"
)

// ChatResolver talks to any server that implements the OpenAI chat completions API.
type ChatResolver struct {
	Provider        string
	BaseURL         string
	Model           string
	APIKey          string
	Client          *http.Client
	MaxResponseSize int
	PayloadFormat   string
	JSONMode        bool
	Temperature     bool
}

func newChatResolver(spec Spec) FactoryFunc {
	return func(cfg Config, client *http.Client) (Resolver, error) {
		baseURL := cfg.BaseURL
		if baseURL == "" {
			baseURL = spec.BaseURL
		}
		if _, err := ValidateBaseURL(baseURL, cfg.Provider); err != nil {
			return nil, err
		}
		if client == nil {
			client = NewClient(cfg)
		}
		return &ChatResolver{
			Provider: spec.ID, BaseURL: baseURL, Model: cfg.Model, APIKey: cfg.APIKey, Client: client,
			MaxResponseSize: cfg.MaxResponseSize, PayloadFormat: cfg.EffectivePayloadFormat(),
			JSONMode: spec.jsonMode, Temperature: spec.temperature,
		}, nil
	}
}

func (r *ChatResolver) ResolveCollision(ctx context.Context, collision semantic.DiffItem, promptCtx promptcontext.PromptContextIR) (*AIResolutionResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, AsError(err)
	}
	format := r.PayloadFormat
	if format == "" {
		format = DefaultPayloadFormat
	}
	payload, err := encodeCollisionPayload(collision, format)
	if err != nil {
		return nil, NewError(CodeConfigInvalid, false, "failed to marshal collision payload: %v", err)
	}
	body := map[string]any{
		"model": r.Model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPromptFor(format)},
			{"role": "user", "content": wrapContextPrompt(promptCtx.Context) + "\n\n" + payload},
		},
	}
	if r.Temperature {
		body["temperature"] = 0.0
	}
	if r.JSONMode {
		body["response_format"] = map[string]string{"type": "json_object"}
	}

	response, err := r.send(ctx, body)
	if status := httpStatus(err); (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity) && (r.Temperature || r.JSONMode) {
		// Some models reject these optional parameters outright, so try once without them.
		delete(body, "temperature")
		delete(body, "response_format")
		response, err = r.send(ctx, body)
	}
	if err != nil {
		return nil, err
	}
	content, err := extractMessageContent(response, r.Provider)
	if err != nil {
		return nil, err
	}
	return parseJSONResponse(content)
}

func (r *ChatResolver) send(ctx context.Context, body map[string]any) ([]byte, error) {
	req, err := postJSON(ctx, strings.TrimRight(r.BaseURL, "/")+"/chat/completions", body)
	if err != nil {
		return nil, err
	}
	if r.APIKey != "" && r.Provider != "ollama" {
		req.Header.Set("Authorization", "Bearer "+r.APIKey)
	}
	return performRequest(ctx, r.Client, req, r.Provider, r.MaxResponseSize, r.APIKey)
}

func httpStatus(err error) int {
	var typed *Error
	if errors.As(err, &typed) {
		return typed.Status
	}
	return 0
}
