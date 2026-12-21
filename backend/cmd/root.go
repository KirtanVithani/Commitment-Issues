package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:     "ci",
	Aliases: []string{"CommitIssues", "commitissues", "commit-issues"},
	Short:   "ci (CommitIssues): AST-driven Git merge conflict analyzer and resolver",
	// Errors from subcommands are structured and deterministic; suppressing
	// usage output keeps CLI failures readable and machine-parseable.
	SilenceUsage:  true,
	SilenceErrors: true,
}

// SetVersion records the build version injected by the linker so that
// `ci --version` reports the real build instead of nothing at all.
func SetVersion(v string) {
	if v == "" {
		v = "dev"
	}
	rootCmd.Version = v
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}
