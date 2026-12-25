package cmd

import (
	"fmt"
	"path/filepath"

	"CommitIssues/internal/demo"

	"github.com/spf13/cobra"
)

var demoOptions demo.Options

var demoCmd = &cobra.Command{
	Use:   "demo [directory]",
	Short: "Create a sample repository that is stopped mid-merge",
	Long: `Creates a small project with real merge conflicts to explore.

Pass --files to generate a large repository for performance testing:
  ci demo ./big --files 2000 --lines 250 --conflicts 60`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		dir := "ci-demo"
		if len(args) > 0 {
			dir = args[0]
		}
		if err := demo.Create(cmd.Context(), dir, demoOptions); err != nil {
			return err
		}
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		fmt.Printf("Created %s\nOpen it with: ci serve %q\n", dir, dir)
		return nil
	},
}

func init() {
	demoCmd.Flags().IntVar(&demoOptions.Files, "files", 0, "Generate this many files instead of the sample project")
	demoCmd.Flags().IntVar(&demoOptions.Lines, "lines", 250, "Approximate lines per generated file")
	demoCmd.Flags().IntVar(&demoOptions.Conflicts, "conflicts", 40, "How many generated files conflict")
	rootCmd.AddCommand(demoCmd)
}
