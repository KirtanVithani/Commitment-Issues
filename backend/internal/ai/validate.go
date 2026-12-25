package ai

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	promptcontext "CommitIssues/internal/context"
	semantic "CommitIssues/internal/semantic"
)

// aiResolutionWire mirrors AIResolutionResponse with pointer fields so that a *missing* field is
// distinguishable from an explicit empty/zero value during schema validation.
type aiResolutionWire struct {
	Explanation     *string `json:"explanation"`
	SuggestedCode   *string `json:"suggested_code"`
	ConfidenceScore *int    `json:"confidence_score,omitempty"`
}

func ValidateResponse(res *AIResolutionResponse) error {
	if res == nil {
		return NewError(CodeSchemaInvalid, false, "provider returned no resolution")
	}
	if strings.TrimSpace(res.Explanation) == "" {
		return NewError(CodeSchemaInvalid, false, "response schema invalid: explanation is required and must be non-empty")
	}
	if strings.TrimSpace(res.SuggestedCode) == "" {
		return NewError(CodeSchemaInvalid, false, "response schema invalid: suggested_code is required and must be non-empty")
	}
	if res.Confidence < 0 || res.Confidence > 100 {
		return NewError(CodeSchemaInvalid, false, "response schema invalid: confidence_score must be between 0 and 100, got %d", res.Confidence)
	}
	return nil
}

func parseJSONResponse(rawText string) (*AIResolutionResponse, error) {
	rawText = strings.TrimSpace(rawText)
	rawText = strings.TrimPrefix(rawText, "```json")
	rawText = strings.TrimPrefix(rawText, "```")
	rawText = strings.TrimSuffix(rawText, "```")
	rawText = strings.TrimSpace(rawText)
	if !strings.HasPrefix(rawText, "{") {
		if start, end := strings.Index(rawText, `{"`), strings.LastIndexByte(rawText, '}'); start >= 0 && end > start {
			rawText = rawText[start : end+1]
		}
	}
	if rawText == "" {
		return nil, NewError(CodeEmptyResponse, false, "provider returned empty content")
	}

	var wire aiResolutionWire
	if err := json.Unmarshal([]byte(rawText), &wire); err != nil {
		return nil, WrapError(CodeMalformedJSON, false, err, "failed to parse AI resolution JSON")
	}
	if wire.Explanation == nil {
		return nil, NewError(CodeSchemaInvalid, false, "response schema invalid: explanation is required")
	}
	if wire.SuggestedCode == nil {
		return nil, NewError(CodeSchemaInvalid, false, "response schema invalid: suggested_code is required")
	}
	res := &AIResolutionResponse{
		Explanation:   *wire.Explanation,
		SuggestedCode: cleanSuggestedCode(*wire.SuggestedCode),
	}
	if wire.ConfidenceScore != nil {
		res.Confidence = *wire.ConfidenceScore
	}
	if err := ValidateResponse(res); err != nil {
		return nil, err
	}
	return res, nil
}

func cleanSuggestedCode(code string) string {
	s := strings.TrimSpace(code)
	if strings.HasPrefix(s, "```") {
		if newlineIdx := strings.Index(s, "\n"); newlineIdx != -1 {
			s = s[newlineIdx+1:]
		} else {
			s = strings.TrimPrefix(s, "```")
		}
		if idx := strings.LastIndex(s, "```"); idx != -1 {
			s = s[:idx]
		}
		return strings.TrimRight(s, " \t\r\n")
	}
	return code
}

// ResolveCollisionWithRetry executes one collision resolution with the configured retry policy: bounded
// attempts, bounded exponential backoff and a per-attempt request timeout.
func ResolveCollisionWithRetry(ctx context.Context, cfg Config, resolver Resolver, collision semantic.DiffItem, promptCtx promptcontext.PromptContextIR) (*AIResolutionResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if len(promptCtx.Context) > cfg.MaxPromptSize {
		return nil, NewError(CodePromptTooLarge, false,
			"prompt context of %d bytes exceeds the configured maximum of %d bytes (AI_MAX_PROMPT_BYTES)",
			len(promptCtx.Context), cfg.MaxPromptSize)
	}

	var lastErr error
	for attempt := 0; attempt <= cfg.RetryCount; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if attempt > 0 {
			timer := time.NewTimer(BackoffDelay(cfg.RetryBackoff, attempt))
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}

		attemptCtx, cancel := context.WithTimeout(ctx, cfg.RequestTimeout)
		res, err := resolver.ResolveCollision(attemptCtx, collision, promptCtx)
		cancel()

		if err == nil {
			if validateErr := ValidateResponse(res); validateErr != nil {
				return nil, validateErr
			}
			return res, nil
		}

		// Parent cancellation/deadline always wins over a provider error and is returned raw (never retried).
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		lastErr = AsError(err)
		// Never retry: cancellation, timeout, or non-transient failures.
		typed, ok := lastErr.(*Error)
		if !ok || !typed.Retryable {
			return nil, lastErr
		}
	}
	return nil, lastErr
}
