package cache

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	EnvDiskEnabled    = "CACHE_DISK_ENABLED"
	EnvDiskDir        = "CACHE_DIR"
	EnvMaxDiskBytes   = "CACHE_MAX_DISK_BYTES"
	EnvMaxEntries     = "CACHE_MAX_ENTRIES"
	EnvMaxMemoryBytes = "CACHE_MAX_MEMORY_BYTES"
)

// ConfigFromEnv builds a cache Config from environment variables over the safe defaults.
func ConfigFromEnv() Config {
	cfg := DefaultConfig()

	if v := strings.TrimSpace(os.Getenv(EnvDiskEnabled)); v != "" {
		cfg.EnableDisk = parseBool(v)
	}
	if v := strings.TrimSpace(os.Getenv(EnvDiskDir)); v != "" {
		cfg.DiskDir = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvMaxDiskBytes)); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.MaxDiskBytes = n
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvMaxEntries)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.MaxEntries = n
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvMaxMemoryBytes)); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.MaxMemoryBytes = n
		}
	}

	if cfg.EnableDisk && strings.TrimSpace(cfg.DiskDir) == "" {
		if dir, err := os.UserCacheDir(); err == nil && dir != "" {
			cfg.DiskDir = filepath.Join(dir, "commitissues", "ast")
		}
	}
	return cfg
}

// NewFromEnv creates a cache from ConfigFromEnv, falling back to an in-memory default when the environment
// specifies an unusable disk directory.
func NewFromEnv() (*ASTCache, error) {
	return New(ConfigFromEnv())
}

func parseBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on", "enabled":
		return true
	default:
		return false
	}
}
