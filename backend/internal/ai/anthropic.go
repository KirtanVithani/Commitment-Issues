package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	promptcontext "CommitIssues/internal/context"
	semantic "CommitIssues/internal/semantic"
)

const (
	anthropicVersion   = "2023-06-01"
	anthropicMaxTokens = 8192
)

type anthropicResolver struct {
	cfg    Config
	client *http.Client
}

func newAnthropicResolver(cfg Config, client *http.Client) (Resolver, error) {
	if cfg.APIKey == "" {
		return nil, NewError(CodeAPIKeyMissing, false, "anthropic requires an API key")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = anthropicAPIBaseURL
	}
	if client == nil {
		client = NewClient(cfg)
	}
	return &anthropicResolver{cfg: cfg, client: client}, nil
}

func (a *anthropicResolver) ResolveCollision(ctx context.Context, collision semantic.DiffItem, promptCtx promptcontext.PromptContextIR) (*AIResolutionResponse, error) {
	format := a.cfg.EffectivePayloadFormat()
	payload, err := encodeCollisionPayload(collision, format)
	if err != nil {
		return nil, NewError(CodeConfigInvalid, false, "failed to marshal collision payload: %v", err)
	}
	req, err := postJSON(ctx, strings.TrimRight(a.cfg.BaseURL, "/")+"/messages", map[string]any{
		"model":      a.cfg.Model,
		"max_tokens": anthropicMaxTokens,
		"system":     systemPromptFor(format),
		"messages":   []map[string]string{{"role": "user", "content": wrapContextPrompt(promptCtx.Context) + "\n\n" + payload}},
	})
	if err != nil {
		return nil, err
	}
	authorize(req, a.cfg)
	body, err := performRequest(ctx, a.client, req, "anthropic", a.cfg.MaxResponseSize, a.cfg.APIKey)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, WrapError(CodeMalformedJSON, false, err, "failed to parse anthropic response")
	}
	if parsed.StopReason == "max_tokens" {
		return nil, NewError(CodeResponseTooLarge, false, "the answer was cut off at %d tokens", anthropicMaxTokens)
	}
	var text strings.Builder
	for _, block := range parsed.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return parseJSONResponse(text.String())
}
