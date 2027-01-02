package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/dock"
)

func runDockFleetStatus(asJSON bool) error {
	mgr := newDockManager()
	snap := dock.NativeSnapshotToFleet(mgr.Snapshot(context.Background(), false), time.Now())
	if asJSON {
		printJSON(snap)
		return nil
	}
	fmt.Printf("Gemini Hub Dock · Fleet 状态（%s）\n", firstStr(snap.StateDir, "-"))
	fmt.Printf("活跃 %d · 24h 运行 %d · 成功率 %.1f%% · 平均耗时 %.1fs\n",
		snap.ActiveCount, snap.TotalRuns24h, snap.SuccessRate, snap.AvgLatencySec)
	if len(snap.ActiveTasks) == 0 {
		fmt.Println("当前没有活跃任务。")
	} else {
		fmt.Println("\n活跃任务：")
		for _, t := range snap.ActiveTasks {
			fmt.Printf("  [%s] %s %s\n", t.TaskID, t.Status, t.Dir)
		}
	}
	if len(snap.RecentTasks) > 0 {
		fmt.Println("\n最近任务：")
		for i, t := range snap.RecentTasks {
			if i >= 8 {
				break
			}
			fmt.Printf("  [%s] %s %s\n", t.TaskID, t.Status, t.Dir)
		}
	}
	if len(snap.ActiveBatches) > 0 {
		fmt.Println("\n活跃 batch：")
		for _, b := range snap.ActiveBatches {
			fmt.Printf("  %s · %d/%d 完成 · %d 失败\n", b.BatchID, b.Done, b.Total, b.Failed)
		}
	}
	return nil
}

func readBatchSpec(path string) ([]byte, string, error) {
	if strings.TrimSpace(path) == "-" {
		raw, err := io.ReadAll(os.Stdin)
		base, _ := os.Getwd()
		return raw, base, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	raw, err := os.ReadFile(abs)
	return raw, filepath.Dir(abs), err
}

func resolveBatchBriefPaths(spec *dock.BatchSpec, baseDir string) {
	for i := range spec.Tasks {
		brief := strings.TrimSpace(spec.Tasks[i].Brief)
		if brief != "" && !filepath.IsAbs(brief) {
			spec.Tasks[i].Brief = filepath.Join(baseDir, brief)
		}
	}
}

func printBatchStatus(status dock.BatchStatus) {
	fmt.Printf("batch %s · %s · 总计 %d / 完成 %d / 进行 %d / 失败 %d\n",
		status.BatchID, status.Status, status.Total, status.Done, status.Active, status.Failed)
	for _, t := range status.Tasks {
		errPart := ""
		if t.Error != "" {
			errPart = " 原因=" + t.Error
		}
		fmt.Printf("  - [%s] %s %s%s\n", firstStr(t.TaskID, "(pending)"), t.Status, t.Dir, errPart)
	}
}

func cmdDockBatch() *cobra.Command {
	var (
		specPath      string
		maxConcurrent int
		watch         bool
		local         bool
		asJSON        bool
		timeout       time.Duration
	)
	cmd := &cobra.Command{
		Use:   "batch",
		Short: "按 JSON 规格在本进程原生并发派发一批任务",
		RunE: func(_ *cobra.Command, _ []string) error {
			raw, baseDir, err := readBatchSpec(specPath)
			if err != nil {
				return fmt.Errorf("读取 batch 规格失败：%w", err)
			}
			spec, err := dock.ParseBatchSpec(raw)
			if err != nil {
				return err
			}
			if maxConcurrent > 0 {
				spec.MaxConcurrent = maxConcurrent
			}
			resolveBatchBriefPaths(&spec, baseDir)

			mgr := newDockManager()
			manifest, err := mgr.StartBatch(context.Background(), spec)
			if err != nil {
				return err
			}
			if !asJSON {
				fmt.Printf("batch %s 已启动（%d 任务，并发上限 %d）\n", manifest.BatchID, len(manifest.Tasks), manifest.MaxConcurrent)
			}
			if watch {
				status, werr := mgr.WatchBatch(context.Background(), manifest.BatchID, timeout)
				if werr != nil {
					return werr
				}
				if asJSON {
					printJSON(status)
				} else {
					printBatchStatus(status)
				}
			} else if asJSON {
				printJSON(manifest)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&specPath, "spec", "", "batch JSON 规格文件路径或 '-'（标准输入）")
	cmd.Flags().IntVar(&maxConcurrent, "max-concurrent", 0, "最大并发任务数（默认 4，上限 15）")
	cmd.Flags().BoolVar(&watch, "watch", false, "启动后阻塞等待整批任务结束")
	cmd.Flags().BoolVar(&local, "local", true, "保留兼容标志（当前默认直接在本进程原生调度）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "watch 超时时间")
	return cmd
}

func cmdDockWatch() *cobra.Command {
	var (
		batchID  string
		tasksArg string
		asJSON   bool
		timeout  time.Duration
	)
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "等待一个 batch 或一组任务达到终态",
		RunE: func(_ *cobra.Command, _ []string) error {
			mgr := newDockManager()
			if strings.TrimSpace(batchID) != "" {
				status, err := mgr.WatchBatch(context.Background(), strings.TrimSpace(batchID), timeout)
				if err != nil {
					return err
				}
				if asJSON {
					printJSON(status)
				} else {
					printBatchStatus(status)
				}
				return nil
			}
			ids := splitTaskIDs(tasksArg)
			if len(ids) == 0 {
				return fmt.Errorf("watch 需要 --batch 或 --tasks")
			}
			status, err := watchTasks(mgr, ids, timeout)
			if err != nil {
				return err
			}
			if asJSON {
				printJSON(status)
			} else {
				for _, t := range status.Tasks {
					fmt.Printf("[%s] %s %s\n", t.TaskID, t.Status, t.Dir)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&batchID, "batch", "", "batch ID")
	cmd.Flags().StringVar(&tasksArg, "tasks", "", "任务 ID 列表（逗号或空格分隔）")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "等待超时时间")
	return cmd
}

func splitTaskIDs(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if v := strings.TrimSpace(f); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func watchTasks(mgr *dock.Manager, ids []string, timeout time.Duration) (dock.BatchStatus, error) {
	deadline := time.Now().Add(timeout)
	status := dock.BatchStatus{Tasks: make([]dock.BatchTaskStatus, 0, len(ids)), Total: len(ids)}
	for {
		status.Tasks = status.Tasks[:0]
		status.Done, status.Failed, status.Active = 0, 0, 0
		for _, id := range ids {
			item := dock.BatchTaskStatus{TaskID: id, Status: "pending"}
			if st, ok := mgr.FindTask(id); ok {
				item.Status = st.Status
				item.AppState = st.AppState
				item.Dir = st.Dir
				item.ConvID = st.ConvID
				item.Error = st.Error
				item.PID = st.PID
			}
			switch item.Status {
			case "done":
				status.Done++
			case "failed", "timeout", "cancelled", "canceled", "exited":
				status.Failed++
			default:
				status.Active++
			}
			status.Tasks = append(status.Tasks, item)
		}
		if status.Active == 0 {
			if status.Failed == 0 {
				status.Status = "done"
			} else if status.Done > 0 {
				status.Status = "partial"
			} else {
				status.Status = "failed"
			}
			return status, nil
		}
		if time.Now().After(deadline) {
			return status, fmt.Errorf("等待任务终态超时（%s）", timeout)
		}
		time.Sleep(time.Second)
	}
}

func cmdDockCancel() *cobra.Command {
	var (
		batchID string
		taskID  string
		asJSON  bool
	)
	cmd := &cobra.Command{
		Use:   "cancel",
		Short: "取消一个原生 batch 或任务",
		RunE: func(_ *cobra.Command, _ []string) error {
			mgr := newDockManager()
			switch {
			case strings.TrimSpace(batchID) != "":
				bid := strings.TrimSpace(batchID)
				if err := dock.ValidateBatchID(bid); err != nil {
					return err
				}
				status, err := mgr.CancelBatch(context.Background(), bid)
				if err != nil {
					return err
				}
				if asJSON {
					printJSON(status)
				} else {
					fmt.Printf("batch %s 已取消\n", bid)
				}
				return nil
			case strings.TrimSpace(taskID) != "":
				tid := strings.TrimSpace(taskID)
				if err := dock.ValidateTaskID(tid); err != nil {
					return err
				}
				stopped, err := mgr.StopTask(context.Background(), tid, "")
				if err != nil {
					return err
				}
				if asJSON {
					printJSON(map[string]any{"ok": stopped, "taskId": tid})
				} else {
					fmt.Printf("任务 %s 停止结果：%v\n", tid, stopped)
				}
				return nil
			default:
				return fmt.Errorf("cancel 需要 --batch 或 --task")
			}
		},
	}
	cmd.Flags().StringVar(&batchID, "batch", "", "batch ID")
	cmd.Flags().StringVar(&taskID, "task", "", "任务 ID")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}

func cmdDockBatches() *cobra.Command {
	var (
		limit  int
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "batches",
		Short: "列出最近的原生 batch",
		RunE: func(_ *cobra.Command, _ []string) error {
			mgr := newDockManager()
			batches := mgr.ListBatches(limit)
			if asJSON {
				printJSON(map[string]any{"batches": batches})
				return nil
			}
			for _, b := range batches {
				fmt.Printf("- %s · %s · %d/%d 完成 · %d 失败\n", b.BatchID, b.Status, b.Done, b.Total, b.Failed)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "返回条数上限")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 输出")
	return cmd
}
