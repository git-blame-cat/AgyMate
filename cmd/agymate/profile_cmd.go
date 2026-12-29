package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hooks"
	"github.com/realchendahuang/AgyMate/internal/hubclient"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

func sanitizeInstancesForJSON(src []instances.Instance) []instances.Instance {
	out := make([]instances.Instance, len(src))
	copy(out, src)
	for i := range out {
		if out[i].Hub != nil {
			h := *out[i].Hub
			h.CSRFToken = ""
			out[i].Hub = &h
		}
	}
	return out
}

func cmdProfile() *cobra.Command {
	root := &cobra.Command{
		Use:   "profile",
		Short: "隔离实例沙盒生命周期管理 (拒绝操作 main 与 ide)",
	}

	var listJSON bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出全部实例与沙盒状态",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			instList := instances.DiscoverAll(cfg)
			if listJSON {
				printJSON(sanitizeInstancesForJSON(instList))
				return
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "实例ID\t类型\t运行状态\tPID\t绑定账号\t凭证状态\t损坏链接\t隔离状态\t环境同步\t客户端版本")
			for _, inst := range instList {
				runTxt := "已停止"
				if inst.Running {
					runTxt = "运行中"
				}
				acct := inst.Account
				if acct == "" {
					acct = "-"
				}
				isoTxt := "-"
				syncTxt := "-"
				if inst.Kind == instances.KindProfile {
					if inst.HostKeychainLinked {
						isoTxt = "共享宿主钥匙串!"
					} else {
						isoTxt = "正常"
					}
					syncTxt = cliProfileSyncStatus(inst)
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\t%d\t%s\t%s\t%s\n",
					inst.ID, cliInstKind(inst.Kind), runTxt, inst.MainPID, acct, cliAuthState(inst.AuthState), inst.BrokenSymlinks, isoTxt, syncTxt, cliProfileVersionStatus(inst))
			}
			_ = tw.Flush()
		},
	}
	listCmd.Flags().BoolVar(&listJSON, "json", false, "以 JSON 格式输出")
	root.AddCommand(listCmd)

	var syncRestart, syncJSON bool
	syncCmd := &cobra.Command{
		Use:   "sync [profile...]",
		Short: "将隔离实例收敛到当前 Antigravity 版本（停止实例自动清理旧缓存，--restart 优雅重启运行中窗口）",
		RunE: func(_ *cobra.Command, args []string) error {
			rep := instances.SyncProfiles(loadCfg(), instances.SyncOptions{
				Profiles:       args,
				RestartRunning: syncRestart,
			})
			if syncJSON {
				printJSON(rep)
				return nil
			}
			version := rep.InstalledVersion
			if version == "" {
				version = "未知"
			}
			fmt.Printf("当前 Antigravity: %s · 检查 %d 个隔离实例\n", version, rep.Checked)
			for _, r := range rep.Results {
				fmt.Printf("  - %-20s %s\n", r.Profile, cliProfileSyncResult(r))
			}
			if len(rep.Errors) > 0 {
				return fmt.Errorf("部分实例同步失败 (%d)", len(rep.Errors))
			}
			return nil
		},
	}
	syncCmd.Flags().BoolVar(&syncRestart, "restart", false, "依次优雅重启运行中的实例以加载新版本")
	syncCmd.Flags().BoolVar(&syncJSON, "json", false, "以 JSON 格式输出同步报告")

	var ws string
	var forceHeal bool
	launchCmd := &cobra.Command{
		Use:   "launch <profile>",
		Short: "启动指定隔离实例",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			pid, err := instances.LaunchProfile(loadCfg(), args[0], ws, forceHeal)
			if err != nil {
				return err
			}
			fmt.Printf("已启动 %s (PID %d)\n", args[0], pid)
			return nil
		},
	}
	launchCmd.Flags().StringVar(&ws, "workspace", "", "可选打开的工作区目录")
	launchCmd.Flags().BoolVar(&forceHeal, "heal", false, "启动前强制重建缓存")

	var forceStop bool
	stopCmd := &cobra.Command{
		Use:   "stop <profile>",
		Short: "安全停止指定隔离实例 (严格禁止 main / ide)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := instances.StopProfile(loadCfg(), args[0], forceStop); err != nil {
				return err
			}
			fmt.Printf("已停止 %s\n", args[0])
			return nil
		},
	}
	stopCmd.Flags().BoolVar(&forceStop, "force", false, "使用 SIGKILL 强制终止")

	var healAll, healForce, healUpgradeLinks, healSyncEnv, healMigrateShadowed, healSkipGemini, healJSON bool
	var healPolicy string
	healCmd := &cobra.Command{
		Use:   "heal [profile]",
		Short: "清理过期锁、修复/升级开发环境软链并安全迁移孤立实目录",
		RunE: func(_ *cobra.Command, args []string) error {
			opts, err := buildProfileHealOptions(healForce, healUpgradeLinks, healSyncEnv, healMigrateShadowed, healSkipGemini, healPolicy)
			if err != nil {
				return err
			}
			cfg := loadCfg()
			if healAll || len(args) == 0 {
				var reports []instances.HealReport
				var errs []string
				for _, inst := range instances.DiscoverAll(cfg) {
					if inst.Kind != instances.KindProfile {
						continue
					}
					rep, herr := instances.HealProfileWithOptions(cfg, inst.ID, opts)
					if herr != nil {
						errs = append(errs, fmt.Sprintf("%s: %v", inst.ID, herr))
						fmt.Fprintf(os.Stderr, "%s: %v\n", inst.ID, herr)
						continue
					}
					reports = append(reports, rep)
					if !healJSON {
						fmt.Print(formatHealReport(rep))
					}
				}
				if healJSON {
					if reports == nil {
						reports = []instances.HealReport{}
					}
					printJSON(reports)
				} else if len(reports) == 0 && len(errs) == 0 {
					fmt.Println("暂无隔离实例。")
				}
				if len(errs) > 0 {
					return fmt.Errorf("部分实例修复失败 (%d)", len(errs))
				}
				return nil
			}
			rep, err := instances.HealProfileWithOptions(cfg, args[0], opts)
			if err != nil {
				return err
			}
			if healJSON {
				printJSON(rep)
				return nil
			}
			fmt.Print(formatHealReport(rep))
			return nil
		},
	}
	healCmd.Flags().BoolVar(&healAll, "all", false, "修复全部隔离实例")
	healCmd.Flags().BoolVar(&healForce, "force", false, "强制清理已停止实例的临时渲染缓存")
	healCmd.Flags().BoolVar(&healUpgradeLinks, "upgrade-links", false, "将策略安全升级为 full 并原子备份迁移孤立实目录")
	healCmd.Flags().BoolVar(&healSyncEnv, "sync-env", false, "同步开发工具链软链与 .gemini 共享配置（默认升级为 full 并迁移孤立实目录）")
	healCmd.Flags().StringVar(&healPolicy, "policy", "", "显式指定目标符号链接策略: full|minimal|none")
	healCmd.Flags().BoolVar(&healMigrateShadowed, "migrate-shadowed", false, "将阻塞软链的孤立实目录原子备份迁移后重建软链")
	healCmd.Flags().BoolVar(&healSkipGemini, "skip-gemini-sync", false, "跳过 .gemini/config 共享配置同步")
	healCmd.Flags().BoolVar(&healJSON, "json", false, "以 JSON 格式输出修复详情")

	var opts instances.CreateProfileOpts
	var noMCP bool
	createCmd := &cobra.Command{
		Use:   "create <profile>",
		Short: "创建新的隔离实例沙盒",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.InheritMCP = !noMCP
			cfg := loadCfg()
			meta, err := instances.CreateProfile(cfg, opts)
			if err != nil {
				return err
			}
			_, _ = hooks.InstallHooks(cfg, "")
			printJSON(meta)
			if opts.Launch {
				pid, err := instances.LaunchProfile(cfg, opts.Name, opts.WorkspacePath, false)
				if err != nil {
					return err
				}
				fmt.Printf("已启动新实例 %s (PID %d)\n", opts.Name, pid)
			}
			return nil
		},
	}
	createCmd.Flags().StringVar(&opts.Description, "desc", "", "实例备注描述")
	createCmd.Flags().StringVar(&opts.LinksPolicy, "links", instances.SymlinkPolicyFull, "符号链接策略: full|minimal|none")
	createCmd.Flags().StringVar(&opts.InheritFrom, "inherit", "host", "配置继承源: host 或空")
	createCmd.Flags().BoolVar(&noMCP, "no-mcp", false, "跳过脱敏继承 mcp_config.json")
	createCmd.Flags().BoolVar(&opts.Launch, "launch", false, "创建后立即启动")
	createCmd.Flags().StringVar(&opts.WorkspacePath, "workspace", "", "启动时打开的工作区路径")

	var forceDelete bool
	deleteCmd := &cobra.Command{
		Use:   "delete <profile>",
		Short: "删除隔离实例目录及启动器 (严格禁止 main / ide)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := instances.DeleteProfile(loadCfg(), args[0], forceDelete); err != nil {
				return err
			}
			fmt.Printf("已删除隔离实例 %s\n", args[0])
			return nil
		},
	}
	deleteCmd.Flags().BoolVar(&forceDelete, "force", false, "若实例仍在运行先停止再删除")

	bindCmd := &cobra.Command{
		Use:   "bind <path> <instance>",
		Short: "将工作区目录绑定到指定实例（`agymate launch <ws>` 自动路由）",
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, err := loadCfgStrict()
			if err != nil {
				return err
			}
			key, err := normalizeWorkspaceBindingKey(args[0])
			if err != nil {
				return err
			}
			instID := strings.TrimSpace(args[1])
			if instID == "" {
				return errors.New("实例 ID 不能为空")
			}
			valid := instID == instances.KindMain || instID == instances.KindIDE
			if !valid {
				for _, it := range instances.DiscoverAll(cfg) {
					if it.ID == instID {
						valid = true
						break
					}
				}
			}
			if !valid {
				return fmt.Errorf("未找到实例 %q（可选: main|ide|已创建的 profile ID）", instID)
			}
			if cfg.WorkspaceBindings == nil {
				cfg.WorkspaceBindings = make(map[string]string)
			}
			cfg.WorkspaceBindings[key] = instID
			if err := config.Save(cfg); err != nil {
				return err
			}
			hubSynced := notifyWorkspaceBindingPatch(cfg, key, instID)
			suffix := ""
			if hubSynced {
				suffix = "（已同步运行中 Hub）"
			}
			fmt.Printf("已绑定工作区: %s -> %s%s\n", key, instID, suffix)
			return nil
		},
	}

	unbindCmd := &cobra.Command{
		Use:   "unbind <path>",
		Short: "解除指定工作区目录的实例绑定",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, err := loadCfgStrict()
			if err != nil {
				return err
			}
			key, err := normalizeWorkspaceBindingKey(args[0])
			if err != nil {
				return err
			}
			removedKey := ""
			if cfg.WorkspaceBindings != nil {
				if _, ok := cfg.WorkspaceBindings[key]; ok {
					removedKey = key
				} else {
					rawClean := filepath.Clean(strings.TrimSpace(args[0]))
					if _, ok := cfg.WorkspaceBindings[rawClean]; ok {
						removedKey = rawClean
					}
				}
			}
			if removedKey == "" {
				return fmt.Errorf("未找到工作区绑定: %s", key)
			}
			delete(cfg.WorkspaceBindings, removedKey)
			if err := config.Save(cfg); err != nil {
				return err
			}
			hubSynced := notifyWorkspaceBindingPatch(cfg, removedKey, nil)
			suffix := ""
			if hubSynced {
				suffix = "（已同步运行中 Hub）"
			}
			fmt.Printf("已解除工作区绑定: %s%s\n", removedKey, suffix)
			return nil
		},
	}

	var bindingsJSON bool
	bindingsCmd := &cobra.Command{
		Use:   "bindings",
		Short: "列出全部工作区与实例绑定规则",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			bindings := cfg.WorkspaceBindings
			if bindings == nil {
				bindings = map[string]string{}
			}
			if bindingsJSON {
				printJSON(bindings)
				return
			}
			if len(bindings) == 0 {
				fmt.Println("暂无工作区绑定（使用 `agymate profile bind <path> <instance>` 添加）。")
				return
			}
			keys := make([]string, 0, len(bindings))
			for k := range bindings {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "工作区路径\t绑定实例")
			for _, k := range keys {
				fmt.Fprintf(tw, "%s\t%s\n", k, bindings[k])
			}
			_ = tw.Flush()
		},
	}
	bindingsCmd.Flags().BoolVar(&bindingsJSON, "json", false, "以 JSON 格式输出")

	root.AddCommand(launchCmd, stopCmd, healCmd, syncCmd, createCmd, deleteCmd, bindCmd, unbindCmd, bindingsCmd)
	return root
}

func normalizeWorkspaceBindingKey(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("工作区路径不能为空")
	}
	expanded := config.ExpandPath(s)
	if abs, err := filepath.Abs(expanded); err == nil {
		expanded = abs
	}
	return filepath.Clean(expanded), nil
}

func notifyWorkspaceBindingPatch(cfg config.Config, key string, val any) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	payload := map[string]any{
		"workspaceBindings": map[string]any{key: val},
	}
	return hubclient.New(cfg.ListenAddr).PutJSON(ctx, "/api/config", payload, nil) == nil
}

func cliProfileSyncStatus(inst instances.Instance) string {
	policy := strings.ToLower(strings.TrimSpace(inst.SymlinkPolicy))
	if policy == "" {
		policy = "-"
	}
	if policy == instances.SymlinkPolicyNone {
		return "none"
	}
	if inst.EnvDriftCount > 0 {
		return fmt.Sprintf("%s(待同步 %d 项)", policy, inst.EnvDriftCount)
	}
	if inst.ShellBridgeMissing {
		return policy + "(待补齐Shell桥接)"
	}
	if policy == instances.SymlinkPolicyMinimal {
		return "minimal(建议升级)"
	}
	return policy + "(完好)"
}

// cliProfileVersionStatus renders the isolated profile's client-version alignment.
func cliProfileVersionStatus(inst instances.Instance) string {
	app := strings.TrimSpace(inst.AppVersion)
	if app == "" {
		return "-"
	}
	switch {
	case inst.RuntimeStale:
		live := strings.TrimSpace(inst.RuntimeVersion)
		if live == "" {
			live = strings.TrimSpace(inst.RecordedAppVersion)
		}
		if live == "" {
			live = "旧版"
		}
		return fmt.Sprintf("%s→%s(待重启)", live, app)
	case inst.VersionStale:
		old := strings.TrimSpace(inst.RecordedAppVersion)
		if old == "" {
			old = "未记录"
		}
		return fmt.Sprintf("%s→%s(待同步)", old, app)
	case strings.TrimSpace(inst.RecordedAppVersion) != "":
		return inst.RecordedAppVersion + "(已对齐)"
	default:
		return app
	}
}

// cliProfileSyncResult renders one SyncReport entry for `agymate profile sync`.
func cliProfileSyncResult(r instances.ProfileSyncResult) string {
	version := ""
	if r.NewVersion != "" {
		version = " · Antigravity " + r.NewVersion
	}
	switch r.Status {
	case "synced":
		extra := version
		if len(r.CachesPurged) > 0 {
			extra += fmt.Sprintf(" · 清理旧缓存 %d 项", len(r.CachesPurged))
		}
		return "已同步" + extra
	case "restarted":
		return "已优雅重启并加载新版本" + version
	case "running":
		if r.NeedsRestart {
			old := r.OldVersion
			if old == "" {
				old = "旧版"
			}
			return fmt.Sprintf("运行中（%s→%s，需 --restart 优雅重启）", old, r.NewVersion)
		}
		return "运行中（已是最新）" + version
	case "up-to-date":
		return "已是最新" + version
	case "error":
		return "失败: " + r.Error
	default:
		return r.Status
	}
}

func buildProfileHealOptions(force, upgradeLinks, syncEnv, migrateShadowed, skipGeminiSync bool, policy string) (instances.HealOptions, error) {
	p := strings.ToLower(strings.TrimSpace(policy))
	if p != "" && p != instances.SymlinkPolicyFull && p != instances.SymlinkPolicyMinimal && p != instances.SymlinkPolicyNone {
		return instances.HealOptions{}, fmt.Errorf("无效的 --policy %q（可选: full|minimal|none）", policy)
	}
	opts := instances.HealOptions{
		Force:           force,
		UpgradePolicy:   p,
		MigrateShadowed: migrateShadowed,
		SkipGeminiSync:  skipGeminiSync,
	}
	if upgradeLinks || syncEnv {
		if opts.UpgradePolicy == "" {
			opts.UpgradePolicy = instances.SymlinkPolicyFull
		}
		opts.MigrateShadowed = true
	}
	return opts, nil
}

func formatHealReport(rep instances.HealReport) string {
	var b strings.Builder
	header := fmt.Sprintf("[%s]", rep.Profile)
	if rep.SkippedRunning {
		header += " (运行中：已跳过锁与缓存清理，仅执行安全软链/同步修复)"
	}
	b.WriteString(header + "\n")

	changed := false
	if rep.PolicyUpgraded {
		changed = true
		b.WriteString(fmt.Sprintf("  - 策略升级: %s -> %s\n", rep.PolicyBefore, rep.PolicyAfter))
	}
	if rep.VersionChanged {
		changed = true
		b.WriteString(fmt.Sprintf("  - 版本变更: %s -> %s\n", rep.OldVersion, rep.NewVersion))
	}
	if len(rep.SymlinksRemoved) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 移除不安全软链 (%d): %s\n", len(rep.SymlinksRemoved), strings.Join(rep.SymlinksRemoved, ", ")))
	}
	if len(rep.SymlinksRepaired) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 补齐/修复软链 (%d): %s\n", len(rep.SymlinksRepaired), strings.Join(rep.SymlinksRepaired, ", ")))
	}
	if len(rep.SymlinksMigrated) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 迁移孤立实目录 (%d): %s\n", len(rep.SymlinksMigrated), strings.Join(rep.SymlinksMigrated, ", ")))
	}
	if len(rep.ShellBridgeUpdated) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 更新 Shell HOME 桥接 (%d): %s\n", len(rep.ShellBridgeUpdated), strings.Join(rep.ShellBridgeUpdated, ", ")))
	}
	if rep.BackupDir != "" {
		changed = true
		b.WriteString(fmt.Sprintf("  - 原子备份目录: %s\n", rep.BackupDir))
	}
	if len(rep.GeminiSynced) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 同步 .gemini 共享配置 (%d): %s\n", len(rep.GeminiSynced), strings.Join(rep.GeminiSynced, ", ")))
	}
	if len(rep.LocksCleaned) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 清理过期锁 (%d): %s\n", len(rep.LocksCleaned), strings.Join(rep.LocksCleaned, ", ")))
	}
	if len(rep.CachesPurged) > 0 {
		changed = true
		b.WriteString(fmt.Sprintf("  - 清理临时缓存 (%d): %s\n", len(rep.CachesPurged), strings.Join(rep.CachesPurged, ", ")))
	}
	if rep.UpdaterSuppressed {
		changed = true
		b.WriteString("  - 已抑制自动更新器\n")
	}
	if !changed {
		b.WriteString("  - 状态正常，无需变更\n")
	}
	return b.String()
}
