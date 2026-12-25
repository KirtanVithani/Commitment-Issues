// Package validation runs user-configured post-apply validation commands.
package validation

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"CommitIssues/internal/fileutil"
	"CommitIssues/internal/resolutions"
)

const (
	StatusNotRun    = resolutions.ValidationNotRun
	StatusRunning   = resolutions.ValidationRunning
	StatusPassed    = resolutions.ValidationPassed
	StatusFailed    = resolutions.ValidationFailed
	StatusTimedOut  = resolutions.ValidationTimedOut
	StatusCancelled = resolutions.ValidationCancelled
)

const DefaultTimeout = 2 * time.Minute

const DefaultOutputLimit = 1 << 20

// Config holds the validation runner configuration for one repository.
type Config struct {
	AllowList []string
	Command   []string
	WorkDir   string
	RepoRoot  string
	Timeout   time.Duration
	// OutputLimit is the maximum bytes captured from combined stdout+stderr.
	// If zero, DefaultOutputLimit is used.
	OutputLimit int
	Env         []string
}

// ConfigFromEnv reads VALIDATION_COMMAND, VALIDATION_ALLOWLIST, VALIDATION_TIMEOUT and VALIDATION_OUTPUT_LIMIT.
func ConfigFromEnv() Config {
	cfg := Config{}
	if raw := strings.TrimSpace(os.Getenv("VALIDATION_ALLOWLIST")); raw != "" {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
			p := strings.TrimSpace(part)
			if p != "" {
				cfg.AllowList = append(cfg.AllowList, p)
			}
		}
	}
	if raw := strings.TrimSpace(os.Getenv("VALIDATION_COMMAND")); raw != "" {
		cfg.Command = strings.Fields(raw)
	}
	if raw := strings.TrimSpace(os.Getenv("VALIDATION_TIMEOUT")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			cfg.Timeout = d
		}
	}
	if raw := strings.TrimSpace(os.Getenv("VALIDATION_OUTPUT_LIMIT")); raw != "" {
		var limit int
		if _, err := fmt.Sscanf(raw, "%d", &limit); err == nil && limit > 0 {
			cfg.OutputLimit = limit
		}
	}
	return cfg
}

// Result is the outcome of one validation run.
type Result struct {
	Status   string
	ExitCode int
	// Output is the combined, truncated stdout+stderr.
	Output   string
	Duration time.Duration
	// ErrorMessage carries a redacted, human-readable failure summary when Status is StatusFailed,
	// StatusTimedOut or StatusCancelled.
	ErrorMessage string
}

// Runner executes a single validation command against the repository.
type Runner struct {
	cfg Config
}

// NewRunner returns a Runner for the given config.
func NewRunner(cfg Config) (*Runner, error) {
	if cfg.RepoRoot == "" {
		return nil, fmt.Errorf("validation: RepoRoot must not be empty")
	}
	canonRepo, err := fileutil.ResolveCanonicalPath(cfg.RepoRoot)
	if err != nil {
		return nil, fmt.Errorf("validation: invalid RepoRoot %q: %w", cfg.RepoRoot, err)
	}
	cfg.RepoRoot = canonRepo

	if cfg.WorkDir == "" {
		cfg.WorkDir = canonRepo
	} else {
		canonWork, wErr := fileutil.ResolveCanonicalPath(cfg.WorkDir)
		if wErr != nil {
			return nil, fmt.Errorf("validation: invalid WorkDir %q: %w", cfg.WorkDir, wErr)
		}
		if !fileutil.IsWithinRoot(canonRepo, canonWork) {
			return nil, fmt.Errorf("validation: WorkDir %q escapes RepoRoot %q", cfg.WorkDir, cfg.RepoRoot)
		}
		cfg.WorkDir = canonWork
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.OutputLimit <= 0 {
		cfg.OutputLimit = DefaultOutputLimit
	}
	return &Runner{cfg: cfg}, nil
}

// Run executes the named command with args in the configured working directory, honoring context
// cancellation and the configured timeout.
func (r *Runner) Run(ctx context.Context, command string, args []string) Result {
	start := time.Now()

	if !r.isAllowed(command) {
		return Result{
			Status:       StatusFailed,
			ExitCode:     -1,
			Duration:     time.Since(start),
			ErrorMessage: fmt.Sprintf("validation command %q is not in the allow-list", command),
		}
	}

	ctx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = r.cfg.WorkDir
	cmd.Env = r.buildEnv()

	var combined bytes.Buffer
	limiter := &limitedWriter{w: &combined, limit: r.outputLimit()}
	cmd.Stdout = limiter
	cmd.Stderr = limiter

	err := cmd.Run()
	duration := time.Since(start)
	output := combined.String()
	if limiter.truncated {
		output += fmt.Sprintf("\n[output truncated at %d bytes]", r.outputLimit())
	}

	if err == nil {
		return Result{
			Status:   StatusPassed,
			ExitCode: 0,
			Output:   output,
			Duration: duration,
		}
	}

	if ctx.Err() != nil {
		status := StatusCancelled
		msg := "validation command was cancelled"
		if ctx.Err() == context.DeadlineExceeded {
			status = StatusTimedOut
			msg = fmt.Sprintf("validation command timed out after %s", r.cfg.Timeout)
		}
		return Result{
			Status:       status,
			ExitCode:     -1,
			Output:       output,
			Duration:     duration,
			ErrorMessage: msg,
		}
	}

	exitCode := -1
	if ee, ok := err.(*exec.ExitError); ok {
		exitCode = ee.ExitCode()
	}
	return Result{
		Status:       StatusFailed,
		ExitCode:     exitCode,
		Output:       output,
		Duration:     duration,
		ErrorMessage: fmt.Sprintf("validation command exited with code %d: %v", exitCode, err),
	}
}

func (r *Runner) isAllowed(command string) bool {
	if len(r.cfg.AllowList) == 0 {
		return false
	}
	cmdBase := baseName(command)
	for _, allowed := range r.cfg.AllowList {
		if baseName(allowed) == cmdBase || allowed == command {
			return true
		}
	}
	return false
}

var windowsOnlyEnvKeys = []string{
	"SystemRoot", "WINDIR", "COMSPEC", "TEMP", "TMP",
	"USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA",
	"SYSTEMDRIVE", "PROGRAMFILES", "PATHEXT",
}

func (r *Runner) buildEnv() []string {
	if r.cfg.Env != nil {
		return r.cfg.Env
	}
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	env := []string{"PATH=" + path}
	if runtime.GOOS == "windows" {
		for _, key := range windowsOnlyEnvKeys {
			if v := os.Getenv(key); v != "" {
				env = append(env, key+"="+v)
			}
		}
	}
	return env
}

func (r *Runner) outputLimit() int {
	if r.cfg.OutputLimit > 0 {
		return r.cfg.OutputLimit
	}
	return DefaultOutputLimit
}

// baseName returns the base name of a command (last path component, without extension on Windows).
func baseName(command string) string {
	parts := strings.FieldsFunc(command, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return command
	}
	base := parts[len(parts)-1]
	// Strip .exe on Windows for comparison.
	base = strings.TrimSuffix(base, ".exe")
	return base
}

type limitedWriter struct {
	w         *bytes.Buffer
	limit     int
	n         int
	truncated bool
}

func (lw *limitedWriter) Write(p []byte) (int, error) {
	if lw.n >= lw.limit {
		lw.truncated = true
		return len(p), nil
	}
	remaining := lw.limit - lw.n
	if len(p) > remaining {
		lw.truncated = true
		p = p[:remaining]
	}
	n, err := lw.w.Write(p)
	lw.n += n
	return len(p), err
}
