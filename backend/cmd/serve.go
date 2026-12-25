package cmd

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"

	"CommitIssues/internal/api"
	"CommitIssues/internal/engine"
	"CommitIssues/internal/runstate"
	"CommitIssues/internal/settings"
	"CommitIssues/internal/validation"

	"github.com/spf13/cobra"
)

const (
	defaultPort = 8080
	// portTries is how many ports are tried in turn when the user did not ask for one.
	portTries = 20
)

var (
	port        string
	allowRemote bool
	noOpen      bool
)

var serveCmd = &cobra.Command{
	Use:   "serve [path]",
	Short: "Open the conflict map in your browser",
	Long: `Starts the dashboard on this computer and opens it in your browser.

Without --port, the first free port from 8080 is used, so several repositories can be open at once.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return serve(cmd.Context(), engine.ResolveScanRoot(pathArg(args)))
	},
}

func serve(ctx context.Context, root string) error {
	addrs := []string{normalizeListenAddr(port)}
	if port == "" {
		addrs = addrs[:0]
		for i := range portTries {
			addrs = append(addrs, fmt.Sprintf("127.0.0.1:%d", defaultPort+i))
		}
	}
	if err := validateListenAddr(addrs[0], allowRemote); err != nil {
		return err
	}
	store, err := settings.Open()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Warning:", err)
	}
	cfg := engine.DefaultConfig()
	if err := cfg.Validate(); err != nil {
		return err
	}
	run := runstate.NewRun()
	if checks := validation.ConfigFromEnv(); len(checks.AllowList) > 0 {
		run.SetValidationConfig(checks)
	}
	listening := false
	server := api.NewServer(api.Options{
		Run: run, History: runstate.NewHistoryFromEnv(runstate.DefaultHistoryLimit), Settings: store, Engine: &cfg,
		OnListen: func(url string) {
			listening = true
			fmt.Printf("Dashboard for %s\n  %s\nPress Ctrl+C to stop.\n", root, url)
			if !noOpen && isTerminal(os.Stdout) {
				if err := openBrowser(url); err != nil {
					fmt.Println("Open the address above in your browser.")
				}
			}
		},
	})
	server.Start(ctx, root)
	for _, addr := range addrs {
		if err = server.ListenAndServe(ctx, addr); listening || err == nil {
			return err
		}
	}
	return err
}

func validateListenAddr(listenAddr string, allowRemote bool) error {
	if allowRemote {
		return nil
	}
	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", listenAddr, err)
	}
	trimmed := strings.Trim(host, "[]")
	if strings.EqualFold(trimmed, "localhost") {
		return nil
	}
	if ip := net.ParseIP(trimmed); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("refusing to bind non-loopback address %q without --allow-remote", listenAddr)
}

// normalizeListenAddr defaults bare port strings (":8080" or "8080") to loopback ("127.0.0.1:8080") so the
// local companion server is never exposed to the network unless the caller explicitly specifies an
// interface host.
func normalizeListenAddr(raw string) string {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return fmt.Sprintf("127.0.0.1:%d", defaultPort)
	}
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		if !strings.Contains(addr, ":") {
			return "127.0.0.1:" + addr
		}
	}
	return addr
}

func init() {
	serveCmd.Flags().StringVarP(&port, "port", "p", "", "Address or port to listen on (default: first free port from 8080)")
	serveCmd.Flags().BoolVar(&noOpen, "no-open", false, "Do not open the browser")
	serveCmd.Flags().BoolVar(&allowRemote, "allow-remote", false, "Allow binding a non-loopback network interface")
	rootCmd.AddCommand(serveCmd)
}
