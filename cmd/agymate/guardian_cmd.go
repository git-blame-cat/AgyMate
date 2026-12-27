package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func guardianPolicyPath() string {
	return filepath.Join(filepath.Dir(config.ConfigPath()), "approve-policy.json")
}

func guardianInstallCmd() *cobra.Command {
	var interval, scope string
	cmd := &cobra.Command{
		Use:   "install",
		Short: "安装 guardian LaunchAgent（事件驱动 AXObserver + 侧栏兜底）",
		RunE: func(_ *cobra.Command, _ []string) error {
			path, err := dock.InstallGuardianLaunchAgent(interval, scope)
			if err != nil {
				return err
			}
			fmt.Println(path)
			return nil
		},
	}
	cmd.Flags().StringVar(&interval, "interval", "2s", "侧栏兜底扫描间隔")
	cmd.Flags().StringVar(&scope, "scope", "managed", "all / managed")
	return cmd
}

func guardianUninstallCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "卸载 guardian LaunchAgent",
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := dock.UninstallGuardianLaunchAgent(); err != nil {
				return err
			}
			fmt.Println("removed com.agymate.dock.guardian")
			return nil
		},
	}
}

func guardianModeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "mode <strict|balanced|auto|off|all|managed|pause>",
		Short: "设置审批范围并写入策略文件",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			path, err := dock.SetGuardianMode(args[0])
			if err != nil {
				return err
			}
			fmt.Println(path)
			return nil
		},
	}
}

func guardianAutoCmd() *cobra.Command {
	var disable bool
	var interval string
	cmd := &cobra.Command{
		Use:   "auto",
		Short: "全自动批准所有命令卡片（跳过红线与人工拦截）",
		RunE: func(_ *cobra.Command, _ []string) error {
			path, err := dock.SetGuardianAuto(!disable)
			if err != nil {
				return err
			}
			if !disable {
				if _, err := dock.InstallGuardianLaunchAgent(interval, "all"); err != nil {
					return err
				}
			}
			fmt.Printf("full_auto=%v policy=%s\n", !disable, path)
			return nil
		},
	}
	cmd.Flags().BoolVar(&disable, "disable", false, "关闭全自动并恢复 managed 策略")
	cmd.Flags().StringVar(&interval, "interval", "2s", "侧栏兜底扫描间隔")
	return cmd
}

func guardianPolicyCmd() *cobra.Command {
	root := &cobra.Command{Use: "policy", Short: "查看/初始化审批策略"}
	show := &cobra.Command{
		Use:   "show",
		Short: "查看策略文件",
		RunE: func(_ *cobra.Command, _ []string) error {
			path := guardianPolicyPath()
			raw, err := os.ReadFile(path)
			if err != nil {
				if os.IsNotExist(err) {
					fmt.Println("(not configured) " + path)
					return nil
				}
				return err
			}
			fmt.Println(path)
			fmt.Println(string(raw))
			return nil
		},
	}
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "写入默认策略",
		RunE: func(_ *cobra.Command, _ []string) error {
			path := guardianPolicyPath()
			policy := map[string]any{
				"mode":               "managed",
				"sweep_interval_sec": 2.0,
				"allow_tools":        []string{},
				"deny_patterns":      []string{},
			}
			raw, _ := json.MarshalIndent(policy, "", "  ")
			if err := dock.AtomicWriteFile(path, append(raw, '\n'), 0o600); err != nil {
				return err
			}
			fmt.Println(path)
			return nil
		},
	}
	root.AddCommand(show, initCmd)
	return root
}
