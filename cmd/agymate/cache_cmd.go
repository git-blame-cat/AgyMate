package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/hubclient"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

func scanCacheWithHubFallback(cfg config.Config, keep int) telemetry.CacheSummary {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var sum telemetry.CacheSummary
	if err := hubclient.New(cfg.ListenAddr).GetJSON(ctx, fmt.Sprintf("/api/cache?keep=%d", keep), &sum); err == nil {
		return sum
	}
	return telemetry.NewStore(nil).ScanCache(instances.DiscoverAll(cfg), keep, nil)
}

// collectActiveCascadeIDs probes live RPC instances when the Hub is offline so
// cache cleanup never removes an active conversation directory.
func collectActiveCascadeIDs(instList []instances.Instance) map[string]bool {
	activeIDs := make(map[string]bool)
	rpcCli := rpc.NewClient()
	rctx, rcancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer rcancel()
	for _, inst := range instList {
		if inst.Hub == nil {
			continue
		}
		snap := rpcCli.FetchInstance(rctx, inst.ID, inst.Hub, nil)
		for _, tr := range snap.Trajectories {
			if tr.Running {
				activeIDs[tr.CascadeID] = true
			}
		}
		if snap.Context != nil && snap.Context.CascadeID != "" {
			activeIDs[snap.Context.CascadeID] = true
		}
	}
	return activeIDs
}

func cmdCache() *cobra.Command {
	root := &cobra.Command{
		Use:   "cache",
		Short: "安全扫描并清理超龄 Brain 与 Conversations UUID 缓存",
	}

	var keep int
	var asJSON bool
	scanCmd := &cobra.Command{
		Use:   "scan",
		Short: "只读统计可回收的旧对话目录",
		Run: func(_ *cobra.Command, _ []string) {
			cfg := loadCfg()
			sum := scanCacheWithHubFallback(cfg, keep)
			if asJSON {
				printJSON(sum)
				return
			}
			fmt.Printf("总占用: %.1f MB | 安全可回收 (保留最近 %d 条): %.1f MB | 总条目: %d\n",
				float64(sum.TotalBytes)/(1024*1024), sum.KeepCount,
				float64(sum.Reclaimable)/(1024*1024), len(sum.Items))
		},
	}
	scanCmd.Flags().IntVar(&keep, "keep", 20, "每个实例保留最近多少条会话")
	scanCmd.Flags().BoolVar(&asJSON, "json", false, "JSON 输出")

	var cleanKeep int
	var cleanInst string
	var cleanDryRun, cleanYes, cleanJSON bool
	cleanCmd := &cobra.Command{
		Use:   "clean",
		Short: "清理非活跃且超出保留数的 UUID 会话目录（默认保护活跃会话，需 --yes 或 --dry-run）",
		RunE: func(_ *cobra.Command, _ []string) error {
			if cleanKeep < 1 {
				return fmt.Errorf("--keep 必须为 >= 1 的整数")
			}
			cfg := loadCfg()
			if cleanDryRun {
				sum := scanCacheWithHubFallback(cfg, cleanKeep)
				if cleanJSON {
					printJSON(sum)
					return nil
				}
				fmt.Printf("[预览] 总占用: %.1f MB | 可回收 (保留最近 %d 条): %.1f MB | 确认清理请加 --yes\n",
					float64(sum.TotalBytes)/(1024*1024), sum.KeepCount, float64(sum.Reclaimable)/(1024*1024))
				return nil
			}
			if !cleanYes {
				return fmt.Errorf("此操作将永久删除旧对话记录（影响对应历史遥测），请先用 --dry-run 预览，确认后附加 --yes 执行")
			}

			var res telemetry.CleanResult
			usedHub := false
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			var out struct {
				Cleaned telemetry.CleanResult `json:"cleaned"`
				Error   string                `json:"error"`
			}
			err := hubclient.New(cfg.ListenAddr).PostJSON(ctx, "/api/cache/clean", map[string]any{
				"keepCount": cleanKeep,
				"instance":  cleanInst,
			}, &out)
			cancel()
			if err == nil {
				res = out.Cleaned
				usedHub = true
			} else if se, ok := hubclient.IsStatusError(err); ok {
				errMsg := se.Body
				if jerr := json.Unmarshal([]byte(se.Body), &out); jerr == nil && out.Error != "" {
					errMsg = out.Error
				}
				return fmt.Errorf("Hub 清理失败 (HTTP %d): %s", se.StatusCode, errMsg)
			}

			if !usedHub {
				instList := instances.DiscoverAll(cfg)
				activeIDs := collectActiveCascadeIDs(instList)
				res = telemetry.NewStore(nil).CleanCache(instList, cleanKeep, cleanInst, activeIDs)
			}
			if cleanJSON {
				printJSON(res)
				return nil
			}
			fmt.Printf("已清理 %d 个过期会话，释放 %.2f MB\n", res.DeletedCount, float64(res.FreedBytes)/(1024*1024))
			return nil
		},
	}
	cleanCmd.Flags().IntVar(&cleanKeep, "keep", 20, "每个实例保留最近多少条会话")
	cleanCmd.Flags().StringVar(&cleanInst, "instance", "all", "目标实例过滤")
	cleanCmd.Flags().BoolVar(&cleanDryRun, "dry-run", false, "仅预览可回收体积，不执行删除")
	cleanCmd.Flags().BoolVar(&cleanYes, "yes", false, "确认永久删除超出保留数的历史会话")
	cleanCmd.Flags().BoolVar(&cleanJSON, "json", false, "JSON 输出")

	root.AddCommand(scanCmd, cleanCmd)
	return root
}
