// Package settings stores the user's choice of AI provider.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"CommitIssues/internal/ai"
	"CommitIssues/internal/fileutil"
)

// EnvFile overrides where settings are stored.
const EnvFile = "CI_SETTINGS_FILE"

type fileFormat struct {
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	BaseURL        string `json:"baseUrl,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"`
}

// Store holds the active configuration for a running process.
type Store struct {
	mu          sync.RWMutex
	path        string
	current     ai.Config
	keyRemember bool
}

// Update is a change requested by the user. An empty APIKey keeps the existing key.
type Update struct {
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	BaseURL        string `json:"baseUrl"`
	APIKey         string `json:"apiKey"`
	RemoveKey      bool   `json:"removeKey"`
	RememberKey    bool   `json:"rememberKey"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
}

// View is what may be shown to the user. The key itself is never included.
type View struct {
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	BaseURL        string `json:"baseUrl"`
	HasKey         bool   `json:"hasKey"`
	RememberKey    bool   `json:"rememberKey"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
}

func defaultPath() string {
	if path := os.Getenv(EnvFile); path != "" {
		return path
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "commitment-issues", "ai.json")
}

// Open loads saved settings and applies AI_* environment variables on top.
func Open() (*Store, error) {
	s := &Store{path: defaultPath()}
	saved, err := s.read()
	s.keyRemember = saved.APIKey != ""
	s.current = ai.OverlayEnv(saved)
	return s, err
}

func (s *Store) read() (ai.Config, error) {
	cfg := ai.Default("")
	if s.path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read AI settings: %w", err)
	}
	var file fileFormat
	if err := json.Unmarshal(data, &file); err != nil {
		return cfg, fmt.Errorf("AI settings in %s are not valid JSON: %w", s.path, err)
	}
	if _, ok := ai.FindSpec(file.Provider); !ok {
		return cfg, fmt.Errorf("AI settings in %s name an unknown provider %q", s.path, file.Provider)
	}
	cfg = ai.Default(file.Provider)
	cfg.APIKey = file.APIKey
	if file.Model != "" {
		cfg.Model = file.Model
	}
	if file.BaseURL != "" {
		cfg.BaseURL = file.BaseURL
	}
	if file.TimeoutSeconds > 0 {
		cfg.RequestTimeout = time.Duration(file.TimeoutSeconds) * time.Second
	}
	return cfg, nil
}

// Config returns the active configuration, including the key.
func (s *Store) Config() ai.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// View returns the active configuration without the key.
func (s *Store) View() View {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return View{
		Provider: s.current.Provider, Model: s.current.Model, BaseURL: s.current.BaseURL,
		HasKey: s.current.APIKey != "", RememberKey: s.keyRemember,
		TimeoutSeconds: int(s.current.RequestTimeout / time.Second),
	}
}

// Preview resolves an update without storing it.
func (s *Store) Preview(u Update) (ai.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.merge(u)
}

func (s *Store) merge(u Update) (ai.Config, error) {
	spec, ok := ai.FindSpec(u.Provider)
	if !ok {
		return ai.Config{}, fmt.Errorf("unknown provider %q", u.Provider)
	}
	cfg := s.current
	previousProvider, previousURL, key := cfg.Provider, cfg.BaseURL, cfg.APIKey
	cfg.Provider = spec.ID
	cfg.Model = strings.TrimSpace(u.Model)
	cfg.BaseURL = strings.TrimSpace(u.BaseURL)
	if cfg.BaseURL == "" {
		cfg.BaseURL = spec.BaseURL
	}
	if _, err := ai.ValidateBaseURL(cfg.BaseURL, cfg.Provider); err != nil {
		return ai.Config{}, err
	}
	if u.TimeoutSeconds > 0 {
		cfg.RequestTimeout = time.Duration(min(u.TimeoutSeconds, 1800)) * time.Second
	}
	// A stored key is only valid for the address it was entered for; reusing it elsewhere would leak it.
	if cfg.Provider != previousProvider || cfg.BaseURL != previousURL {
		key = ""
	}
	switch {
	case u.RemoveKey:
		key = ""
	case strings.TrimSpace(u.APIKey) != "":
		key = strings.TrimSpace(u.APIKey)
	}
	cfg.APIKey = key
	return cfg, nil
}

// Save validates and activates an update, then writes it to disk.
func (s *Store) Save(u Update) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.merge(u)
	if err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	s.current, s.keyRemember = cfg, u.RememberKey && cfg.APIKey != ""
	if s.path == "" {
		return nil
	}
	file := fileFormat{Provider: cfg.Provider, Model: cfg.Model, BaseURL: cfg.BaseURL, TimeoutSeconds: int(cfg.RequestTimeout / time.Second)}
	if s.keyRemember {
		file.APIKey = cfg.APIKey
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("save AI settings: %w", err)
	}
	return fileutil.AtomicWrite(s.path, append(data, '\n'), 0o600)
}
