package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	ai "CommitIssues/internal/ai"
	"CommitIssues/internal/engine"
	"CommitIssues/internal/fileutil"

	"github.com/spf13/cobra"
)

var installGitConfig bool

var mergetoolCmd = &cobra.Command{
	Use:   "mergetool [base] [local] [remote] [merged]",
	Short: "Git mergetool driver: resolve a single conflict file and write to MERGED",
	Long: `Implements the git mergetool protocol. Git calls this as:
  commitment-issues mergetool $BASE $LOCAL $REMOTE $MERGED

The tool resolves the conflict and writes the result to the MERGED path.
Exit 0 means resolved; exit 1 means unresolved (manual edit required).

One-time setup:
  commitment-issues mergetool --install`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if installGitConfig {
			return installMergetoolConfig()
		}
		if len(args) != 4 {
			return fmt.Errorf("mergetool requires 4 arguments: base local remote merged\nRun 'ci mergetool --install' to configure git")
		}
		baseFile, localFile, remoteFile, mergedFile := args[0], args[1], args[2], args[3]
		return runMergetool(cmd.Context(), baseFile, localFile, remoteFile, mergedFile)
	},
}

func runMergetool(ctx context.Context, baseFile, localFile, remoteFile, mergedFile string) error {
	base, err := os.ReadFile(baseFile)
	if err != nil {
		return fmt.Errorf("read base file %s: %w", baseFile, err)
	}
	local, err := os.ReadFile(localFile)
	if err != nil {
		return fmt.Errorf("read local file %s: %w", localFile, err)
	}
	remote, err := os.ReadFile(remoteFile)
	if err != nil {
		return fmt.Errorf("read remote file %s: %w", remoteFile, err)
	}

	cfg := engine.DefaultConfig()
	cfg.AI = ai.ConfigFromEnv()

	result, err := engine.ResolveFileTriplet(ctx, mergedFile, string(base), string(local), string(remote), cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ci mergetool: resolution failed: %v\n", err)
		return err
	}

	if strings.TrimSpace(result.Resolution) == "" {
		fmt.Fprintf(os.Stderr, "ci mergetool: produced an empty resolution — refusing to write\n")
		return fmt.Errorf("empty resolution")
	}
	if strings.Contains(result.Resolution, "<<<<<<<") || strings.Contains(result.Resolution, "=======") || strings.Contains(result.Resolution, ">>>>>>>") {
		fmt.Fprintf(os.Stderr, "ci mergetool: produced content with unresolved conflict markers — refusing to write\n")
		return fmt.Errorf("resolution contains conflict markers")
	}

	const minScore = 70
	if result.VerificationScore < minScore {
		fmt.Fprintf(os.Stderr, "ci mergetool: verification score %d below threshold %d — manual review required\n",
			result.VerificationScore, minScore)
		return fmt.Errorf("below verification threshold")
	}

	perm := os.FileMode(0o644)
	if info, statErr := os.Stat(mergedFile); statErr == nil {
		perm = info.Mode().Perm()
	}
	if writeErr := fileutil.AtomicWrite(mergedFile, []byte(result.Resolution), perm); writeErr != nil {
		return fmt.Errorf("write merged file: %w", writeErr)
	}
	fmt.Printf("✓ Conflict resolved (verification score: %d/100, %d/%d collision(s) applied)\n",
		result.VerificationScore, result.Resolved, result.Collisions)
	return nil
}

func installMergetoolConfig() error {
	binaryPath, err := os.Executable()
	if err != nil {
		binaryPath = "ci"
	}
	binaryPath, _ = filepath.Abs(binaryPath)

	if runtime.GOOS == "windows" {
		binaryPath = strings.ReplaceAll(binaryPath, `\`, `/`)
	}

	configs := [][]string{
		{"config", "--global", "mergetool.ci.cmd", fmt.Sprintf(`"%s" mergetool "$BASE" "$LOCAL" "$REMOTE" "$MERGED"`, binaryPath)},
		{"config", "--global", "mergetool.ci.trustExitCode", "true"},
		{"config", "--global", "mergetool.ci.keepBackup", "false"},
	}

	for _, args := range configs {
		cmd := exec.Command("git", args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
	}

	fmt.Println("✓ Registered commitment-issues as your git mergetool.")
	fmt.Printf("  Binary: %s\n", binaryPath)
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  git mergetool --tool=ci            (resolve conflicts using CI)")
	fmt.Println("  git config --global merge.tool ci  (set CI as default mergetool)")
	return nil
}

func init() {
	mergetoolCmd.Flags().BoolVar(&installGitConfig, "install", false,
		"Register commitment-issues as a git mergetool in ~/.gitconfig")
	rootCmd.AddCommand(mergetoolCmd)
}
