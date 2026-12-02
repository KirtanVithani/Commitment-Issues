package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"CommitIssues/internal/compare"

	"github.com/spf13/cobra"
)

var (
	reportOurs   string
	reportTheirs string
	reportFormat string
	reportRepo   string
)

var reportCmd = &cobra.Command{
	Use:   "report",
	Short: "Generate a merge risk report for two branches without touching the working tree",
	Example: `  ci report --ours feat/auth --theirs main
  ci report --ours feat/auth --theirs main --format markdown > risk.md
  ci report --ours HEAD --theirs origin/main --format json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		repoPath := "."
		if reportRepo != "" {
			repoPath = reportRepo
		}
		if len(args) > 0 {
			repoPath = args[0]
		}

		if reportOurs == "" || reportTheirs == "" {
			return fmt.Errorf("--ours and --theirs are required")
		}

		result, err := compare.CompareCommits(cmd.Context(), compare.Options{
			Repo1:     repoPath,
			OursRef:   reportOurs,
			TheirsRef: reportTheirs,
		})
		if err != nil {
			return fmt.Errorf("compare: %w", err)
		}

		switch strings.ToLower(reportFormat) {
		case "json":
			return json.NewEncoder(os.Stdout).Encode(result)
		case "markdown", "md":
			return renderMarkdownReport(result)
		default:
			return renderTerminalReport(result)
		}
	},
}

func renderMarkdownReport(result *compare.Result) error {
	fmt.Printf("# Merge Risk Report\n\n")
	fmt.Printf("**Comparing:** `%s` → `%s`\n\n", result.OursRef, result.TheirsRef)
	if result.BaseRef != "" {
		fmt.Printf("**Merge base:** `%s`\n\n", result.BaseRef)
	}

	s := result.Summary
	fmt.Printf("## Summary\n\n")
	fmt.Printf("| Metric | Count |\n|--------|-------|\n")
	fmt.Printf("| Total files changed | %d |\n", s.TotalFiles)
	fmt.Printf("| ⚠️ Structural collisions | %d |\n", s.StructuralCollisions)
	fmt.Printf("| ⚠️ Content conflicts | %d |\n", s.ContentConflicts)
	fmt.Printf("| ⚠️ Add-add conflicts | %d |\n", s.AddAddConflicts)
	fmt.Printf("| ⚠️ Delete-modify conflicts | %d |\n", s.DeleteModifyConflicts)
	fmt.Printf("| ⚠️ Rename conflicts | %d |\n", s.RenameConflicts)
	fmt.Printf("| Binary conflicts | %d |\n", s.BinaryConflicts)
	fmt.Printf("| Identical | %d |\n", s.Identical)
	fmt.Printf("\n")

	risky := filterRiskyFiles(result.Files)
	if len(risky) > 0 {
		fmt.Printf("## High-Risk Files\n\n")
		fmt.Printf("| File | Status | Notes |\n|------|--------|-------|\n")
		for _, f := range risky {
			fmt.Printf("| `%s` | %s | %s |\n", f.Path, f.Status, truncate(f.Explanation, 80))
		}
		fmt.Println()
	}

	return nil
}

func renderTerminalReport(result *compare.Result) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	s := result.Summary

	fmt.Fprintf(w, "Merge Risk Report: %s → %s\n\n", result.OursRef, result.TheirsRef)
	fmt.Fprintf(w, "Total files:\t%d\n", s.TotalFiles)
	fmt.Fprintf(w, "Structural collisions:\t%d\n", s.StructuralCollisions)
	fmt.Fprintf(w, "Content conflicts:\t%d\n", s.ContentConflicts)
	fmt.Fprintf(w, "Add-add conflicts:\t%d\n", s.AddAddConflicts)
	fmt.Fprintf(w, "Delete-modify:\t%d\n", s.DeleteModifyConflicts)
	fmt.Fprintf(w, "Rename conflicts:\t%d\n", s.RenameConflicts)
	fmt.Fprintf(w, "Binary:\t%d\n", s.BinaryConflicts)
	fmt.Fprintf(w, "Identical:\t%d\n", s.Identical)
	w.Flush()

	risky := filterRiskyFiles(result.Files)
	if len(risky) > 0 {
		fmt.Printf("\nHigh-risk files:\n")
		for _, f := range risky {
			fmt.Printf("  %-50s  %s\n", f.Path, f.Status)
			if f.Explanation != "" {
				fmt.Printf("    → %s\n", truncate(f.Explanation, 100))
			}
		}
	}

	return nil
}

func filterRiskyFiles(files []compare.FileComparison) []compare.FileComparison {
	risky := make([]compare.FileComparison, 0)
	for _, f := range files {
		switch f.Status {
		case compare.StatusStructuralCollision,
			compare.StatusContentConflict,
			compare.StatusAddAdd,
			compare.StatusDeleteModify,
			compare.StatusRenameConflict:
			risky = append(risky, f)
		}
	}
	return risky
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}

func init() {
	reportCmd.Flags().StringVar(&reportOurs, "ours", "", "Our branch or ref (required)")
	reportCmd.Flags().StringVar(&reportTheirs, "theirs", "", "Their branch or ref (required)")
	reportCmd.Flags().StringVar(&reportFormat, "format", "terminal", "Output format: terminal | markdown | json")
	reportCmd.Flags().StringVar(&reportRepo, "repo", "", "Path to git repository (default: current directory)")
	rootCmd.AddCommand(reportCmd)
}
