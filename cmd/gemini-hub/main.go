// Command gemini-hub is the unified single-binary backend, CLI (dock/swarm),
// host-daemon, and shell-mcp runtime embedded inside GeminiHub.app.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/version"
)

func main() {
	// 通过同目录软链 gemini-shell-mcp 启动时，零解析直进 stdio MCP 模式
	if filepath.Base(os.Args[0]) == "gemini-shell-mcp" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		srv := dock.NewShellMCPServer()
		if err := srv.ServeStdio(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "shell-mcp error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// 无参数或传入 server 标志（--addr/--token/--app-path/--ready-file）时，默认以 GeminiHub.app 状态后端启动
	if shouldRunHubServer(os.Args[1:]) {
		runHubServer(os.Args[1:])
		return
	}

	root := buildRootCmd()
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func shouldRunHubServer(args []string) bool {
	if len(args) == 0 {
		return true
	}
	first := strings.TrimSpace(args[0])
	if !strings.HasPrefix(first, "-") {
		return false
	}
	switch first {
	case "-h", "--help", "-v", "--version":
		return false
	default:
		return true
	}
}

func buildRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "gemini-hub",
		Short:         "Gemini Hub — Gemini.app 本地编排、零弹窗终端 MCP、自动审批与 DAG Swarm 单核运行时",
		Version:       version.Full(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.AddCommand(
		cmdServeHub(),
		cmdDock(),
		cmdSwarm(),
		cmdTopHostDaemon(),
		cmdTopShellMCP(),
		cmdVersion(),
	)
	return root
}

func cmdServeHub() *cobra.Command {
	return &cobra.Command{
		Use:                "serve",
		Short:              "启动 Gemini Hub 本地状态后端及内置 host-daemon / guardian",
		DisableFlagParsing: true,
		Run: func(_ *cobra.Command, args []string) {
			runHubServer(args)
		},
	}
}

func cmdTopHostDaemon() *cobra.Command {
	return &cobra.Command{
		Use:   "host-daemon",
		Short: "运行非沙箱宿主机工具执行守护（供沙箱内 gemini-shell-mcp 转发调用）",
		RunE: func(_ *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return dock.ServeHostDaemon(ctx)
		},
	}
}

func cmdTopShellMCP() *cobra.Command {
	return &cobra.Command{
		Use:   "shell-mcp",
		Short: "以 stdio JSON-RPC 模式运行内置 gemini-shell-mcp",
		RunE: func(_ *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return dock.NewShellMCPServer().ServeStdio(ctx)
		},
	}
}

func cmdVersion() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "输出 Gemini Hub 版本号",
		Run: func(_ *cobra.Command, _ []string) {
			if asJSON {
				printJSON(map[string]any{
					"version":     version.Version,
					"fullVersion": version.Full(),
					"commit":      version.EffectiveCommit(),
					"buildTime":   version.BuildTime,
				})
				return
			}
			fmt.Printf("gemini-hub %s\n", version.Full())
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}

func defaultDockEngineConfig() dock.EngineConfig {
	autoRestart := true
	return dock.EngineConfig{
		StateDir:    dock.DefaultStateDir(""),
		HelperBin:   resolveBundledAXHelperPath(),
		AutoRestart: &autoRestart,
	}
}

func newDockEngine() *dock.Engine {
	return dock.NewEngine(defaultDockEngineConfig())
}

func newDockManager() *dock.Manager {
	return dock.NewManager(defaultDockEngineConfig())
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
