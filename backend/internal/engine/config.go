package engine

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	ai "CommitIssues/internal/ai"
	"CommitIssues/internal/cache"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/validation"
)

// ErrorCode is a stable, machine-readable identifier for a pipeline error.
type ErrorCode string

const (
	CodeInvalidConfig ErrorCode = "INVALID_CONFIG"
	CodeCancelled     ErrorCode = "CANCELLED"
	CodeTimeout       ErrorCode = "TIMEOUT"
	CodeGitStage      ErrorCode = "GIT_MISSING_STAGE"
	CodeFileParse     ErrorCode = "FILE_PARSE_ERROR"
	CodeFileExtract   ErrorCode = "FILE_EXTRACT_ERROR"
	CodeInternal      ErrorCode = "INTERNAL_ERROR"
)

// CodedError is implemented by every structured engine error so callers can branch on a stable error code
// instead of matching message text.
type CodedError interface {
	error
	Code() ErrorCode
}

// ConfigError is a structured, deterministic configuration validation error.
type ConfigError struct {
	Field   string
	Value   string
	Rule    string
	Message string
}

func (e *ConfigError) Error() string {
	return fmt.Sprintf("invalid configuration: %s=%s violates rule %q: %s", e.Field, e.Value, e.Rule, e.Message)
}

// Code implements CodedError.
func (e *ConfigError) Code() ErrorCode { return CodeInvalidConfig }

// FileError is a structured per-file error.
type FileError struct {
	File    string
	ErrCode ErrorCode
	Err     error
}

func (e *FileError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("%s: %s", e.File, e.ErrCode)
	}
	return fmt.Sprintf("%s: %s: %v", e.File, e.ErrCode, e.Err)
}

func (e *FileError) Unwrap() error { return e.Err }

// Code implements CodedError.
func (e *FileError) Code() ErrorCode { return e.ErrCode }

const DefaultReadmeMaxBytes = 4096

const EnvTargetPromptTokens = "AI_TARGET_PROMPT_TOKENS"

// Config holds the runtime options supplied by the user/CLI.
type Config struct {
	MaxConcurrency      int
	ConfidenceThreshold int
	Timeout             time.Duration

	AI ai.Config

	Validation validation.Config

	ASTCache cache.Cache

	ReadmeContext bool

	ReadmeMaxBytes int

	AITargetPromptTokens int

	OnFile func(FileOutcome)
}

// DefaultConfig returns a valid baseline configuration.
func DefaultConfig() Config {
	cfg := Config{
		MaxConcurrency:       runtime.NumCPU(),
		ConfidenceThreshold:  70,
		Timeout:              5 * time.Minute,
		AI:                   ai.Default(""),
		Validation:           validation.Config{},
		ASTCache:             DefaultASTCache(),
		ReadmeContext:        true,
		ReadmeMaxBytes:       DefaultReadmeMaxBytes,
		AITargetPromptTokens: promptcontext.DefaultTargetPromptTokens,
	}
	if v := os.Getenv(ai.EnvReadmeContext); v != "" {
		cfg.ReadmeContext = !equalsIgnoreCase(v, "false", "0", "no", "off")
	}
	if v := os.Getenv(ai.EnvReadmeMaxBytes); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.ReadmeMaxBytes = n
		}
	}
	if v := os.Getenv(EnvTargetPromptTokens); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.AITargetPromptTokens = n
		}
	}
	return cfg
}

// DefaultASTCache builds the AST cache honouring the CACHE_* environment variables (CACHE_DISK_ENABLED,
// CACHE_DIR, CACHE_MAX_DISK_BYTES, CACHE_MAX_ENTRIES, CACHE_MAX_MEMORY_BYTES).
func DefaultASTCache() cache.Cache {
	c, err := cache.NewFromEnv()
	if err != nil {
		return cache.NewDefault()
	}
	return c
}

func equalsIgnoreCase(s string, targets ...string) bool {
	for _, t := range targets {
		if strings.EqualFold(s, t) {
			return true
		}
	}
	return false
}

// Validate checks every configuration invariant in a fixed order.
func (c Config) Validate() error {
	if c.MaxConcurrency < 1 {
		return &ConfigError{
			Field:   "MaxConcurrency",
			Value:   strconv.Itoa(c.MaxConcurrency),
			Rule:    "MaxConcurrency >= 1",
			Message: "max concurrency must be at least 1; a non-positive value would deadlock the processing semaphore",
		}
	}
	if c.Timeout <= 0 {
		return &ConfigError{
			Field:   "Timeout",
			Value:   c.Timeout.String(),
			Rule:    "Timeout > 0",
			Message: "timeout must be greater than zero",
		}
	}
	if c.AITargetPromptTokens < 0 {
		return &ConfigError{
			Field:   "AITargetPromptTokens",
			Value:   strconv.Itoa(c.AITargetPromptTokens),
			Rule:    "AITargetPromptTokens >= 0",
			Message: "target prompt tokens must be zero (disabled) or greater",
		}
	}
	if c.ConfidenceThreshold < 0 || c.ConfidenceThreshold > 100 {
		return &ConfigError{
			Field:   "ConfidenceThreshold",
			Value:   strconv.Itoa(c.ConfidenceThreshold),
			Rule:    "0 <= ConfidenceThreshold <= 100",
			Message: "confidence threshold must be a percentage between 0 and 100",
		}
	}
	return nil
}
