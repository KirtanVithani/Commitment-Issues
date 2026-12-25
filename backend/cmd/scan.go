package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"CommitIssues/internal/engine"

	"github.com/spf13/cobra"
)

var scanJSON bool

var scanCmd = &cobra.Command{
	Use:   "scan [path]",
	Short: "List conflicted files",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		conflicts, repos, err := engine.FindConflicts(cmd.Context(), engine.ResolveScanRoot(pathArg(args)))
		if err != nil {
			return err
		}
		if scanJSON {
			return json.NewEncoder(os.Stdout).Encode(conflicts)
		}
		for _, repo := range repos {
			files := conflicts[repo]
			if len(files) == 0 {
				fmt.Printf("%s: no conflicts\n", repo)
				continue
			}
			fmt.Printf("%s: %d conflicted file(s)\n", repo, len(files))
			for _, file := range files {
				fmt.Printf("  %s\n", file)
			}
		}
		return nil
	},
}

func init() {
	scanCmd.Flags().BoolVar(&scanJSON, "json", false, "Print machine-readable output")
	rootCmd.AddCommand(scanCmd)
}
