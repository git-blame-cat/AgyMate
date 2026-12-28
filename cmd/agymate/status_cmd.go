package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/frontend"
	"github.com/realchendahuang/AgyMate/internal/cdp"
	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hub"
	"github.com/realchendahuang/AgyMate/internal/hubclient"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/service"
)

func fetchOverviewViaHub(cfg config.Config) (hub.OverviewPayload, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var ov hub.OverviewPayload
	if err := hubclient.New(cfg.ListenAddr).GetJSON(ctx, "/api/overview", &ov); err != nil {
		return hub.OverviewPayload{}, false
	}
	return ov, true
}

func fetchRecommendViaHub(cfg config.Config, pool string) (hub.QuotaRecommendation, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	var rec hub.QuotaRecommendation
	err := hubclient.New(cfg.ListenAddr).GetJSON(ctx, "/api/quota/recommend?pool="+pool, &rec)
	if err != nil {
		if se, ok := hubclient.IsStatusError(err); ok {
			return hub.QuotaRecommendation{}, true, fmt.Errorf("Hub 返回 HTTP %d: %s", se.StatusCode, se.Body)
		}
		if strings.Contains(err.Error(), "decode response JSON") {
			return hub.QuotaRecommendation{}, true, fmt.Errorf("解析 Hub 推荐响应失败: %w", err)
		}
		return hub.QuotaRecommendation{}, false, nil
	}
	return rec, true, nil
}

func cmdServe() *cobra.Command {
	var addr string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "启动本地 Loopback HTTP Hub 与后台遥测/CDP守护",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadCfgStrict()
			if err != nil {
				return err
			}
			if strings.TrimSpace(addr) != "" {
				cfg.ListenAddr = strings.TrimSpace(addr)
			}
			if err := config.ValidateListenAddr(cfg.ListenAddr); err != nil {
				return err
			}
			srv := hub.NewServer(cfg, frontend.FS())
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			srv.Start(ctx)

			httpSrv := &http.Server{
				Addr:              cfg.ListenAddr,
				Handler:           srv.Handler(),
				ReadHeaderTimeout: 10 * time.Second,
				BaseContext:       func(_ net.Listener) context.Context { return ctx },
			}

			errCh := make(chan error, 1)
			go func() {
				fmt.Printf("AgyMate Hub listening on http://%s\n", cfg.ListenAddr)
				if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					errCh <- err
				}
				close(errCh)
			}()

			waitBG := func() {
				done := make(chan struct{})
				go func() {
					srv.Wait()
					close(done)
				}()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
				}
			}

			select {
			case <-ctx.Done():
				shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				serr := httpSrv.Shutdown(shutCtx)
				waitBG()
				return serr
			case err := <-errCh:
				stop()
				waitBG()
				return err
			}
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "", "监听地址 (默认读取 config.json 的 127.0.0.1:3778)")
	return cmd
}

func cmdService() *cobra.Command {
	root := &cobra.Command{
		Use:   "service",
		Short: "管理 AgyMate Hub 后台常驻服务 (macOS LaunchAgent / Linux systemd)",
	}

	var binPath string
	installCmd := &cobra.Command{
		Use:   "install",
		Short: "安装并启动 AgyMate Hub 后台服务（自动迁移旧服务配置）",
		RunE: func(_ *cobra.Command, _ []string) error {
			msg, err := service.Install(binPath)
			if err != nil {
				return err
			}
			fmt.Println(msg)
			return nil
		},
	}
	installCmd.Flags().StringVar(&binPath, "bin", "", "agymate 可执行文件路径（默认当前二进制）")

	uninstallCmd := &cobra.Command{
		Use:   "uninstall",
		Short: "停止并移除 AgyMate Hub 后台服务",
		RunE: func(_ *cobra.Command, _ []string) error {
			msg, err := service.Uninstall()
			if err != nil {
				return err
			}
			fmt.Println(msg)
			return nil
		},
	}

	restartCmd := &cobra.Command{
		Use:   "restart",
		Short: "重启 AgyMate Hub 后台服务",
		RunE: func(_ *cobra.Command, _ []string) error {
			msg, err := service.Restart()
			if err != nil {
				return err
			}
			fmt.Println(msg)
			return nil
		},
	}

	var asJSON bool
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "查看 AgyMate Hub 后台服务运行状态",
		RunE: func(_ *cobra.Command, _ []string) error {
			info, err := service.Status()
			if err != nil {
				return err
			}
			if asJSON {
				printJSON(info)
				return nil
			}
			instTxt := "未安装"
			if info.Installed {
				instTxt = "已安装"
			}
			runTxt := "未运行"
			if info.Running {
				runTxt = "运行中"
			}
			fmt.Printf("服务管理: %s (%s)\n安装状态: %s\n运行状态: %s\n",
				info.Manager, info.Label, instTxt, runTxt)
			if info.UnitPath != "" {
				fmt.Printf("服务文件: %s\n", info.UnitPath)
			}
			if info.Detail != "" {
				fmt.Printf("运行详情: %s\n", info.Detail)
			}
			return nil
		},
	}
	statusCmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")

	root.AddCommand(installCmd, uninstallCmd, restartCmd, statusCmd)
	return root
}

func cmdStatus() *cobra.Command {
	var asJSON bool
	var watch bool
	var interval time.Duration
	cmd := &cobra.Command{
		Use:   "status",
		Short: "显示所有账号与客户端状态、配额、上下文与今日账单（支持 --watch 实时刷新）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			if watch {
				return runStatusWatch(cfg, interval)
			}
			ov, ok := fetchOverviewViaHub(cfg)
			if !ok {
				srv := hub.NewServer(cfg, nil)
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				srv.PollOnce(ctx)
				ov = srv.BuildOverview()
			}
			if asJSON {
				printJSON(ov)
				return nil
			}
			printStatusOverview(ov)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	cmd.Flags().BoolVar(&watch, "watch", false, "持续刷新终端驾驶舱视图")
	cmd.Flags().DurationVar(&interval, "interval", 5*time.Second, "--watch 刷新间隔（最小 2s）")
	return cmd
}

func printStatusOverview(ov hub.OverviewPayload) {
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "账号\t实例槽位\t状态\t套餐\t配额\t上下文\t今日账单")
	for _, acct := range ov.Accounts {
		slotNames := make([]string, 0, len(acct.Instances))
		for _, iv := range acct.Instances {
			slotNames = append(slotNames, iv.ID)
		}
		slotsStr := strings.Join(slotNames, "+")
		if slotsStr == "" {
			slotsStr = "-"
		}
		stateStr := cliLiveState(acct.LiveState)
		if acct.CachedQuota {
			stateStr += " (缓存)"
		}
		plan := acct.PlanName
		if plan == "" {
			plan = "-"
		}
		quotaStr := "-"
		if len(acct.Buckets) > 0 {
			picked := acct.Buckets[0]
			for _, b := range acct.Buckets {
				if !b.Disabled {
					picked = b
					break
				}
			}
			if picked.Disabled {
				quotaStr = "不适用"
			} else {
				q := fmt.Sprintf("%.0f%%", picked.RemainingPct)
				if acct.CachedQuota {
					q += "*"
				}
				quotaStr = q
			}
		}
		ctxPct := "-"
		if acct.Context != nil {
			ctxPct = fmt.Sprintf("%.0f%%", acct.Context.UsagePct)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			acct.DisplayName, slotsStr, stateStr, plan, quotaStr, ctxPct, cliMoney(acct.TodayUSD, ov.Pricing))
	}
	_ = tw.Flush()
	var leakWarns []string
	var driftProfiles []string
	var versionStaleProfiles []string
	var versionRestartProfiles []string
	for _, iv := range ov.Instances {
		if iv.AccountMismatch != "" {
			expected := iv.SandboxAccount
			if expected == "" {
				expected = iv.Account
			}
			leakWarns = append(leakWarns, fmt.Sprintf("  - %s: 实时读到 %s（期望沙盒账号 %s），请勿在该窗口内退出登录！", iv.ID, iv.AccountMismatch, expected))
		} else if iv.HostKeychainLinked {
			leakWarns = append(leakWarns, fmt.Sprintf("  - %s: 仍软链宿主机 Library/Keychains（Antigravity >= 2.36 启动后会串号）", iv.ID))
		}
		if iv.Kind == instances.KindProfile && iv.SymlinkPolicy != instances.SymlinkPolicyNone &&
			(iv.SymlinkPolicy == instances.SymlinkPolicyMinimal || iv.EnvDriftCount > 0 || iv.ShellBridgeMissing) {
			driftProfiles = append(driftProfiles, iv.ID)
		}
		if iv.Kind == instances.KindProfile && iv.VersionStale {
			versionStaleProfiles = append(versionStaleProfiles, iv.ID)
		}
		if iv.Kind == instances.KindProfile && iv.RuntimeStale {
			versionRestartProfiles = append(versionRestartProfiles, iv.ID)
		}
	}
	if len(leakWarns) > 0 {
		fmt.Println()
		fmt.Println("警告: 检测到隔离实例账号隔离异常:")
		for _, line := range leakWarns {
			fmt.Println(line)
		}
		fmt.Println("修复建议: 先运行 `agymate doctor --fix` 移除宿主机钥匙串软链，再重启对应隔离实例。")
	}
	if len(driftProfiles) > 0 {
		fmt.Println()
		fmt.Printf("提示: %d 个隔离实例开发环境待同步 (%s)，可运行 `agymate profile heal --all --upgrade-links` 或 `agymate doctor --fix` 一键安全升级。\n",
			len(driftProfiles), strings.Join(driftProfiles, ", "))
	}
	if len(versionStaleProfiles) > 0 || len(versionRestartProfiles) > 0 {
		fmt.Println()
		if len(versionStaleProfiles) > 0 {
			fmt.Printf("提示: 客户端已更新到 Antigravity %s，%d 个已停止实例将在下次启动前自动清理旧版本缓存（%s）。\n",
				ov.AppVersion, len(versionStaleProfiles), strings.Join(versionStaleProfiles, ", "))
		}
		if len(versionRestartProfiles) > 0 {
			fmt.Printf("提示: %d 个运行中窗口仍在使用更新前的版本（%s），需优雅重启才能加载新版本；可运行 `agymate profile sync --restart` 一键收敛。\n",
				len(versionRestartProfiles), strings.Join(versionRestartProfiles, ", "))
		}
	}
	if ov.Colab.Enabled {
		fmt.Println()
		if len(ov.Colab.Accounts) > 0 {
			fmt.Printf("Colab 云算力池: %.2f CCU ($%.2f) | 消耗: %.2f CCU/小时 | 活跃实例: %d 台 (%d 个账号)\n",
				ov.Colab.CurrentBalance, ov.Colab.EstimatedValueUSD,
				ov.Colab.ConsumptionRateHourly, ov.Colab.AssignmentsCount, len(ov.Colab.Accounts))
			for _, ca := range ov.Colab.Accounts {
				name := ca.Account
				if name == "" {
					name = "<未知账号>"
				}
				if ca.OK {
					fmt.Printf("  - %-28s [%s] %.2f CCU | %.2f/小时 | %d 台\n",
						name, ca.Source, ca.CurrentBalance, ca.ConsumptionRateHourly, ca.AssignmentsCount)
				} else {
					fmt.Printf("  - %-28s [%s] %s (%s)\n",
						name, ca.Source, cliColabStatus(ca.Status), ca.LastError)
				}
			}
		} else if ov.Colab.OK {
			hw := strings.Join(ov.Colab.EligibleGPUs, ",")
			if hw == "" {
				hw = "-"
			}
			fmt.Printf("Colab 云算力: %.2f CCU ($%.2f) | 消耗: %.2f CCU/小时 | 活跃实例: %d 台 | 加速规格: %s\n",
				ov.Colab.CurrentBalance, ov.Colab.EstimatedValueUSD,
				ov.Colab.ConsumptionRateHourly, ov.Colab.AssignmentsCount, hw)
		} else {
			fmt.Printf("Colab 云算力: %s (%s)\n", cliColabStatus(ov.Colab.Status), ov.Colab.LastError)
		}
	}
}

func cmdQuota() *cobra.Command {
	var asJSON bool
	var best bool
	var pool string
	cmd := &cobra.Command{
		Use:   "quota",
		Short: "查询各在线实例的分桶配额、重置倒计时与速率耗尽预警（支持 --best 只读推荐）",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := loadCfg()
			if best {
				normPool, err := hub.NormalizeRecommendPool(pool)
				if err != nil {
					return err
				}
				var rec hub.QuotaRecommendation
				if r, ok, rerr := fetchRecommendViaHub(cfg, normPool); rerr != nil {
					return rerr
				} else if ok {
					rec = r
				} else {
					state := config.LoadState("")
					rpcCli := rpc.NewClient()
					instList := instances.DiscoverAll(cfg)
					ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
					defer cancel()
					views := make([]hub.InstanceView, 0, len(instList))
					for _, inst := range instList {
						iv := hub.InstanceView{Instance: inst}
						if inst.Hub != nil {
							expectedSandbox := ""
							if inst.Kind == instances.KindProfile {
								expectedSandbox = inst.SandboxAccount
							}
							snap := rpcCli.FetchInstanceForSandbox(ctx, inst.ID, inst.Hub, state, expectedSandbox)
							iv.Snapshot = &snap
							if inst.Kind == instances.KindProfile && inst.SandboxAccount != "" &&
								strings.TrimSpace(snap.Email) != "" && !strings.EqualFold(strings.TrimSpace(snap.Email), inst.SandboxAccount) {
								iv.AccountMismatch = strings.TrimSpace(snap.Email)
							}
						}
						views = append(views, iv)
					}
					_ = state.SaveIfDirty()
					rec = hub.RecommendBestInstance(hub.OverviewPayload{Instances: views}, normPool)
				}
				if asJSON {
					printJSON(rec)
					return nil
				}
				if !rec.OK {
					if len(rec.StandbyCandidates) > 0 {
						st := rec.StandbyCandidates[0]
						fmt.Printf("暂无在线推荐；待命满血实例: %s (%s) · %s %.0f%%（可运行 `agymate profile launch %s` 启动）\n",
							st.InstanceID, st.Email, st.WindowName, st.RemainingPct, st.InstanceID)
						return nil
					}
					return errors.New(rec.Reason)
				}
				fmt.Printf("推荐实例: %s (%s) | 目标池: %s | 窗口: %s | 剩余: %.1f%%",
					rec.InstanceID, rec.Email, rec.Pool, rec.WindowName, rec.RemainingPct)
				if rec.ResetIn != "" {
					fmt.Printf(" | 重置: %s", rec.ResetIn)
				}
				fmt.Printf("\n原因: %s\n", rec.Reason)
				if len(rec.StandbyCandidates) > 0 {
					var sb []string
					for _, st := range rec.StandbyCandidates {
						sb = append(sb, fmt.Sprintf("%s(%.0f%%)", st.InstanceID, st.RemainingPct))
					}
					fmt.Printf("待命满血候选: %s\n", strings.Join(sb, ", "))
				}
				return nil
			}
			type quotaEntry struct {
				Instance string            `json:"instance"`
				Account  string            `json:"account"`
				Plan     string            `json:"plan"`
				Buckets  []rpc.QuotaBucket `json:"buckets"`
				Models   []rpc.ModelQuota  `json:"models"`
			}
			var out []quotaEntry
			// Prefer live Hub snapshot so CLI never races with the daemon writing state.json.
			if ov, ok := fetchOverviewViaHub(cfg); ok {
				for _, iv := range ov.Instances {
					if iv.Snapshot == nil {
						continue
					}
					acc := iv.Account
					if acc == "" {
						acc = iv.Snapshot.Email
					}
					out = append(out, quotaEntry{
						Instance: iv.ID,
						Account:  acc,
						Plan:     iv.Snapshot.PlanName,
						Buckets:  iv.Snapshot.Buckets,
						Models:   iv.Snapshot.Models,
					})
				}
			} else {
				state := config.LoadState("")
				rpcCli := rpc.NewClient()
				instList := instances.DiscoverAll(cfg)
				ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
				defer cancel()
				for _, inst := range instList {
					if inst.Hub == nil {
						continue
					}
					expectedSandbox := ""
					if inst.Kind == instances.KindProfile {
						expectedSandbox = inst.SandboxAccount
					}
					snap := rpcCli.FetchInstanceForSandbox(ctx, inst.ID, inst.Hub, state, expectedSandbox)
					acc := inst.Account
					if acc == "" {
						acc = snap.Email
					}
					out = append(out, quotaEntry{
						Instance: inst.ID,
						Account:  acc,
						Plan:     snap.PlanName,
						Buckets:  snap.Buckets,
						Models:   snap.Models,
					})
				}
				_ = state.SaveIfDirty()
			}
			if asJSON {
				printJSON(out)
				return nil
			}
			if len(out) == 0 {
				fmt.Println("当前没有正在运行且暴露 daemon/hub 的 Antigravity 实例。")
				return nil
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "实例\t套餐\t配额项\t剩余\t重置倒计时\t预计耗尽")
			for _, e := range out {
				for _, b := range e.Buckets {
					if b.Disabled {
						fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
							e.Instance, e.Plan, b.DisplayName, "不适用", "-", "受上级窗口限制")
						continue
					}
					runway := formatQuotaRunwayCLI(b)
					resetTxt := cdp.FormatResetCountdown(b.ResetUnix)
					if resetTxt == "" {
						resetTxt = "-"
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%.1f%%\t%s\t%s\n",
						e.Instance, e.Plan, b.DisplayName, b.RemainingPct, resetTxt, runway)
				}
			}
			_ = tw.Flush()
			return nil
		},
	}
	cmd.Flags().BoolVar(&best, "best", false, "合规只读推荐当前健康且目标池余量最高的在线实例")
	cmd.Flags().StringVar(&pool, "pool", "auto", "推荐目标池: auto|gemini|claude")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出")
	return cmd
}
