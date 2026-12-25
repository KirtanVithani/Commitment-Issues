package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"CommitIssues/internal/engine"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "ci",
	Short: "Understand and resolve Git merge conflicts at the level of functions and classes",
	Long: `Understand and resolve Git merge conflicts at the level of functions and classes.

Run ci inside a Git repository to open the dashboard for it.`,
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := exec.CommandContext(cmd.Context(), "git", "rev-parse", "--git-dir").Run(); err != nil {
			return errors.New("this folder is not a Git repository. Go to your project and run ci again, or try the sample with: ci demo")
		}
		return serve(cmd.Context(), engine.ResolveScanRoot("."))
	},
}

// SetVersion records the build version shown by `ci --version`.
func SetVersion(v string) {
	if v == "" {
		v = "dev"
	}
	rootCmd.Version = v
}

// Execute runs the CLI and exits with status 1 on failure.
func Execute() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := rootCmd.ExecuteContext(ctx); err != nil {
		if !errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, "Error:", err)
		}
		os.Exit(1)
	}
}

func pathArg(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return "."
}
