package dock

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCollectPerfReportEmptyAndMissingFiles(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)

	rep := CollectPerfReport(missingDir, PerfOptions{Hours: 24, Now: now})
	if rep.Tasks.Total != 0 || rep.Lock.Total != 0 || rep.Helper.Total != 0 || rep.Guardian.Total != 0 || rep.MCP.TotalCalls != 0 {
		t.Fatalf("expected all zero counts on missing dir, got %+v", rep)
	}
	if rep.WindowLabel != "最近 24h" {
		t.Fatalf("unexpected window label: %q", rep.WindowLabel)
	}
	if len(rep.Recommendations) != 1 || rep.Recommendations[0].Priority != "info" {
		t.Fatalf("expected 1 info recommendation on empty dir, got %+v", rep.Recommendations)
	}

	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal empty report: %v", err)
	}
	if !json.Valid(raw) {
		t.Fatalf("invalid json output")
	}

	formatted := FormatPerfReport(rep)
	for _, want := range []string{"AgyMate Dock 性能诊断报告", "最近 24h", "暂无已完成任务记录", "Top-3 调优建议"} {
		if !strings.Contains(formatted, want) {
			t.Fatalf("formatted report missing %q:\n%s", want, formatted)
		}
	}
}

func TestCollectPerfReportAggregationDedupAndWindow(t *testing.T) {
	stateDir := t.TempDir()
	tasksDir := filepath.Join(stateDir, "tasks")
	if err := os.MkdirAll(tasksDir, 0o700); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	nowTS := float64(now.Unix())

	// 1. Write task_perf.jsonl:
	// - task-1 (recent, overlaps with tasks/task-1-100.json; perf log must win!)
	// - task-2 (recent, failed, continued)
	// - task-old (48h ago, excluded in 24h window, included in --hours 0)
	perfLines := []TaskPerfRecord{
		{
			TS:                 nowTS - 600,
			TaskID:             "task-1",
			Status:             "done",
			AppState:           "done",
			ExitCode:           0,
			DispatchMode:       "reuse",
			QueueWaitSec:       1.0,
			DispatchSec:        2.0,
			GenerateSec:        100.0,
			TotalSec:           103.0,
			BackupProbes:       2,
			BackupSkippedCount: 1,
			ActiveSkipCount:    3,
			CodebaseMapUsed:    true,
			BatchPrecheckUsed:  true,
		},
		{
			TS:              nowTS - 300,
			TaskID:          "task-2",
			Status:          "failed",
			AppState:        "needs_attention",
			ExitCode:        ExitNeedsAttention,
			DispatchMode:    "new_menu",
			QueueWaitSec:    5.0,
			DispatchSec:     12.0,
			GenerateSec:     200.0,
			TotalSec:        217.0,
			ContinueCount:   2,
			RedispatchCount: 1,
			BackupProbes:    3,
			ActiveSkipCount: 1,
		},
		{
			TS:           nowTS - 48*3600,
			TaskID:       "task-old",
			Status:       "done",
			AppState:     "done",
			DispatchMode: "reuse",
			QueueWaitSec: 0.5,
			DispatchSec:  1.5,
			GenerateSec:  50.0,
			TotalSec:     52.0,
		},
	}
	for _, r := range perfLines {
		if err := appendTaskPerfRecord(filepath.Join(stateDir, taskPerfFilename), r, TaskPerfMaxBytes); err != nil {
			t.Fatal(err)
		}
	}

	// 2. Write tasks/*.json:
	// - task-1 duplicate (stale values that MUST NOT overwrite task_perf.jsonl)
	// - task-3 historical task only in tasks/*.json (must appear immediately!)
	// - task-running non-terminal (must not pollute terminal counts)
	el1 := 999.0
	if err := WriteJSONAtomic(filepath.Join(tasksDir, "task-1-100.json"), TaskState{
		TaskID:           "task-1",
		Status:           "done",
		AppState:         "done",
		DispatchedAt:     nowTS - 1600,
		ElapsedSec:       &el1,
		QueueWaitSeconds: 99.0,
		DispatchSeconds:  99.0,
		GenerateSeconds:  999.0,
	}, 0o600); err != nil {
		t.Fatal(err)
	}

	el3 := 300.0
	rc0 := 0
	if err := WriteJSONAtomic(filepath.Join(tasksDir, "task-3-200.json"), TaskState{
		TaskID:             "task-3",
		Status:             "done",
		AppState:           "done",
		DispatchMode:       "reuse",
		DispatchedAt:       nowTS - 1200,
		ElapsedSec:         &el3,
		QueueSeconds:       7.0,
		QueueWaitSeconds:   3.0,
		DispatchSeconds:    4.0,
		GenerateSeconds:    300.0,
		BackupSkipped:      true,
		BackupSkippedCount: 1,
		ExitCode:           &rc0,
	}, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := WriteJSONAtomic(filepath.Join(tasksDir, "task-running-300.json"), TaskState{
		TaskID:    "task-running",
		PID:       os.Getpid(),
		Status:    "running",
		AppState:  "working",
		StartedTS: nowTS - 10,
	}, 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Write lock_hold.jsonl (3 recent + 1 old)
	writeJSONLLines(t, filepath.Join(stateDir, "lock_hold.jsonl"), []any{
		LockHoldEntry{TS: nowTS - 500, PID: 1, Action: "dismiss-backup", Priority: 1, WaitSec: 0.1, HoldSec: 2.0},
		LockHoldEntry{TS: nowTS - 400, PID: 2, Action: "dispatch", Priority: 0, WaitSec: 6.5, HoldSec: 4.0},
		LockHoldEntry{TS: nowTS - 300, PID: 3, Action: "conv-status", Priority: 1, WaitSec: 0.2, HoldSec: 0.5},
		LockHoldEntry{TS: nowTS - 48*3600, PID: 4, Action: "dispatch", Priority: 0, WaitSec: 20.0, HoldSec: 10.0},
	})

	// 4. Write helper_metrics.jsonl
	writeJSONLLines(t, filepath.Join(stateDir, "helper_metrics.jsonl"), []any{
		HelperMetric{TS: nowTS - 500, Subcmd: "conv-status", DurationSec: 1.0, OK: true},
		HelperMetric{TS: nowTS - 400, Subcmd: "conv-status", DurationSec: 3.0, OK: true},
		HelperMetric{TS: nowTS - 300, Subcmd: "dispatch", DurationSec: 4.5, OK: false, Timeout: true, Code: 13},
	})

	// 5. Write approvals.jsonl with a secret payload_preview to assert zero-secret leakage
	secretToken := "SECRET_TEST_TOKEN_DO_NOT_LEAK_98765"
	writeJSONLLines(t, filepath.Join(stateDir, "approvals.jsonl"), []any{
		map[string]any{
			"ts":              int64(nowTS - 500),
			"decision":        "approved",
			"card_kind":       "tool_run",
			"reason":          "policy:auto_session",
			"payload_preview": secretToken,
		},
		map[string]any{
			"ts":              int64(nowTS - 400),
			"decision":        "blocked",
			"card_kind":       "tool_run",
			"reason":          "matched_payload_redline:credential_or_ssh_access",
			"payload_preview": secretToken,
		},
		map[string]any{
			"ts":        int64(nowTS - 48*3600),
			"decision":  "approved",
			"card_kind": "tool_run",
			"reason":    "policy:auto_session",
		},
	})

	// 6. Write mcp_tool_metrics.jsonl (plus .1 rotated file)
	writeJSONLLines(t, filepath.Join(stateDir, mcpToolMetricsFilename+".1"), []any{
		MCPToolMetric{TS: nowTS - 700, Tool: "read_files", DurationMs: 25, OK: true, Items: 4, BytesOut: 4096},
	})
	writeJSONLLines(t, filepath.Join(stateDir, mcpToolMetricsFilename), []any{
		MCPToolMetric{TS: nowTS - 600, Tool: "host_exec", DurationMs: 120, OK: true, Items: 1, BytesOut: 512},
		MCPToolMetric{TS: nowTS - 500, Tool: "edit_file", DurationMs: 40, OK: false, ErrorKind: "ambiguous", Items: 1, BytesOut: 128},
		MCPToolMetric{TS: nowTS - 400, Tool: "rg_search", DurationMs: 60, OK: true, Items: 12, BytesOut: 2048},
	})

	// Query 24h window
	rep := CollectPerfReport(stateDir, PerfOptions{Hours: 24, Now: now})

	// Tasks: task-1 (from perf log), task-2 (from perf log), task-3 (from tasks/*.json) = 3 total
	if rep.Tasks.Total != 3 {
		t.Fatalf("expected 3 tasks in 24h window, got %d (%+v)", rep.Tasks.Total, rep.Tasks)
	}
	if rep.Tasks.FromPerfLog != 2 || rep.Tasks.FromTaskFiles != 1 {
		t.Fatalf("expected from_perf_log=2 from_task_files=1, got %d / %d", rep.Tasks.FromPerfLog, rep.Tasks.FromTaskFiles)
	}
	if rep.Tasks.Done != 2 || rep.Tasks.Failed != 1 || rep.Tasks.InFlight != 1 {
		t.Fatalf("unexpected status counts: done=%d failed=%d inflight=%d", rep.Tasks.Done, rep.Tasks.Failed, rep.Tasks.InFlight)
	}
	if rep.Tasks.SuccessRate != 66.67 {
		t.Fatalf("expected success_rate=66.67, got %.2f", rep.Tasks.SuccessRate)
	}
	if rep.Tasks.ContinuedTasks != 1 || rep.Tasks.ContinueTotal != 2 || rep.Tasks.ContinueRate != 33.33 {
		t.Fatalf("unexpected continue stats: %+v", rep.Tasks)
	}
	// Verify dedupe used task-1 from task_perf.jsonl (gen=100) rather than tasks/task-1-100.json (gen=999)
	if rep.Tasks.Generate.P50 != 200 || rep.Tasks.Generate.Max != 300 {
		t.Fatalf("dedupe failed; unexpected generate stats: %+v", rep.Tasks.Generate)
	}
	if rep.Tasks.QueueWait.P50 != 3 || rep.Tasks.QueueWait.Max != 5 {
		t.Fatalf("unexpected queue_wait stats: %+v", rep.Tasks.QueueWait)
	}

	// Optimization counters: active skips = 3+1=4, avg conv-status = (1+3)/2 = 2.0s => est saved = 8.0s
	if rep.Optimization.ActiveSkipTotal != 4 || rep.Optimization.ActiveSkipTasks != 2 || rep.Optimization.ActiveSkipEstSavedSec != 8.0 {
		t.Fatalf("unexpected active skip stats: %+v", rep.Optimization)
	}
	if rep.Optimization.BackupProbesTotal != 5 || rep.Optimization.BackupDismissedTotal != 2 {
		t.Fatalf("unexpected backup stats: %+v", rep.Optimization)
	}
	if rep.Optimization.CodebaseMapTasks != 1 || rep.Optimization.BatchPrecheckTasks != 1 {
		t.Fatalf("unexpected turbo feature counts: %+v", rep.Optimization)
	}

	// Lock stats: 3 entries in 24h, 1 wait > 5s (6.5s)
	if rep.Lock.Total != 3 || rep.Lock.WaitOver5sCount != 1 || rep.Lock.TopActions[0].Action != "dispatch" {
		t.Fatalf("unexpected lock stats: %+v", rep.Lock)
	}

	// Helper stats
	if rep.Helper.Total != 3 || rep.Helper.OKCount != 2 || rep.Helper.TimeoutCount != 1 {
		t.Fatalf("unexpected helper stats: %+v", rep.Helper)
	}

	// Guardian stats
	if rep.Guardian.Total != 2 || rep.Guardian.Approved != 1 || rep.Guardian.Blocked != 1 || rep.Guardian.BackupDismissals != 2 {
		t.Fatalf("unexpected guardian stats: %+v", rep.Guardian)
	}

	// MCP stats: 4 calls across .1 + current (read_files, host_exec, edit_file, rg_search)
	if rep.MCP.TotalCalls != 4 || rep.MCP.ErrorCount != 1 || rep.MCP.ErrorRate != 25.0 {
		t.Fatalf("unexpected mcp stats: %+v", rep.MCP)
	}
	if rep.MCP.CompositeSharePct != 75.0 || rep.MCP.HostExecSharePct != 25.0 {
		t.Fatalf("unexpected mcp mix: composite=%.2f host_exec=%.2f", rep.MCP.CompositeSharePct, rep.MCP.HostExecSharePct)
	}

	// Recommendations capped at 3
	if len(rep.Recommendations) == 0 || len(rep.Recommendations) > 3 {
		t.Fatalf("expected 1..3 recommendations, got %d", len(rep.Recommendations))
	}

	// Zero-secret check across both JSON and formatted text
	rawJSON, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	if strings.Contains(string(rawJSON), secretToken) {
		t.Fatalf("secret token leaked into PerfReport JSON!")
	}
	formatted := FormatPerfReport(rep)
	if strings.Contains(formatted, secretToken) {
		t.Fatalf("secret token leaked into formatted report!")
	}

	// Query --hours 0 (all history) must include task-old
	repAll := CollectPerfReport(stateDir, PerfOptions{Hours: 0, Now: now})
	if repAll.WindowLabel != "全部历史" {
		t.Fatalf("expected 全部历史, got %q", repAll.WindowLabel)
	}
	if repAll.Tasks.Total != 4 {
		t.Fatalf("expected 4 tasks in all-history window, got %d", repAll.Tasks.Total)
	}
	if repAll.Lock.Total != 4 {
		t.Fatalf("expected 4 lock entries in all-history window, got %d", repAll.Lock.Total)
	}
}

func TestPerfRecommendationsTriggers(t *testing.T) {
	t.Run("lock_dismiss_backup_and_mcp_host_exec_and_codebase_map", func(t *testing.T) {
		rep := PerfReport{
			WindowLabel: "最近 24h",
			Tasks: TaskPerfSummary{
				Total:              5,
				Done:               5,
				SuccessRate:        100,
				DispatchModeCounts: map[string]int{"reuse": 5},
				Generate:           LatencyStats{Count: 5, P50: 240, P90: 320, Avg: 250, Max: 350},
			},
			Optimization: OptimizationSummary{
				CodebaseMapTasks: 0,
				CodebaseMapRate:  0,
			},
			Lock: LockPerfSummary{
				Total:        20,
				TotalHoldSec: 40,
				TopActions: []LockActionStats{
					{Action: "dismiss-backup", Count: 10, TotalHoldSec: 20},
				},
			},
			MCP: MCPPerfSummary{
				TotalCalls:        20,
				OKCount:           20,
				HostExecSharePct:  90,
				CompositeSharePct: 10,
			},
		}
		recs := generatePerfRecommendations(rep)
		if len(recs) != 3 {
			t.Fatalf("expected 3 recommendations, got %d: %+v", len(recs), recs)
		}
		areas := map[string]bool{}
		for _, r := range recs {
			areas[r.Area] = true
		}
		for _, want := range []string{"lock", "mcp", "prompt"} {
			if !areas[want] {
				t.Fatalf("expected area %q in recommendations, got %+v", want, recs)
			}
		}
	})

	t.Run("healthy_pipeline_returns_info", func(t *testing.T) {
		rep := PerfReport{
			WindowLabel: "最近 24h",
			Tasks: TaskPerfSummary{
				Total:              6,
				Done:               6,
				SuccessRate:        100,
				DispatchModeCounts: map[string]int{"reuse": 5, "new_menu": 1},
				Dispatch:           LatencyStats{Count: 6, P50: 1.5, P90: 3.0},
				Generate:           LatencyStats{Count: 6, P50: 45, P90: 90},
			},
			Optimization: OptimizationSummary{CodebaseMapTasks: 5, CodebaseMapRate: 83.33},
			Lock:         LockPerfSummary{Total: 12, WaitSec: LatencyStats{P90: 0.2}},
			Helper:       HelperPerfSummary{Total: 10, OKCount: 10, OKRate: 100},
		}
		recs := generatePerfRecommendations(rep)
		if len(recs) != 1 || recs[0].Priority != "info" {
			t.Fatalf("expected 1 healthy info recommendation, got %+v", recs)
		}
	})

	t.Run("mcp_ambiguous_error_action", func(t *testing.T) {
		rep := PerfReport{
			WindowLabel: "最近 24h",
			MCP: MCPPerfSummary{
				TotalCalls:         10,
				OKCount:            6,
				ErrorCount:         4,
				ErrorRate:          40,
				ErrorKindBreakdown: map[string]int{"ambiguous": 3, "timeout": 1},
			},
		}
		recs := generatePerfRecommendations(rep)
		if len(recs) != 1 || recs[0].Area != "mcp" || !strings.Contains(recs[0].Action, "edit_file") {
			t.Fatalf("expected targeted edit_file MCP recommendation, got %+v", recs)
		}
	})
}

func TestTaskPerfRotationGuardAndReadBack(t *testing.T) {
	stateDir := t.TempDir()
	path := filepath.Join(stateDir, taskPerfFilename)
	now := time.Now()
	nowTS := float64(now.Unix())

	// Use small 150-byte rotation threshold to trigger rotation cleanly in unit test.
	rec1 := TaskPerfRecord{TS: nowTS - 20, TaskID: "rot-1", Status: "done", GenerateSec: 12.5, TotalSec: 14.0}
	rec2 := TaskPerfRecord{TS: nowTS - 10, TaskID: "rot-2", Status: "done", GenerateSec: 20.0, TotalSec: 22.0}
	rec3 := TaskPerfRecord{TS: nowTS - 5, TaskID: "rot-3", Status: "timeout", GenerateSec: 90.0, TotalSec: 92.0}

	if err := appendTaskPerfRecord(path, rec1, 150); err != nil {
		t.Fatal(err)
	}
	if err := appendTaskPerfRecord(path, rec2, 150); err != nil {
		t.Fatal(err)
	}
	if err := appendTaskPerfRecord(path, rec3, 150); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("expected rotated %s.1 to exist: %v", path, err)
	}

	// CollectPerfReport must seamlessly read both .1 and current file.
	rep := CollectPerfReport(stateDir, PerfOptions{Hours: 24, Now: now})
	if rep.Tasks.Total != 3 || rep.Tasks.Done != 2 || rep.Tasks.Timeout != 1 {
		t.Fatalf("expected all 3 records across rotation boundary, got %+v", rep.Tasks)
	}
}

func TestRunnerRecordsPerfCountersAndAppendsZeroSecretTaskPerf(t *testing.T) {
	stateDir := t.TempDir()
	projDir := t.TempDir()
	canonProj := CanonicalPath(projDir)

	// Create CODEBASE_MAP.md to exercise CodebaseMapUsed.
	if err := os.WriteFile(filepath.Join(canonProj, "CODEBASE_MAP.md"), []byte("# Map\n- main.go\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Speed up backup probe window and continue check window so BackupProbes and ActiveSkipCount trigger quickly.
	t.Setenv("GEMINI_APP_RUN_BACKUP_WINDOW_SEC", "0.6")
	t.Setenv("GEMINI_APP_RUN_CONTINUE_CHECK_SEC", "0.2")
	t.Setenv("GEMINI_APP_RUN_ACTIVE_SKIP_SEC", "5.0")

	// Seed 2 idle pool candidates so BatchPrecheckUsed is exercised via conv-status-batch.
	engSeed := NewEngine(EngineConfig{StateDir: stateDir, DisableAutoRestart: true})
	nowTS := float64(time.Now().Unix())
	if err := engSeed.SavePool(&PoolState{
		Conversations: map[string]*PoolEntry{
			"conv-a": {MountDir: canonProj, Status: "idle", LastUsedTS: nowTS - 10},
			"conv-b": {MountDir: canonProj, Status: "idle", LastUsedTS: nowTS - 20},
		},
	}); err != nil {
		t.Fatal(err)
	}

	helperBin := writeFakeHelper(t, `
cmd="$1"
case "$cmd" in
  resolve-mount)
    echo '{"ok":true,"code":0,"folder_mode":"exact","mount_dir":"`+canonProj+`"}'
    exit 0
    ;;
  conv-status-batch)
    echo '{"ok":true,"code":0,"conversations":{"conv-a":{"conv_found":true,"in_progress":false,"needs_attention":false},"conv-b":{"conv_found":true,"in_progress":false,"needs_attention":false}}}'
    exit 0
    ;;
  dispatch)
    latest=$(ls -1dt "`+canonProj+`/.gemini-task/"* 2>/dev/null | head -n 1)
    if [ -n "$latest" ]; then
      (
        sleep 0.12
        printf "progress 1\n" > "$latest/result.md"
        sleep 0.45
        printf "progress 2\nDONE\n" >> "$latest/result.md"
      ) </dev/null >/dev/null 2>&1 &
    fi
    echo '{"ok":true,"code":0,"conv_id":"conv-a","mount_dir":"`+canonProj+`","folder_mode":"exact","dispatch_mode":"reuse"}'
    exit 0
    ;;
  dismiss-backup-prompt)
    echo '{"ok":true,"code":0,"backup_skipped":true}'
    exit 0
    ;;
  conv-status)
    echo '{"ok":true,"code":0,"conv_id":"conv-a","conv_found":true,"in_progress":true,"needs_attention":false}'
    exit 0
    ;;
  *)
    echo '{"ok":true,"code":0}'
    exit 0
    ;;
esac
`)

	eng := NewEngine(EngineConfig{
		StateDir:           stateDir,
		HelperBin:          helperBin,
		DisableAutoRestart: true,
		LogFunc:            func(string, ...any) {},
	})

	secretBriefText := "TOP_SECRET_API_KEY_12345_DO_NOT_LOG"
	res := eng.Run(context.Background(), RunOptions{
		Dir:        canonProj,
		BriefText:  secretBriefText,
		TimeoutMin: 1,
		PollSec:    0.1,
	})
	if res.ExitCode != ExitOK {
		t.Fatalf("expected ExitOK, got %d (%s)", res.ExitCode, res.Error)
	}

	// Verify TaskState persisted counters on disk.
	var st TaskState
	if !ReadJSONFile(res.StateFile, &st) {
		t.Fatalf("failed to read state file %s", res.StateFile)
	}
	if !st.CodebaseMapUsed {
		t.Fatalf("expected CodebaseMapUsed=true")
	}
	if !st.BatchPrecheckUsed {
		t.Fatalf("expected BatchPrecheckUsed=true")
	}
	if st.BackupProbes < 1 {
		t.Fatalf("expected BackupProbes >= 1, got %d", st.BackupProbes)
	}
	if st.ActiveSkipCount < 1 {
		t.Fatalf("expected ActiveSkipCount >= 1, got %d", st.ActiveSkipCount)
	}

	// Verify task_perf.jsonl received 1 compact zero-secret record.
	perfPath := filepath.Join(stateDir, taskPerfFilename)
	rawBytes, err := os.ReadFile(perfPath)
	if err != nil {
		t.Fatalf("read task_perf.jsonl: %v", err)
	}
	if strings.Contains(string(rawBytes), secretBriefText) {
		t.Fatalf("brief secret leaked into task_perf.jsonl!")
	}
	lines := perfNonEmptyLines(string(rawBytes))
	if len(lines) != 1 {
		t.Fatalf("expected 1 line in task_perf.jsonl, got %d: %s", len(lines), string(rawBytes))
	}
	var rec TaskPerfRecord
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatalf("unmarshal task_perf.jsonl line: %v", err)
	}
	if rec.TaskID != res.TaskID || rec.Status != "done" || !rec.CodebaseMapUsed || !rec.BatchPrecheckUsed || rec.BackupProbes < 1 || rec.ActiveSkipCount < 1 {
		t.Fatalf("unexpected task_perf record: %+v", rec)
	}
}

func TestRunnerAppendsTaskPerfOnFailure(t *testing.T) {
	stateDir := t.TempDir()
	projDir := t.TempDir()
	canonProj := CanonicalPath(projDir)

	helperBin := writeFakeHelper(t, `
cmd="$1"
case "$cmd" in
  resolve-mount)
    echo '{"ok":true,"code":0,"folder_mode":"unconnected","connected_folders":[]}'
    exit 0
    ;;
  *)
    echo '{"ok":false,"code":13,"error":"boom"}'
    exit 13
    ;;
esac
`)

	eng := NewEngine(EngineConfig{
		StateDir:           stateDir,
		HelperBin:          helperBin,
		DisableAutoRestart: true,
		LogFunc:            func(string, ...any) {},
	})
	res := eng.Run(context.Background(), RunOptions{
		Dir:       canonProj,
		BriefText: "fail fast unconnected",
	})
	if res.ExitCode != ExitMountOrPoolFailed {
		t.Fatalf("expected ExitMountOrPoolFailed, got %d", res.ExitCode)
	}

	rawBytes, err := os.ReadFile(filepath.Join(stateDir, taskPerfFilename))
	if err != nil {
		t.Fatalf("expected task_perf.jsonl on failure: %v", err)
	}
	lines := perfNonEmptyLines(string(rawBytes))
	if len(lines) != 1 {
		t.Fatalf("expected 1 line in task_perf.jsonl, got %d", len(lines))
	}
	var rec TaskPerfRecord
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Status != "failed" || rec.ExitCode != ExitMountOrPoolFailed {
		t.Fatalf("unexpected failure perf record: %+v", rec)
	}
}

func writeJSONLLines(t *testing.T, path string, items []any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for _, it := range items {
		b, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(b)
		_ = w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
}

func perfNonEmptyLines(s string) []string {
	var out []string
	for _, ln := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			out = append(out, t)
		}
	}
	return out
}
