package ai

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	EnvProvider            = "AI_PROVIDER"
	EnvModel               = "AI_MODEL"
	EnvBaseURL             = "AI_BASE_URL"
	EnvAPIKey              = "AI_API_KEY"
	EnvTimeout             = "AI_TIMEOUT"
	EnvRetries             = "AI_RETRIES"
	EnvConfidenceThreshold = "AI_CONFIDENCE_THRESHOLD"
	EnvMaxPromptSize       = "AI_MAX_PROMPT_BYTES"
	EnvMaxResponseSize     = "AI_MAX_RESPONSE_BYTES"
	EnvRetryBackoff        = "AI_RETRY_BACKOFF"
	EnvReadmeContext       = "AI_README_CONTEXT"
	EnvReadmeMaxBytes      = "AI_README_MAX_BYTES"
	EnvPayloadFormat       = "AI_PAYLOAD_FORMAT"
	EnvLegacyOllamaBaseURL = "OLLAMA_BASE_URL"
)

const (
	DefaultRequestTimeout      = 60 * time.Second
	DefaultRetryCount          = 2
	DefaultConfidenceThreshold = 70
	DefaultMaxPromptSize       = 512 * 1024
	DefaultMaxResponseSize     = 1024 * 1024
	DefaultPayloadFormat       = "toon"
	DefaultRetryBackoff        = 500 * time.Millisecond
	MaxRetryBackoff            = 4 * time.Second
)

// Config is the single shared AI configuration used by the CLI, the backend API and suggestion generation.
type Config struct {
	Provider            string        `json:"provider"`
	Model               string        `json:"model"`
	BaseURL             string        `json:"baseUrl,omitempty"`
	APIKey              string        `json:"-"`
	RequestTimeout      time.Duration `json:"requestTimeout"`
	RetryCount          int           `json:"retryCount"`
	RetryBackoff        time.Duration `json:"retryBackoff,omitempty"`
	ConfidenceThreshold int           `json:"confidenceThreshold"`
	MaxPromptSize       int           `json:"maxPromptSize"`
	MaxResponseSize     int           `json:"maxResponseSize"`
	PayloadFormat       string        `json:"payloadFormat,omitempty"`
}

// Default returns the documented defaults for the given provider.
func Default(provider string) Config {
	spec, ok := FindSpec(provider)
	if !ok {
		spec, _ = FindSpec(DefaultProvider)
	}
	return Config{
		Provider:            spec.ID,
		Model:               spec.DefaultModel,
		BaseURL:             spec.BaseURL,
		RequestTimeout:      DefaultRequestTimeout,
		RetryCount:          DefaultRetryCount,
		RetryBackoff:        DefaultRetryBackoff,
		ConfidenceThreshold: DefaultConfidenceThreshold,
		MaxPromptSize:       DefaultMaxPromptSize,
		MaxResponseSize:     DefaultMaxResponseSize,
		PayloadFormat:       DefaultPayloadFormat,
	}
}

// EffectivePayloadFormat returns the configured payload format, defaulting to TOON when unset (zero-value
// configs from older callers stay valid).
func (c Config) EffectivePayloadFormat() string {
	if strings.TrimSpace(c.PayloadFormat) == "" {
		return DefaultPayloadFormat
	}
	return strings.ToLower(strings.TrimSpace(c.PayloadFormat))
}


// OverlayEnv applies AI_* variables on top of saved settings.
func OverlayEnv(saved Config) Config {
	cfg := saved
	if v := strings.TrimSpace(os.Getenv(EnvProvider)); v != "" && !strings.EqualFold(v, saved.Provider) {
		cfg = Default(v)
	}
	if v := strings.TrimSpace(os.Getenv(EnvProvider)); v != "" {
		cfg.Provider = strings.ToLower(v)
	}
	if v := strings.TrimSpace(os.Getenv(EnvModel)); v != "" {
		cfg.Model = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvBaseURL)); v != "" {
		cfg.BaseURL = v
	} else if strings.EqualFold(cfg.Provider, "ollama") {
		if v := strings.TrimSpace(os.Getenv(EnvLegacyOllamaBaseURL)); v != "" {
			cfg.BaseURL = v
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvAPIKey)); v != "" {
		cfg.APIKey = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvTimeout)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			cfg.RequestTimeout = d
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvRetries)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.RetryCount = n
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvConfidenceThreshold)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 100 {
			cfg.ConfidenceThreshold = n
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvMaxPromptSize)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.MaxPromptSize = n
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvMaxResponseSize)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.MaxResponseSize = n
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvRetryBackoff)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			cfg.RetryBackoff = d
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvPayloadFormat)); v != "" {
		cfg.PayloadFormat = strings.ToLower(v)
	}
	return cfg
}

// ApplyProviderDefaults re-applies the documented defaults of the given provider for the model and base
// URL, but only for fields that were not explicitly set through the environment (AI_MODEL, AI_BASE_URL, or
// the legacy OLLAMA_BASE_URL for Ollama).
func (c Config) ApplyProviderDefaults(provider string) Config {
	d := Default(provider)
	if strings.TrimSpace(os.Getenv(EnvModel)) == "" {
		c.Model = d.Model
	}
	if !c.baseURLSetFromEnv(provider) {
		c.BaseURL = d.BaseURL
	}
	return c
}

func (c Config) baseURLSetFromEnv(provider string) bool {
	if strings.TrimSpace(os.Getenv(EnvBaseURL)) != "" {
		return true
	}
	return strings.EqualFold(provider, DefaultProvider) &&
		strings.TrimSpace(os.Getenv(EnvLegacyOllamaBaseURL)) != ""
}

// ConfigError is a structured, deterministic AI configuration error.
type ConfigError struct {
	Field   string
	Value   string
	Message string
}

func (e *ConfigError) Error() string {
	return fmt.Sprintf("invalid AI configuration: %s=%s: %s", e.Field, e.Value, e.Message)
}

// Code implements the coded error contract.
func (e *ConfigError) Code() ErrorCode { return CodeConfigInvalid }

// Validate checks the configuration in a fixed, deterministic order.
func (c Config) Validate() error {
	if strings.TrimSpace(c.Provider) == "" {
		return &ConfigError{Field: "Provider", Value: "", Message: "provider is required"}
	}
	registered := false
	for _, name := range ListProviders() {
		if strings.EqualFold(name, c.Provider) {
			registered = true
			break
		}
	}
	if !registered {
		return &ConfigError{
			Field:   "Provider",
			Value:   c.Provider,
			Message: fmt.Sprintf("unsupported provider; available: %s", strings.Join(ListProviders(), ", ")),
		}
	}
	if strings.TrimSpace(c.Model) == "" {
		return &ConfigError{Field: "Model", Value: "", Message: "choose a model with `ci ai use`, --model or AI_MODEL"}
	}
	if c.RequestTimeout <= 0 {
		return &ConfigError{
			Field:   "RequestTimeout",
			Value:   c.RequestTimeout.String(),
			Message: "request timeout must be greater than zero",
		}
	}
	if c.RetryCount < 0 {
		return &ConfigError{
			Field:   "RetryCount",
			Value:   strconv.Itoa(c.RetryCount),
			Message: "retry count must be zero or greater",
		}
	}
	if c.RetryBackoff < 0 {
		return &ConfigError{
			Field:   "RetryBackoff",
			Value:   c.RetryBackoff.String(),
			Message: "retry backoff must be zero or greater",
		}
	}
	if c.ConfidenceThreshold < 0 || c.ConfidenceThreshold > 100 {
		return &ConfigError{
			Field:   "ConfidenceThreshold",
			Value:   strconv.Itoa(c.ConfidenceThreshold),
			Message: "confidence threshold must be between 0 and 100",
		}
	}
	if c.MaxPromptSize <= 0 {
		return &ConfigError{
			Field:   "MaxPromptSize",
			Value:   strconv.Itoa(c.MaxPromptSize),
			Message: "maximum prompt size must be greater than zero",
		}
	}
	if c.MaxResponseSize <= 0 {
		return &ConfigError{
			Field:   "MaxResponseSize",
			Value:   strconv.Itoa(c.MaxResponseSize),
			Message: "maximum response size must be greater than zero",
		}
	}
	if _, err := ValidateBaseURL(c.BaseURL, c.Provider); err != nil {
		return err
	}
	switch c.EffectivePayloadFormat() {
	case "toon", "json":
	default:
		return &ConfigError{
			Field:   "PayloadFormat",
			Value:   c.PayloadFormat,
			Message: "payload format must be \"toon\" or \"json\"",
		}
	}
	return nil
}

var localhostURL = regexp.MustCompile(`^https?://`)

// ValidateBaseURL parses the configured base URL.
func ValidateBaseURL(raw, provider string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if !localhostURL.MatchString(trimmed) {
		return nil, &ConfigError{Field: "BaseURL", Value: trimmed, Message: "base URL must start with http:// or https://"}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return nil, &ConfigError{Field: "BaseURL", Value: trimmed, Message: "base URL could not be parsed"}
	}
	return parsed, nil
}

// Sanitized returns a copy of the configuration safe for logs and API metadata: the API key is removed
// entirely.
func (c Config) Sanitized() Config {
	out := c
	out.APIKey = ""
	return out
}
