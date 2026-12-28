package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

func cmdTokens() *cobra.Command {
	var preset, mode, instFilter, wsFilter, sourceFilter string
	var useCWD, byWorkspace, asCSV, asJSON bool
	cmd := &cobra.Command{
		Use:   "tokens",
		Short: "从本地 SQLite WAL 与 Gemini CLI 日志只读统计 Token 消耗、缓存节省与等值 API 账单",
		RunE: func(_ *cobra.Command, _ []string) error {
			srcTrim := strings.ToLower(strings.TrimSpace(sourceFilter))
			normSource := ""
			if srcTrim != "" && srcTrim != "all" {
				normSource = telemetry.NormalizeSource(srcTrim)
				if normSource == "" {
					return fmt.Errorf("无效的 --source 值 %q（可选: all|antigravity|gemini-cli）", sourceFilter)
				}
			}
			effWS, err := resolveCWDWorkspace(wsFilter, useCWD)
			if err != nil {
				return err
			}
			cfg := loadCfg()
			if mode == "" {
				mode = cfg.Pricing.Mode
			}
			rpcCli := rpc.NewClient()
			store := telemetry.NewStore(rpcCli.ModelLabel)
			instList := instances.DiscoverAll(cfg)
			subUSD := cfg.Pricing.UltraMonthlyUSD
			if subUSD <= 0 {
				byAcct := make(map[string]float64)
				st := config.LoadState("")
				for k, snap := range st.AllAccountSnapshots(time.Now()) {
					low := strings.ToLower(snap.PlanName + " " + snap.TierID)
					acctKey := strings.ToLower(strings.TrimSpace(snap.Email))
					if acctKey == "" {
						acctKey = strings.ToLower(strings.TrimSpace(k))
					}
					var usd float64
					if strings.Contains(low, "ultra") {
						usd = 200
					} else if strings.Contains(low, "pro") {
						usd = 20
					}
					if usd > byAcct[acctKey] {
						byAcct[acctKey] = usd
					}
				}
				for _, u := range byAcct {
					subUSD += u
				}
			}
			rep := store.QueryTelemetryBySource(instList, preset, mode, instFilter, effWS, normSource, subUSD)
			if asCSV {
				os.Stdout.Write(store.ExportCSV(rep))
				return nil
			}
			if asJSON {
				printJSON(rep)
				return nil
			}
			srcLabel := rep.Source
			if srcLabel == "" {
				srcLabel = "all"
			}
			wsHint := ""
			if effWS != "" && effWS != "all" {
				wsHint = " | 工作区: " + effWS
			}
			fmt.Printf("区间: %s | 数据源: %s%s | 计价口径: %s | 调用次数: %d | 扫描耗时: %.1fms\n",
				rep.PresetLabel, srcLabel, wsHint, cliPricingMode(rep.Mode), rep.Summary.Calls, rep.ScanMs)
			fmt.Printf("Token 总计: %d（输入: %d | 缓存读取: %d [命中率 %.1f%%] | 输出: %d）\n",
				rep.Summary.TotalTokens, rep.Summary.InputTokens, rep.Summary.CacheTokens,
				rep.Summary.CacheHitRate, rep.Summary.OutputTokens)
			roiText := fmt.Sprintf("本月累计: $%.2f", rep.MonthROI.AllMonthUSD)
			if rep.MonthROI.SubUSD > 0 {
				roiText = fmt.Sprintf("本月回本: $%.2f / $%.0f (%.1fx)",
					rep.MonthROI.AllMonthUSD, rep.MonthROI.SubUSD, rep.MonthROI.ROIMultiple)
			}
			fmt.Printf("等值账单: $%.2f USD (¥%.2f CNY) | 缓存节省: $%.2f | %s\n\n",
				rep.Summary.TotalUSD, rep.Summary.TotalUSD*cfg.Pricing.USDToCNY,
				rep.Summary.SavedByCacheUSD, roiText)

			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "模型\t调用次数\t输入\t缓存读取\t输出\t等值账单")
			for _, m := range rep.ByModel {
				fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\n",
					m.ModelName, m.Calls, m.Input, m.Cache, m.Output, cliMoney(m.TotalUSD, cfg.Pricing))
			}
			_ = tw.Flush()
			if byWorkspace {
				printWorkspaceTelemetryTable(rep, cfg.Pricing)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&preset, "preset", "today", "today|yesterday|last_5h|last_24h|since_monday|last_7d|last_30d|this_month|all")
	cmd.Flags().StringVar(&mode, "mode", "", "std|promo|nc_std|nc_promo")
	cmd.Flags().StringVar(&instFilter, "instance", "all", "all|main|ide|<profile>")
	cmd.Flags().StringVar(&wsFilter, "workspace", "all", "按项目工作区路径过滤（默认 all）")
	cmd.Flags().BoolVar(&useCWD, "cwd", false, "自动按当前工作目录过滤项目账单")
	cmd.Flags().BoolVar(&byWorkspace, "by-workspace", false, "附带输出分项目消耗与缓存效率排行")
	cmd.Flags().StringVar(&sourceFilter, "source", "all", "all|antigravity|gemini-cli")
	cmd.Flags().BoolVar(&asCSV, "csv", false, "输出 CSV")
	cmd.Flags().BoolVar(&asJSON, "json", false, "输出 JSON")
	return cmd
}

func cmdSearch() *cobra.Command {
	var instFilter string
	var wsFilter string
	var useCWD bool
	var limit int
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "跨全部实例只读全文检索 (FTS5) 历史会话与摘要（支持 --cwd 按当前目录过滤）",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			effWS, err := resolveCWDWorkspace(wsFilter, useCWD)
			if err != nil {
				return err
			}
			cfg := loadCfg()
			q := strings.Join(args, " ")
			store := telemetry.NewStore(nil)
			instList := instances.DiscoverAll(cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			hits := store.SearchConversationsFiltered(ctx, instList, q, instFilter, effWS, limit)
			if asJSON {
				printJSON(hits)
				return nil
			}
			if len(hits) == 0 {
				fmt.Println("未找到匹配的会话记录。")
				return nil
			}
			for _, h := range hits {
				fmt.Printf("[%s] %s (%s · %d 步 · %s · %s)\n", h.InstanceID, h.Title, h.Workspace, h.StepCount, h.ModifiedAt, h.CascadeID)
				if h.Snippet != "" {
					fmt.Printf("  %s\n", strings.ReplaceAll(h.Snippet, "\n", " "))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&instFilter, "instance", "all", "过滤实例")
	cmd.Flags().StringVar(&wsFilter, "workspace", "all", "按项目工作区过滤")
	cmd.Flags().BoolVar(&useCWD, "cwd", false, "自动按当前工作目录过滤")
	cmd.Flags().IntVar(&limit, "limit", 25, "最大结果数")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON 输出")
	return cmd
}

func cmdExport() *cobra.Command {
	var instFilter string
	var mode string
	var lang string
	var outPath string
	var redact bool
	var copyClip bool
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "export [cascade-id|latest]",
		Short: "只读导出本地会话为 Markdown（digest / full / handoff，支持 --redact 脱敏与 --copy 复制）",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg := loadCfg()
			instList := instances.DiscoverAll(cfg)
			rpcCli := rpc.NewClient()
			store := telemetry.NewStore(rpcCli.ModelLabel)

			cascadeID := ""
			if len(args) > 0 {
				cascadeID = strings.TrimSpace(args[0])
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if cascadeID == "" || strings.EqualFold(cascadeID, "latest") {
				hits := store.SearchConversations(ctx, instList, "", instFilter, 1)
				if len(hits) == 0 {
					return fmt.Errorf("未找到可导出的本地会话")
				}
				cascadeID = hits[0].CascadeID
				if instFilter == "" || instFilter == "all" {
					instFilter = hits[0].InstanceID
				}
			}

			effLang := lang
			if strings.TrimSpace(effLang) == "" {
				effLang = config.EffectiveLanguage(cfg.Language)
			}
			exp, err := store.ExportConversation(ctx, instList, instFilter, cascadeID, cfg.Pricing.Mode, telemetry.ExportOptions{
				Mode:   mode,
				Redact: redact,
				Lang:   effLang,
			})
			if err != nil {
				return err
			}
			if copyClip {
				if cerr := copyToClipboard(exp.Markdown); cerr != nil {
					return cerr
				}
			}
			if asJSON {
				printJSON(exp)
				return nil
			}
			if strings.TrimSpace(outPath) != "" {
				if err := os.WriteFile(outPath, []byte(exp.Markdown), 0o600); err != nil {
					return err
				}
				fmt.Printf("已导出 (%s, redact=%v) → %s\n", exp.Mode, exp.Redacted, outPath)
				return nil
			}
			if copyClip {
				fmt.Printf("已复制 (%s, redact=%v, %d 字节) 到系统剪贴板。\n", exp.Mode, exp.Redacted, len(exp.Markdown))
				return nil
			}
			fmt.Print(exp.Markdown)
			return nil
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "digest", "导出模式: digest|full|handoff")
	cmd.Flags().BoolVar(&redact, "redact", false, "脱敏本机路径、邮箱与常见密钥/Token")
	cmd.Flags().BoolVar(&copyClip, "copy", false, "直接复制到系统剪贴板")
	cmd.Flags().StringVar(&outPath, "out", "", "写入到指定 Markdown 文件（留空输出到 stdout）")
	cmd.Flags().StringVar(&instFilter, "instance", "all", "all|main|ide|<profile>")
	cmd.Flags().StringVar(&lang, "lang", "", "导出语言: en|zh（留空跟随配置/系统语言）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "输出 JSON 元信息与正文")
	return cmd
}
