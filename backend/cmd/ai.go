package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"CommitIssues/internal/ai"
	"CommitIssues/internal/settings"

	"github.com/spf13/cobra"
)

var (
	aiUpdate   settings.Update
	aiKeyStdin bool
)

var aiCmd = &cobra.Command{
	Use:   "ai",
	Short: "Choose the language model: local or through an API key",
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := settings.Open()
		if err != nil {
			return err
		}
		current := store.View()
		for _, group := range []struct {
			title string
			local bool
		}{{"Runs on your computer", true}, {"Uses an API key", false}} {
			fmt.Println(group.title)
			for _, spec := range ai.Catalog() {
				if spec.Local != group.local {
					continue
				}
				mark, model := " ", spec.DefaultModel
				if spec.ID == current.Provider {
					mark, model = "*", current.Model
				}
				fmt.Printf("  %s %-11s %-30s %s\n", mark, spec.ID, spec.Label, model)
			}
			fmt.Println()
		}
		fmt.Println("Switch with: ci ai use <provider> --model <name>")
		return nil
	},
}

var aiUseCmd = &cobra.Command{
	Use:   "use <provider>",
	Short: "Save a provider and model",
	Long: `Saves the provider used by every command and by the web app.

  ci ai use ollama --model qwen2.5-coder:7b
  ci ai use custom --url http://localhost:9000/v1 --model my-model
  echo "$KEY" | ci ai use anthropic --key-stdin`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := settings.Open()
		if err != nil {
			return err
		}
		aiUpdate.Provider = args[0]
		spec, ok := ai.FindSpec(args[0])
		if !ok {
			return fmt.Errorf("unknown provider %q; run `ci ai` to see the choices", args[0])
		}
		if aiUpdate.Model == "" {
			aiUpdate.Model = spec.DefaultModel
		}
		if aiKeyStdin {
			line, err := bufio.NewReader(os.Stdin).ReadString('\n')
			if err != nil && line == "" {
				return fmt.Errorf("read API key: %w", err)
			}
			aiUpdate.APIKey = strings.TrimSpace(line)
		}
		aiUpdate.RememberKey = aiUpdate.APIKey != "" || store.View().RememberKey
		if err := store.Save(aiUpdate); err != nil {
			return err
		}
		fmt.Printf("Using %s with %s\n", spec.Label, store.View().Model)
		if spec.NeedsKey && !store.View().HasKey {
			fmt.Println("Add a key with --key-stdin, in the web app's settings, or through AI_API_KEY.")
		}
		return nil
	},
}

var aiModelsCmd = &cobra.Command{
	Use:   "models",
	Short: "List the models the current provider offers",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := settings.Open()
		if err != nil {
			return err
		}
		models, err := ai.ListModels(cmd.Context(), store.Config())
		if err != nil {
			return err
		}
		for _, model := range models {
			fmt.Println(model)
		}
		return nil
	},
}

func init() {
	aiUseCmd.Flags().StringVarP(&aiUpdate.Model, "model", "m", "", "Model name")
	aiUseCmd.Flags().StringVar(&aiUpdate.BaseURL, "url", "", "Server address, for local or self-hosted models")
	aiUseCmd.Flags().BoolVar(&aiKeyStdin, "key-stdin", false, "Read the API key from standard input and save it")
	aiCmd.AddCommand(aiUseCmd, aiModelsCmd)
	rootCmd.AddCommand(aiCmd)
}
