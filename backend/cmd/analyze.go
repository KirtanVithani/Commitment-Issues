package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"

	"CommitIssues/internal/engine"
	"CommitIssues/internal/mergemap"
	"CommitIssues/internal/runstate"

	"github.com/spf13/cobra"
)

var analyzeJSON bool

var analyzeCmd = &cobra.Command{
	Use:     "analyze [path]",
	Aliases: []string{"analyse"},
	Short:   "Show which functions and classes each conflict touches",
	Args:    cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg := engine.DefaultConfig()
		if err := cfg.Validate(); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), cfg.Timeout)
		defer cancel()

		conflicts, repos, err := engine.FindConflicts(ctx, engine.ResolveScanRoot(pathArg(args)))
		if err != nil {
			return err
		}
		run := runstate.NewRun()
		out := bufio.NewWriter(os.Stdout)
		defer out.Flush()
		failed := 0
		for _, repo := range repos {
			if len(conflicts[repo]) == 0 {
				continue
			}
			result, err := engine.ProcessRepository(ctx, run, repo, conflicts[repo], cfg, false)
			if err != nil {
				return err
			}
			failed += len(result.Failed)
			if analyzeJSON {
				continue
			}
			for _, outcome := range result.Outcomes {
				fmt.Fprint(out, outcome.Output)
			}
			fmt.Fprintf(out, "\n%s", result.Summary())
		}
		switch {
		case analyzeJSON:
			if err := json.NewEncoder(out).Encode(mergemap.Build(run.AllAnalyses(), nil)); err != nil {
				return err
			}
		case len(conflicts) == 0:
			fmt.Fprintln(out, "No conflicts found.")
		}
		if failed > 0 {
			return fmt.Errorf("%d file(s) could not be analyzed", failed)
		}
		return nil
	},
}

func init() {
	analyzeCmd.Flags().BoolVar(&analyzeJSON, "json", false, "Print the conflict map as JSON")
	rootCmd.AddCommand(analyzeCmd)
}
