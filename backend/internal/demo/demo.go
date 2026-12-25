// Package demo creates throwaway Git repositories that are stopped mid-merge.
package demo

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Options sizes the generated repository. Files == 0 creates the small sample project.
type Options struct {
	Files     int
	Lines     int
	Conflicts int
}

type variant int

const (
	base variant = iota
	ours
	theirs
)

type sourceFile struct {
	path               string
	base, ours, theirs string
}

// Create writes a repository to dir and merges two diverging branches so it is left in conflict.
func Create(ctx context.Context, dir string, opts Options) error {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s already exists and is not empty", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	files := sampleFiles()
	if opts.Files > 0 {
		files = scaleFiles(opts)
	}

	git := func(args ...string) error {
		full := append([]string{"-c", "user.name=Demo", "-c", "user.email=demo@example.com", "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)
		cmd := exec.CommandContext(ctx, "git", full...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	commit := func(v variant, message string) error {
		for _, f := range files {
			if err := writeVariant(dir, f, v); err != nil {
				return err
			}
		}
		if err := git("add", "-A"); err != nil {
			return err
		}
		return git("commit", "-q", "-m", message)
	}

	if err := git("init", "-q", "-b", "main"); err != nil {
		return err
	}
	if err := commit(base, "Initial import"); err != nil {
		return err
	}
	if err := git("checkout", "-q", "-b", "feature/pricing"); err != nil {
		return err
	}
	if err := commit(theirs, "Rework pricing"); err != nil {
		return err
	}
	if err := git("checkout", "-q", "main"); err != nil {
		return err
	}
	if err := commit(ours, "Harden checkout"); err != nil {
		return err
	}
	if err := git("merge", "--no-edit", "feature/pricing"); err == nil {
		return fmt.Errorf("demo branches merged without a conflict")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "MERGE_HEAD")); err != nil {
		return fmt.Errorf("demo merge did not start: %w", err)
	}
	return nil
}

func writeVariant(dir string, f sourceFile, v variant) error {
	content := f.base
	switch v {
	case ours:
		content = f.ours
	case theirs:
		content = f.theirs
	}
	path := filepath.Join(dir, filepath.FromSlash(f.path))
	if content == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if current, err := os.ReadFile(path); err == nil && string(current) == content {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func scaleFiles(opts Options) []sourceFile {
	lines := max(opts.Lines, 40)
	functions := max(lines/12, 3)
	out := make([]sourceFile, 0, opts.Files)
	for i := range opts.Files {
		f := sourceFile{path: fmt.Sprintf("src/module%02d/service%04d.ts", i%40, i)}
		f.base = scaleSource(i, functions, base, false)
		conflicted := i < opts.Conflicts
		f.ours = scaleSource(i, functions, ours, conflicted)
		f.theirs = scaleSource(i, functions, theirs, conflicted)
		if !conflicted {
			f.ours, f.theirs = f.base, f.base
			switch i % 9 {
			case 0:
				f.ours = scaleSource(i, functions, ours, false)
			case 1:
				f.theirs = scaleSource(i, functions, theirs, false)
			}
		}
		out = append(out, f)
	}
	return out
}

func scaleSource(file, functions int, v variant, conflicted bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "import { audit } from '../shared/audit'\nimport { run%d } from '../module%02d/service%04d'\n\n", (file+1)*1000, (file+1)%40, file+1)
	for n := range functions {
		limit, rate, note := 10, "1", ""
		if conflicted && n%17 == 3 {
			switch v {
			case ours:
				limit, rate = 25, "1.2"
			case theirs:
				limit, rate = 50, "options.rate"
			}
		}
		if v == ours && n%11 == 5 {
			note = "  audit('checked')\n"
		}
		if v == theirs && n%13 == 7 {
			note = "  audit('priced')\n"
		}
		callee := "audit"
		if n > 0 {
			callee = fmt.Sprintf("run%d", file*1000+n-1)
		}
		fmt.Fprintf(&b, `export function run%d(input, options) {
  const total = input.amount * %s
  const limit = %d
  if (total > limit) {
    return %s({ amount: total - limit }, options)
  }
%s  const rows = input.rows.map((row) => row.value + limit)
  audit(rows.length)
  return { total, rows }
}

`, file*1000+n, rate, limit, callee, note)
	}
	return b.String()
}
