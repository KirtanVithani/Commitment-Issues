package cmd

import (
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

var (
	port        string
	allowRemote bool
)

var serveCmd = &cobra.Command{
	Use:   "serve [path]",
	Short: "Open the conflict map in your browser",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		addr := normalizeListenAddr(port)
		if err := validateListenAddr(addr, allowRemote); err != nil {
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
		server := api.NewServer(api.Options{
			Run: run, History: runstate.NewHistoryFromEnv(runstate.DefaultHistoryLimit), Settings: store, Engine: &cfg,
		})
		ctx := cmd.Context()
		server.Start(ctx, engine.ResolveScanRoot(pathArg(args)))
		return server.ListenAndServe(ctx, addr)
	},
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
		return "127.0.0.1:8080"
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
	serveCmd.Flags().StringVarP(&port, "port", "p", ":8080", "Address or port to listen on")
	serveCmd.Flags().BoolVar(&allowRemote, "allow-remote", false, "Allow binding a non-loopback network interface")
	rootCmd.AddCommand(serveCmd)
}
