package dock

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	taskPerfFilename        = "task_perf.jsonl"
	mcpToolMetricsFilename  = "mcp_tool_metrics.jsonl"
	TaskPerfMaxBytes        = 10 << 20 // 10 MiB rotation guard
	defaultActiveSkipEstSec = 1.5
	lockSlowWaitThreshold   = 5.0
)

var taskPerfLogMu sync.Mutex

// TaskPerfRecord is a compact, zero-secret per-task performance record appended to
// <stateDir>/task_perf.jsonl on task completion, failure, timeout, or cancellation.
type TaskPerfRecord struct {
	TS                 float64 `json:"ts"`
	TaskID             string  `json:"task_id"`
	Status             string  `json:"status"`
	AppState           string  `json:"app_state,omitempty"`
	ExitCode           int     `json:"exit_code"`
	DispatchMode       string  `json:"dispatch_mode,omitempty"`
	FolderMode         string  `json:"folder_mode,omitempty"`
	Model              string  `json:"model,omitempty"`
	Profile            string  `json:"profile,omitempty"`
	Mode               string  `json:"mode,omitempty"`
	QueueWaitSec       float64 `json:"queue_wait_sec"`
	DispatchSec        float64 `json:"dispatch_sec"`
	GenerateSec        float64 `json:"generate_sec"`
	TotalSec           float64 `json:"total_sec"`
	ForegroundSec      float64 `json:"foreground_sec,omitempty"`
	ContinueCount      int     `json:"continue_count,omitempty"`
	RedispatchCount    int     `json:"redispatch_count,omitempty"`
	Extended           int     `json:"extended,omitempty"`
	QualityFollowups   int     `json:"quality_followups,omitempty"`
	BackupProbes       int     `json:"backup_probes,omitempty"`
	BackupSkippedCount int     `json:"backup_skipped_count,omitempty"`
	ActiveSkipCount    int     `json:"active_skip_count,omitempty"`
	CodebaseMapUsed    bool    `json:"codebase_map_used,omitempty"`
	BatchPrecheckUsed  bool    `json:"batch_precheck_used,omitempty"`
}

// MCPToolMetric mirrors structured zero-secret tool-call records emitted by gemini-shell-mcp.
type MCPToolMetric struct {
	TS         float64 `json:"ts"`
	Tool       string  `json:"tool"`
	DurationMs int64   `json:"duration_ms"`
	OK         bool    `json:"ok"`
	ErrorKind  string  `json:"error_kind"`
	Items      int     `json:"items"`
	BytesOut   int64   `json:"bytes_out"`
}

// PerfOptions controls the aggregation time window for CollectPerfReport.
type PerfOptions struct {
	Hours float64   // Lookback window in hours; <= 0 means all history.
	Now   time.Time // Optional reference time (defaults to time.Now()).
}

// LatencyStats summarizes distribution metrics for a set of samples.
type LatencyStats struct {
	Count int     `json:"count"`
	P50   float64 `json:"p50"`
	P90   float64 `json:"p90"`
	Avg   float64 `json:"avg"`
	Max   float64 `json:"max"`
}

// TaskPerfSummary aggregates task execution outcomes and stage durations.
type TaskPerfSummary struct {
	Total                int            `json:"total"`
	Done                 int            `json:"done"`
	Failed               int            `json:"failed"`
	Timeout              int            `json:"timeout"`
	Cancelled            int            `json:"cancelled"`
	InFlight             int            `json:"in_flight"`
	FromPerfLog          int            `json:"from_perf_log"`
	FromTaskFiles        int            `json:"from_task_files"`
	SuccessRate          float64        `json:"success_rate"`
	ContinuedTasks       int            `json:"continued_tasks"`
	ContinueTotal        int            `json:"continue_total"`
	ContinueRate         float64        `json:"continue_rate"`
	RedispatchedTasks    int            `json:"redispatched_tasks"`
	QualityFollowupTasks int            `json:"quality_followup_tasks"`
	NeedsAttentionFailed int            `json:"needs_attention_failed"`
	DispatchModeCounts   map[string]int `json:"dispatch_mode_counts"`
	QueueWait            LatencyStats   `json:"queue_wait_sec"`
	Dispatch             LatencyStats   `json:"dispatch_sec"`
	Generate             LatencyStats   `json:"generate_sec"`
	TotalDur             LatencyStats   `json:"total_sec"`
	Foreground           LatencyStats   `json:"foreground_sec"`
}

// LockActionStats summarizes lock contention for one lock action name.
type LockActionStats struct {
	Action          string  `json:"action"`
	Count           int     `json:"count"`
	TotalHoldSec    float64 `json:"total_hold_sec"`
	AvgHoldSec      float64 `json:"avg_hold_sec"`
	MaxHoldSec      float64 `json:"max_hold_sec"`
	AvgWaitSec      float64 `json:"avg_wait_sec"`
	MaxWaitSec      float64 `json:"max_wait_sec"`
	WaitOver5sCount int     `json:"wait_over_5s_count"`
}

// LockPerfSummary aggregates dispatch.lock wait/hold telemetry.
type LockPerfSummary struct {
	Total           int               `json:"total"`
	TotalHoldSec    float64           `json:"total_hold_sec"`
	TotalWaitSec    float64           `json:"total_wait_sec"`
	WaitOver5sCount int               `json:"wait_over_5s_count"`
	WaitOver5sRate  float64           `json:"wait_over_5s_rate"`
	WaitSec         LatencyStats      `json:"wait_sec"`
	HoldSec         LatencyStats      `json:"hold_sec"`
	TopActions      []LockActionStats `json:"top_actions"`
}

// HelperSubcmdStats summarizes latency and failure rate for one ax_helper subcommand.
type HelperSubcmdStats struct {
	Subcmd       string       `json:"subcmd"`
	Count        int          `json:"count"`
	OKCount      int          `json:"ok_count"`
	TimeoutCount int          `json:"timeout_count"`
	OKRate       float64      `json:"ok_rate"`
	DurationSec  LatencyStats `json:"duration_sec"`
}

// HelperPerfSummary aggregates helper_metrics.jsonl telemetry.
type HelperPerfSummary struct {
	Total        int                 `json:"total"`
	OKCount      int                 `json:"ok_count"`
	TimeoutCount int                 `json:"timeout_count"`
	OKRate       float64             `json:"ok_rate"`
	BySubcmd     []HelperSubcmdStats `json:"by_subcmd"`
}

// OptimizationSummary aggregates turbo-path savings counters across tasks.
type OptimizationSummary struct {
	ActiveSkipTotal       int     `json:"active_skip_total"`
	ActiveSkipTasks       int     `json:"active_skip_tasks"`
	ActiveSkipEstSavedSec float64 `json:"active_skip_est_saved_sec"`
	BackupProbesTotal     int     `json:"backup_probes_total"`
	BackupDismissedTotal  int     `json:"backup_dismissed_total"`
	CodebaseMapTasks      int     `json:"codebase_map_tasks"`
	CodebaseMapRate       float64 `json:"codebase_map_rate"`
	BatchPrecheckTasks    int     `json:"batch_precheck_tasks"`
	BatchPrecheckRate     float64 `json:"batch_precheck_rate"`
}

// GuardianPerfSummary aggregates approvals.jsonl decisions without storing payload secrets.
type GuardianPerfSummary struct {
	Total            int            `json:"total"`
	Approved         int            `json:"approved"`
	Blocked          int            `json:"blocked"`
	Other            int            `json:"other"`
	ApprovalRate     float64        `json:"approval_rate"`
	ByKind           map[string]int `json:"by_kind"`
	TopBlockReasons  []ReasonCount  `json:"top_block_reasons"`
	BackupDismissals int            `json:"backup_dismissals"`
}

// ReasonCount is a sorted frequency pair for block/error reasons.
type ReasonCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// MCPToolStats summarizes calls and latency for one gemini-shell-mcp tool.
type MCPToolStats struct {
	Tool          string       `json:"tool"`
	Calls         int          `json:"calls"`
	SharePct      float64      `json:"share_pct"`
	OKCount       int          `json:"ok_count"`
	ErrorCount    int          `json:"error_count"`
	ErrorRate     float64      `json:"error_rate"`
	DurationMs    LatencyStats `json:"duration_ms"`
	TotalItems    int          `json:"total_items"`
	TotalBytesOut int64        `json:"total_bytes_out"`
	TopErrorKind  string       `json:"top_error_kind,omitempty"`
}

// MCPPerfSummary aggregates mcp_tool_metrics.jsonl telemetry.
type MCPPerfSummary struct {
	TotalCalls         int            `json:"total_calls"`
	OKCount            int            `json:"ok_count"`
	ErrorCount         int            `json:"error_count"`
	ErrorRate          float64        `json:"error_rate"`
	CompositeSharePct  float64        `json:"composite_share_pct"`
	HostExecSharePct   float64        `json:"host_exec_share_pct"`
	TotalBytesOut      int64          `json:"total_bytes_out"`
	Tools              []MCPToolStats `json:"tools"`
	ErrorKindBreakdown map[string]int `json:"error_kind_breakdown"`
}

// PerfRecommendation is a concrete data-driven tuning suggestion.
type PerfRecommendation struct {
	Priority string `json:"priority"` // high | medium | low | info
	Area     string `json:"area"`     // lock | dispatch | task | helper | guardian | mcp | prompt
	Title    string `json:"title"`
	Evidence string `json:"evidence"`
	Action   string `json:"action"`
}

// PerfReport is the complete structured diagnostics report returned by `agymate dock perf`.
type PerfReport struct {
	StateDir        string               `json:"state_dir"`
	GeneratedAt     string               `json:"generated_at"`
	WindowHours     float64              `json:"window_hours"`
	WindowLabel     string               `json:"window_label"`
	Tasks           TaskPerfSummary      `json:"tasks"`
	Lock            LockPerfSummary      `json:"lock"`
	Helper          HelperPerfSummary    `json:"helper"`
	Optimization    OptimizationSummary  `json:"optimization"`
	Guardian        GuardianPerfSummary  `json:"guardian"`
	MCP             MCPPerfSummary       `json:"mcp"`
	Recommendations []PerfRecommendation `json:"recommendations"`
}

func (e *Engine) taskPerfFilePath() string {
	return filepath.Join(e.stateDir, taskPerfFilename)
}

// TaskPerfRecordFromState converts a terminal TaskState into a zero-secret TaskPerfRecord.
func TaskPerfRecordFromState(st *TaskState, now time.Time) TaskPerfRecord {
	if now.IsZero() {
		now = time.Now()
	}
	if st == nil {
		return TaskPerfRecord{TS: round4(float64(now.UnixNano()) / 1e9)}
	}
	ts := taskStateCompletionTS(st)
	if ts <= 0 {
		ts = float64(now.UnixNano()) / 1e9
	}

	queueWait := math.Max(0, st.QueueWaitSeconds)
	dispatchSec := math.Max(0, st.DispatchSeconds)
	if queueWait == 0 && dispatchSec == 0 && st.QueueSeconds > 0 {
		queueWait = st.QueueSeconds
	}
	genSec := math.Max(0, st.GenerateSeconds)
	if genSec == 0 && st.DispatchedAt > 0 && st.ElapsedSec != nil && *st.ElapsedSec > 0 {
		genSec = *st.ElapsedSec
	}
	totalSec := 0.0
	if st.QueueSeconds > 0 || genSec > 0 {
		qPart := st.QueueSeconds
		if qPart == 0 {
			qPart = queueWait + dispatchSec
		}
		totalSec = qPart + genSec
	} else if st.ElapsedSec != nil && *st.ElapsedSec > 0 {
		totalSec = *st.ElapsedSec
	}

	exitCode := 0
	if st.ExitCode != nil {
		exitCode = *st.ExitCode
	}
	backupSkipped := st.BackupSkippedCount
	if backupSkipped == 0 && st.BackupSkipped {
		backupSkipped = 1
	}

	return TaskPerfRecord{
		TS:                 round4(ts),
		TaskID:             strings.TrimSpace(st.TaskID),
		Status:             strings.ToLower(strings.TrimSpace(st.Status)),
		AppState:           strings.ToLower(strings.TrimSpace(st.AppState)),
		ExitCode:           exitCode,
		DispatchMode:       strings.TrimSpace(st.DispatchMode),
		FolderMode:         strings.TrimSpace(st.FolderMode),
		Model:              firstNonEmptyStr(st.ActualModel, st.Model, st.ModelTier),
		Profile:            strings.TrimSpace(st.Profile),
		Mode:               firstNonEmptyStr(st.Mode, "task"),
		QueueWaitSec:       round2(queueWait),
		DispatchSec:        round2(dispatchSec),
		GenerateSec:        round2(genSec),
		TotalSec:           round2(totalSec),
		ForegroundSec:      round2(math.Max(0, st.ForegroundSec)),
		ContinueCount:      st.ContinueCount,
		RedispatchCount:    st.RedispatchCount,
		Extended:           st.Extended,
		QualityFollowups:   st.QualityFollowups,
		BackupProbes:       st.BackupProbes,
		BackupSkippedCount: backupSkipped,
		ActiveSkipCount:    st.ActiveSkipCount,
		CodebaseMapUsed:    st.CodebaseMapUsed,
		BatchPrecheckUsed:  st.BatchPrecheckUsed,
	}
}

// RecordTaskPerf appends one compact zero-secret JSONL record to <stateDir>/task_perf.jsonl
// with a 10 MiB rotation guard. Errors are ignored so telemetry never disrupts task execution.
func (e *Engine) RecordTaskPerf(st *TaskState) {
	if st == nil || strings.TrimSpace(st.TaskID) == "" {
		return
	}
	rec := TaskPerfRecordFromState(st, time.Now())
	_ = appendTaskPerfRecord(e.taskPerfFilePath(), rec, TaskPerfMaxBytes)
}

func appendTaskPerfRecord(path string, rec TaskPerfRecord, maxBytes int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	taskPerfLogMu.Lock()
	defer taskPerfLogMu.Unlock()

	if maxBytes > 0 {
		if st, serr := os.Stat(path); serr == nil && st.Size() >= maxBytes {
			_ = os.Rename(path, path+".1")
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(raw, '\n'))
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// PerfReport collects performance telemetry from this Engine's state directory.
func (e *Engine) PerfReport(opts PerfOptions) PerfReport {
	return CollectPerfReport(e.stateDir, opts)
}

// CollectPerfReport aggregates all dock performance logs and historical task states
// under stateDir for the requested lookback window.
func CollectPerfReport(stateDir string, opts PerfOptions) PerfReport {
	stateDir = DefaultStateDir(stateDir)
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	hours := opts.Hours
	cutoff := 0.0
	windowLabel := "全部历史"
	if hours > 0 {
		cutoff = float64(now.Add(-time.Duration(hours*float64(time.Hour))).UnixNano()) / 1e9
		if math.Abs(hours-math.Round(hours)) < 1e-6 {
			windowLabel = fmt.Sprintf("最近 %dh", int(math.Round(hours)))
		} else {
			windowLabel = fmt.Sprintf("最近 %.1fh", hours)
		}
	}

	rep := PerfReport{
		StateDir:    stateDir,
		GeneratedAt: now.Format(time.RFC3339),
		WindowHours: hours,
		WindowLabel: windowLabel,
	}

	taskRecords, inFlight, fromPerfLog, fromTaskFiles := loadDedupedTaskPerfRecords(stateDir, cutoff, now)
	rep.Lock = aggregateLockHold(stateDir, cutoff)
	rep.Helper = aggregateHelperMetrics(stateDir, cutoff)
	rep.Tasks, rep.Optimization = aggregateTaskPerf(taskRecords, inFlight, fromPerfLog, fromTaskFiles, rep.Helper)
	rep.Guardian = aggregateGuardianApprovals(stateDir, cutoff, rep.Optimization.BackupDismissedTotal)
	rep.MCP = aggregateMCPMetrics(stateDir, cutoff)
	rep.Recommendations = generatePerfRecommendations(rep)
	return rep
}

func loadDedupedTaskPerfRecords(stateDir string, cutoff float64, now time.Time) ([]TaskPerfRecord, int, int, int) {
	byID := map[string]TaskPerfRecord{}
	fromPerf := map[string]bool{}

	// 1. Load persistent task_perf.jsonl (including rotated .1 if present).
	perfPath := filepath.Join(stateDir, taskPerfFilename)
	for _, p := range []string{perfPath + ".1", perfPath} {
		scanJSONLFile(p, func(line []byte) {
			var rec TaskPerfRecord
			if json.Unmarshal(line, &rec) != nil {
				return
			}
			id := strings.TrimSpace(rec.TaskID)
			if id == "" {
				return
			}
			if prev, exists := byID[id]; !exists || rec.TS >= prev.TS {
				byID[id] = rec
				fromPerf[id] = true
			}
		})
	}

	// 2. Backfill historical terminal tasks from tasks/*.json without duplicating task_id.
	inFlight := 0
	tasksDir := filepath.Join(stateDir, "tasks")
	if entries, err := os.ReadDir(tasksDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			var st TaskState
			if !ReadJSONFile(filepath.Join(tasksDir, ent.Name()), &st) {
				continue
			}
			id := strings.TrimSpace(st.TaskID)
			if id == "" {
				continue
			}
			if !isTerminalTaskStatus(st.Status) {
				if PIDAlive(st.PID) {
					inFlight++
				}
				continue
			}
			if fromPerf[id] {
				continue
			}
			rec := TaskPerfRecordFromState(&st, now)
			if prev, exists := byID[id]; !exists || rec.TS >= prev.TS {
				byID[id] = rec
			}
		}
	}

	out := make([]TaskPerfRecord, 0, len(byID))
	perfCount := 0
	fileCount := 0
	for id, rec := range byID {
		if cutoff > 0 && rec.TS > 0 && rec.TS < cutoff {
			continue
		}
		out = append(out, rec)
		if fromPerf[id] {
			perfCount++
		} else {
			fileCount++
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TS == out[j].TS {
			return out[i].TaskID < out[j].TaskID
		}
		return out[i].TS < out[j].TS
	})
	return out, inFlight, perfCount, fileCount
}

func aggregateTaskPerf(records []TaskPerfRecord, inFlight, fromPerfLog, fromTaskFiles int, helper HelperPerfSummary) (TaskPerfSummary, OptimizationSummary) {
	summary := TaskPerfSummary{
		Total:              len(records),
		InFlight:           inFlight,
		FromPerfLog:        fromPerfLog,
		FromTaskFiles:      fromTaskFiles,
		DispatchModeCounts: map[string]int{},
	}
	opt := OptimizationSummary{}
	if len(records) == 0 {
		return summary, opt
	}

	queueVals := make([]float64, 0, len(records))
	dispatchVals := make([]float64, 0, len(records))
	genVals := make([]float64, 0, len(records))
	totalVals := make([]float64, 0, len(records))
	fgVals := make([]float64, 0, len(records))

	for _, r := range records {
		switch strings.ToLower(r.Status) {
		case "done":
			summary.Done++
		case "timeout":
			summary.Timeout++
		case "cancelled", "canceled":
			summary.Cancelled++
		default:
			summary.Failed++
		}
		if r.AppState == "needs_attention" && r.Status != "done" {
			summary.NeedsAttentionFailed++
		}
		if r.ContinueCount > 0 {
			summary.ContinuedTasks++
			summary.ContinueTotal += r.ContinueCount
		}
		if r.RedispatchCount > 0 {
			summary.RedispatchedTasks++
		}
		if r.QualityFollowups > 0 {
			summary.QualityFollowupTasks++
		}
		if dm := strings.TrimSpace(r.DispatchMode); dm != "" {
			summary.DispatchModeCounts[dm]++
		}

		queueVals = append(queueVals, math.Max(0, r.QueueWaitSec))
		dispatchVals = append(dispatchVals, math.Max(0, r.DispatchSec))
		if r.GenerateSec > 0 || r.Status == "done" {
			genVals = append(genVals, math.Max(0, r.GenerateSec))
		}
		if r.TotalSec > 0 || r.Status == "done" {
			totalVals = append(totalVals, math.Max(0, r.TotalSec))
		}
		if r.ForegroundSec > 0 {
			fgVals = append(fgVals, r.ForegroundSec)
		}

		if r.ActiveSkipCount > 0 {
			opt.ActiveSkipTasks++
			opt.ActiveSkipTotal += r.ActiveSkipCount
		}
		opt.BackupProbesTotal += r.BackupProbes
		opt.BackupDismissedTotal += r.BackupSkippedCount
		if r.CodebaseMapUsed {
			opt.CodebaseMapTasks++
		}
		if r.BatchPrecheckUsed {
			opt.BatchPrecheckTasks++
		}
	}

	n := float64(summary.Total)
	summary.SuccessRate = round2(float64(summary.Done) * 100.0 / n)
	summary.ContinueRate = round2(float64(summary.ContinuedTasks) * 100.0 / n)
	summary.QueueWait = computeLatencyStats(queueVals)
	summary.Dispatch = computeLatencyStats(dispatchVals)
	summary.Generate = computeLatencyStats(genVals)
	summary.TotalDur = computeLatencyStats(totalVals)
	summary.Foreground = computeLatencyStats(fgVals)

	perSkipSec := defaultActiveSkipEstSec
	for _, sc := range helper.BySubcmd {
		if sc.Subcmd == "conv-status" && sc.Count > 0 && sc.DurationSec.Avg > 0 {
			perSkipSec = sc.DurationSec.Avg
			break
		}
	}
	opt.ActiveSkipEstSavedSec = round2(float64(opt.ActiveSkipTotal) * perSkipSec)
	opt.CodebaseMapRate = round2(float64(opt.CodebaseMapTasks) * 100.0 / n)
	opt.BatchPrecheckRate = round2(float64(opt.BatchPrecheckTasks) * 100.0 / n)

	return summary, opt
}

func aggregateLockHold(stateDir string, cutoff float64) LockPerfSummary {
	summary := LockPerfSummary{
		TopActions: []LockActionStats{},
	}
	type actionAgg struct {
		count      int
		totalHold  float64
		maxHold    float64
		totalWait  float64
		maxWait    float64
		waitOver5s int
	}
	actions := map[string]*actionAgg{}
	var waits, holds []float64

	scanJSONLFile(filepath.Join(stateDir, "lock_hold.jsonl"), func(line []byte) {
		var e LockHoldEntry
		if json.Unmarshal(line, &e) != nil {
			return
		}
		if cutoff > 0 && e.TS > 0 && e.TS < cutoff {
			return
		}
		w := math.Max(0, e.WaitSec)
		h := math.Max(0, e.HoldSec)
		summary.Total++
		summary.TotalWaitSec += w
		summary.TotalHoldSec += h
		waits = append(waits, w)
		holds = append(holds, h)
		over5 := w > lockSlowWaitThreshold
		if over5 {
			summary.WaitOver5sCount++
		}
		act := firstNonEmptyStr(e.Action, "unknown")
		agg, ok := actions[act]
		if !ok {
			agg = &actionAgg{}
			actions[act] = agg
		}
		agg.count++
		agg.totalHold += h
		if h > agg.maxHold {
			agg.maxHold = h
		}
		agg.totalWait += w
		if w > agg.maxWait {
			agg.maxWait = w
		}
		if over5 {
			agg.waitOver5s++
		}
	})

	if summary.Total == 0 {
		return summary
	}
	summary.TotalHoldSec = round2(summary.TotalHoldSec)
	summary.TotalWaitSec = round2(summary.TotalWaitSec)
	summary.WaitOver5sRate = round2(float64(summary.WaitOver5sCount) * 100.0 / float64(summary.Total))
	summary.WaitSec = computeLatencyStats(waits)
	summary.HoldSec = computeLatencyStats(holds)

	top := make([]LockActionStats, 0, len(actions))
	for name, a := range actions {
		top = append(top, LockActionStats{
			Action:          name,
			Count:           a.count,
			TotalHoldSec:    round2(a.totalHold),
			AvgHoldSec:      round2(a.totalHold / float64(a.count)),
			MaxHoldSec:      round2(a.maxHold),
			AvgWaitSec:      round2(a.totalWait / float64(a.count)),
			MaxWaitSec:      round2(a.maxWait),
			WaitOver5sCount: a.waitOver5s,
		})
	}
	sort.Slice(top, func(i, j int) bool {
		if top[i].TotalHoldSec == top[j].TotalHoldSec {
			if top[i].Count == top[j].Count {
				return top[i].Action < top[j].Action
			}
			return top[i].Count > top[j].Count
		}
		return top[i].TotalHoldSec > top[j].TotalHoldSec
	})
	if len(top) > 8 {
		top = top[:8]
	}
	summary.TopActions = top
	return summary
}

func aggregateHelperMetrics(stateDir string, cutoff float64) HelperPerfSummary {
	summary := HelperPerfSummary{
		BySubcmd: []HelperSubcmdStats{},
	}
	type subAgg struct {
		count    int
		okCount  int
		timeouts int
		durs     []float64
	}
	bySub := map[string]*subAgg{}

	scanJSONLFile(filepath.Join(stateDir, "helper_metrics.jsonl"), func(line []byte) {
		var m HelperMetric
		if json.Unmarshal(line, &m) != nil {
			return
		}
		if cutoff > 0 && m.TS > 0 && m.TS < cutoff {
			return
		}
		sub := firstNonEmptyStr(m.Subcmd, "unknown")
		a, ok := bySub[sub]
		if !ok {
			a = &subAgg{}
			bySub[sub] = a
		}
		a.count++
		if m.OK {
			a.okCount++
			summary.OKCount++
		}
		if m.Timeout {
			a.timeouts++
			summary.TimeoutCount++
		}
		a.durs = append(a.durs, math.Max(0, m.DurationSec))
		summary.Total++
	})

	if summary.Total == 0 {
		return summary
	}
	summary.OKRate = round2(float64(summary.OKCount) * 100.0 / float64(summary.Total))

	out := make([]HelperSubcmdStats, 0, len(bySub))
	for sub, a := range bySub {
		out = append(out, HelperSubcmdStats{
			Subcmd:       sub,
			Count:        a.count,
			OKCount:      a.okCount,
			TimeoutCount: a.timeouts,
			OKRate:       round2(float64(a.okCount) * 100.0 / float64(a.count)),
			DurationSec:  computeLatencyStats(a.durs),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return out[i].Subcmd < out[j].Subcmd
		}
		return out[i].Count > out[j].Count
	})
	summary.BySubcmd = out
	return summary
}

func aggregateGuardianApprovals(stateDir string, cutoff float64, backupDismissals int) GuardianPerfSummary {
	summary := GuardianPerfSummary{
		ByKind:           map[string]int{},
		TopBlockReasons:  []ReasonCount{},
		BackupDismissals: backupDismissals,
	}
	blockReasons := map[string]int{}

	scanJSONLFile(filepath.Join(stateDir, "approvals.jsonl"), func(line []byte) {
		var row map[string]any
		if json.Unmarshal(line, &row) != nil {
			return
		}
		ts := extractApprovalTS(row)
		if cutoff > 0 && ts > 0 && ts < cutoff {
			return
		}
		summary.Total++
		dec := strings.ToLower(strings.TrimSpace(stringField(row, "decision")))
		switch dec {
		case "approved":
			summary.Approved++
		case "blocked":
			summary.Blocked++
			if r := sanitizeReasonCode(stringField(row, "reason")); r != "" {
				blockReasons[r]++
			}
		default:
			summary.Other++
		}
		kind := firstNonEmptyStr(stringField(row, "card_kind"), stringField(row, "category"), "unknown")
		summary.ByKind[kind]++
	})

	if summary.Total > 0 {
		summary.ApprovalRate = round2(float64(summary.Approved) * 100.0 / float64(summary.Total))
	}
	summary.TopBlockReasons = topReasonCounts(blockReasons, 5)
	return summary
}

func aggregateMCPMetrics(stateDir string, cutoff float64) MCPPerfSummary {
	summary := MCPPerfSummary{
		Tools:              []MCPToolStats{},
		ErrorKindBreakdown: map[string]int{},
	}
	type toolAgg struct {
		calls      int
		okCount    int
		errCount   int
		dursMs     []float64
		items      int
		bytesOut   int64
		errorKinds map[string]int
	}
	byTool := map[string]*toolAgg{}
	compositeCalls := 0
	hostExecCalls := 0

	mcpPath := filepath.Join(stateDir, mcpToolMetricsFilename)
	for _, p := range []string{mcpPath + ".1", mcpPath} {
		scanJSONLFile(p, func(line []byte) {
			var m MCPToolMetric
			if json.Unmarshal(line, &m) != nil {
				return
			}
			if cutoff > 0 && m.TS > 0 && m.TS < cutoff {
				return
			}
			tool := firstNonEmptyStr(m.Tool, "unknown")
			a, ok := byTool[tool]
			if !ok {
				a = &toolAgg{errorKinds: map[string]int{}}
				byTool[tool] = a
			}
			a.calls++
			summary.TotalCalls++
			if m.OK {
				a.okCount++
				summary.OKCount++
			} else {
				a.errCount++
				summary.ErrorCount++
				ek := firstNonEmptyStr(m.ErrorKind, "unknown")
				a.errorKinds[ek]++
				summary.ErrorKindBreakdown[ek]++
			}
			dur := m.DurationMs
			if dur < 0 {
				dur = 0
			}
			a.dursMs = append(a.dursMs, float64(dur))
			if m.Items > 0 {
				a.items += m.Items
			}
			if m.BytesOut > 0 {
				a.bytesOut += m.BytesOut
				summary.TotalBytesOut += m.BytesOut
			}
			switch tool {
			case "read_files", "edit_file", "rg_search":
				compositeCalls++
			case "host_exec":
				hostExecCalls++
			}
		})
	}

	if summary.TotalCalls == 0 {
		return summary
	}
	totalF := float64(summary.TotalCalls)
	summary.ErrorRate = round2(float64(summary.ErrorCount) * 100.0 / totalF)
	summary.CompositeSharePct = round2(float64(compositeCalls) * 100.0 / totalF)
	summary.HostExecSharePct = round2(float64(hostExecCalls) * 100.0 / totalF)

	tools := make([]MCPToolStats, 0, len(byTool))
	for name, a := range byTool {
		topEK := ""
		topEKCount := 0
		for ek, c := range a.errorKinds {
			if c > topEKCount || (c == topEKCount && ek < topEK) {
				topEK = ek
				topEKCount = c
			}
		}
		tools = append(tools, MCPToolStats{
			Tool:          name,
			Calls:         a.calls,
			SharePct:      round2(float64(a.calls) * 100.0 / totalF),
			OKCount:       a.okCount,
			ErrorCount:    a.errCount,
			ErrorRate:     round2(float64(a.errCount) * 100.0 / float64(a.calls)),
			DurationMs:    computeLatencyStats(a.dursMs),
			TotalItems:    a.items,
			TotalBytesOut: a.bytesOut,
			TopErrorKind:  topEK,
		})
	}
	sort.Slice(tools, func(i, j int) bool {
		if tools[i].Calls == tools[j].Calls {
			return tools[i].Tool < tools[j].Tool
		}
		return tools[i].Calls > tools[j].Calls
	})
	summary.Tools = tools
	return summary
}

type scoredRecommendation struct {
	score int
	rec   PerfRecommendation
}

func generatePerfRecommendations(rep PerfReport) []PerfRecommendation {
	var candidates []scoredRecommendation

	// 1. Lock contention (>5s waits or high P90 wait).
	if rep.Lock.Total > 0 && (rep.Lock.WaitOver5sCount > 0 || rep.Lock.WaitSec.P90 >= 3.0) {
		topAct := "unknown"
		topHold := 0.0
		if len(rep.Lock.TopActions) > 0 {
			topAct = rep.Lock.TopActions[0].Action
			topHold = rep.Lock.TopActions[0].TotalHoldSec
		}
		prio := "medium"
		score := 75
		if rep.Lock.WaitOver5sCount >= 3 || rep.Lock.WaitSec.P90 >= 8.0 {
			prio = "high"
			score = 95
		}
		action := "控制瞬时并发派发峰值，并为常用父目录运行 `agymate dock prepare-pool --dir <父目录> --count 3` 预热槽位。"
		switch topAct {
		case "dismiss-backup":
			action = "确认已升级到含「45s/3 次探测上限 + 非阻塞锁」的新版 `agymate` 并重启 Hub/Guardian，消除历史 `dismiss-backup` 高频抢锁。"
		case "conv-status", "precheck-conv-status":
			action = "确认活跃跳过巡检（Active Skip 90s）与批量预检（`conv-status-batch`）已生效，减少巡检持锁频次。"
		case "delete-conv":
			action = "将 `agymate dock gc` 侧边栏批量清理安排在低峰期或控制单批数量，避免 `delete-conv` 长时间独占 `dispatch.lock` 阻塞派活。"
		}
		candidates = append(candidates, scoredRecommendation{
			score: score,
			rec: PerfRecommendation{
				Priority: prio,
				Area:     "lock",
				Title:    "派发锁排队拥堵（存在 >5s 等待）",
				Evidence: fmt.Sprintf("锁等待 >5s 共 %d 次（%.1f%%），等待 P90=%.2fs / Max=%.2fs；最耗时动作 `%s`（累计持锁 %.1fs）",
					rep.Lock.WaitOver5sCount, rep.Lock.WaitOver5sRate, rep.Lock.WaitSec.P90, rep.Lock.WaitSec.Max, topAct, topHold),
				Action: action,
			},
		})
	} else if rep.Lock.Total >= 10 {
		// 1b. Historical dismiss-backup dominance even if waits were low.
		for _, a := range rep.Lock.TopActions {
			if a.Action == "dismiss-backup" && rep.Lock.TotalHoldSec > 0 && (a.TotalHoldSec/rep.Lock.TotalHoldSec >= 0.25 || float64(a.Count)/float64(rep.Lock.Total) >= 0.25) {
				candidates = append(candidates, scoredRecommendation{
					score: 82,
					rec: PerfRecommendation{
						Priority: "medium",
						Area:     "lock",
						Title:    "`dismiss-backup` 占用了过多锁时间",
						Evidence: fmt.Sprintf("`dismiss-backup` 共 %d/%d 次（%.1f%%），累计持锁 %.1fs / %.1fs（%.1f%%）",
							a.Count, rep.Lock.Total, float64(a.Count)*100/float64(rep.Lock.Total), a.TotalHoldSec, rep.Lock.TotalHoldSec, a.TotalHoldSec*100/rep.Lock.TotalHoldSec),
						Action: "确认当前运行的新版 `agymate` 已启用 45s/3 次上限与非阻塞跳过逻辑，后续任务 `backup_probes` 应稳定 ≤3。",
					},
				})
				break
			}
		}
	}

	// 2. Task reliability (low success rate, timeouts, or frequent auto-continues).
	if rep.Tasks.Total >= 3 && (rep.Tasks.SuccessRate < 85.0 || rep.Tasks.Timeout > 0 || rep.Tasks.ContinueRate >= 25.0) {
		prio := "medium"
		score := 78
		if rep.Tasks.SuccessRate < 70.0 || rep.Tasks.Timeout >= 2 {
			prio = "high"
			score = 92
		}
		candidates = append(candidates, scoredRecommendation{
			score: score,
			rec: PerfRecommendation{
				Priority: prio,
				Area:     "task",
				Title:    "任务成功率偏低或续跑/超时偏多",
				Evidence: fmt.Sprintf("共 %d 个任务：成功 %d（%.1f%%）、失败 %d、超时 %d、触发续跑 %d（%.1f%%）",
					rep.Tasks.Total, rep.Tasks.Done, rep.Tasks.SuccessRate, rep.Tasks.Failed, rep.Tasks.Timeout, rep.Tasks.ContinuedTasks, rep.Tasks.ContinueRate),
				Action: "用 `agymate dock peek <task_id>` 排查失败根因；大任务拆分为 ≤15m 子任务或在项目根目录补齐 `CODEBASE_MAP.md` 减少探索回合。",
			},
		})
	}

	// 3. Helper AX slowness / timeouts.
	if rep.Helper.Total > 0 {
		var csP90, dpP90 float64
		for _, sc := range rep.Helper.BySubcmd {
			if sc.Subcmd == "conv-status" {
				csP90 = sc.DurationSec.P90
			}
			if sc.Subcmd == "dispatch" {
				dpP90 = sc.DurationSec.P90
			}
		}
		if rep.Helper.TimeoutCount > 0 || csP90 >= 5.0 || dpP90 >= 15.0 {
			prio := "medium"
			score := 80
			if rep.Helper.TimeoutCount >= 2 || csP90 >= 15.0 {
				prio = "high"
				score = 90
			}
			candidates = append(candidates, scoredRecommendation{
				score: score,
				rec: PerfRecommendation{
					Priority: prio,
					Area:     "helper",
					Title:    "Gemini.app 辅助功能（AX）响应变慢或超时",
					Evidence: fmt.Sprintf("Helper 共 %d 次调用：成功率 %.1f%%，超时 %d 次（conv-status P90=%.2fs, dispatch P90=%.2fs）",
						rep.Helper.Total, rep.Helper.OKRate, rep.Helper.TimeoutCount, csP90, dpP90),
					Action: "运行 `agymate dock check` 核验 Gemini.app 窗口与 TCC 权限；若 AX 树持续膨大请重启 Gemini.app 并保持 `AutoRestart` 开启。",
				},
			})
		}
	}

	// 4. Dispatch overhead / new_menu fallback ratio.
	if rep.Tasks.Total >= 3 {
		newMenu := rep.Tasks.DispatchModeCounts["new_menu"]
		newMenuRate := float64(newMenu) * 100.0 / float64(rep.Tasks.Total)
		if rep.Tasks.Dispatch.P90 >= 10.0 || newMenuRate >= 40.0 {
			candidates = append(candidates, scoredRecommendation{
				score: 72,
				rec: PerfRecommendation{
					Priority: "medium",
					Area:     "dispatch",
					Title:    "派发耗时偏高或新建会话比例偏大",
					Evidence: fmt.Sprintf("派发耗时 P50=%.2fs / P90=%.2fs；`new_menu` 新建会话占 %d/%d（%.1f%%）",
						rep.Tasks.Dispatch.P50, rep.Tasks.Dispatch.P90, newMenu, rep.Tasks.Total, newMenuRate),
					Action: "为高频父目录执行 `agymate dock prepare-pool --dir <父目录> --count 3` 提升会话复用率，减少 UI 菜单新建开销。",
				},
			})
		}
	}

	// 5. Guardian blocks or needs_attention failures.
	if rep.Guardian.Blocked >= 2 || (rep.Guardian.Total > 0 && float64(rep.Guardian.Blocked)*100.0/float64(rep.Guardian.Total) >= 15.0) || rep.Tasks.NeedsAttentionFailed > 0 {
		topReason := "无"
		if len(rep.Guardian.TopBlockReasons) > 0 {
			topReason = fmt.Sprintf("%s (%d次)", rep.Guardian.TopBlockReasons[0].Reason, rep.Guardian.TopBlockReasons[0].Count)
		}
		prio := "medium"
		score := 74
		if rep.Tasks.NeedsAttentionFailed > 0 {
			prio = "high"
			score = 88
		}
		candidates = append(candidates, scoredRecommendation{
			score: score,
			rec: PerfRecommendation{
				Priority: prio,
				Area:     "guardian",
				Title:    "审批守护存在拦截或任务因等待确认失败",
				Evidence: fmt.Sprintf("审批记录共 %d 条（放行 %d / 拦截 %d，主要原因：%s）；`needs_attention` 失败任务 %d 个",
					rep.Guardian.Total, rep.Guardian.Approved, rep.Guardian.Blocked, topReason, rep.Tasks.NeedsAttentionFailed),
				Action: "引导子代理优先走本地 `gemini-shell-mcp` 避免触发内置沙箱弹窗，并用 `agymate dock guardian status` 核查策略与守护状态。",
			},
		})
	}

	// 6. MCP tool error rate or host_exec overuse.
	if rep.MCP.TotalCalls >= 5 && rep.MCP.ErrorRate >= 15.0 {
		topErr := ""
		topErrN := 0
		for ek, c := range rep.MCP.ErrorKindBreakdown {
			if c > topErrN || (c == topErrN && ek < topErr) {
				topErr = ek
				topErrN = c
			}
		}
		action := "排查高错误率 MCP 工具调用参数与命令超时设置，避免无效重试消耗回合。"
		switch topErr {
		case "ambiguous", "not_found", "overlap":
			action = "`edit_file` 匹配冲突偏多：提示子代理先用 `read_files` / `rg_search` 确认精确上下文再编辑。"
		case "timeout":
			action = "`host_exec` 超时偏多：将耗时构建/测试拆分或缩短单次命令范围，避免单条命令卡满超时窗口。"
		}
		candidates = append(candidates, scoredRecommendation{
			score: 84,
			rec: PerfRecommendation{
				Priority: "high",
				Area:     "mcp",
				Title:    "MCP 工具调用错误率偏高",
				Evidence: fmt.Sprintf("MCP 共 %d 次调用，失败 %d 次（%.1f%%），主错误类型 `%s`（%d 次）",
					rep.MCP.TotalCalls, rep.MCP.ErrorCount, rep.MCP.ErrorRate, firstNonEmptyStr(topErr, "unknown"), topErrN),
				Action: action,
			},
		})
	} else if rep.MCP.TotalCalls >= 10 && rep.MCP.HostExecSharePct >= 75.0 && rep.MCP.CompositeSharePct < 20.0 {
		candidates = append(candidates, scoredRecommendation{
			score: 68,
			rec: PerfRecommendation{
				Priority: "medium",
				Area:     "mcp",
				Title:    "`host_exec` 占比过高，复合工具利用率偏低",
				Evidence: fmt.Sprintf("MCP 共 %d 次调用：`host_exec` 占 %.1f%%，复合工具（`read_files`/`edit_file`/`rg_search`）仅占 %.1f%%",
					rep.MCP.TotalCalls, rep.MCP.HostExecSharePct, rep.MCP.CompositeSharePct),
				Action: "在 Gemini.app MCP 设置中重连 `gemini-shell-mcp` 刷新 `tools/list`，并在任务书中鼓励使用 `read_files`/`edit_file`/`rg_search` 减少 shell 往返。",
			},
		})
	}

	// 7. Low CODEBASE_MAP.md usage on long-running tasks.
	if rep.Tasks.Total >= 3 && rep.Optimization.CodebaseMapRate < 30.0 && rep.Tasks.Generate.P50 >= 180.0 {
		candidates = append(candidates, scoredRecommendation{
			score: 60,
			rec: PerfRecommendation{
				Priority: "low",
				Area:     "prompt",
				Title:    "长耗时任务缺少 `CODEBASE_MAP.md` 索引加速",
				Evidence: fmt.Sprintf("生成耗时 P50=%s，仅 %d/%d（%.1f%%）任务命中 `CODEBASE_MAP.md`",
					FormatDuration(rep.Tasks.Generate.P50), rep.Optimization.CodebaseMapTasks, rep.Tasks.Total, rep.Optimization.CodebaseMapRate),
				Action: "在高频仓库根目录维护精简 `CODEBASE_MAP.md`，让首回合直接定位核心文件、跳过盲扫目录。",
			},
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score == candidates[j].score {
			return candidates[i].rec.Area < candidates[j].rec.Area
		}
		return candidates[i].score > candidates[j].score
	})

	if len(candidates) > 0 {
		limit := 3
		if len(candidates) < limit {
			limit = len(candidates)
		}
		out := make([]PerfRecommendation, 0, limit)
		for i := 0; i < limit; i++ {
			out = append(out, candidates[i].rec)
		}
		return out
	}

	if rep.Tasks.Total == 0 && rep.Lock.Total == 0 && rep.Helper.Total == 0 && rep.MCP.TotalCalls == 0 {
		return []PerfRecommendation{{
			Priority: "info",
			Area:     "task",
			Title:    "当前时间窗口内暂无性能样本",
			Evidence: fmt.Sprintf("统计窗口（%s）内任务、锁、Helper 与 MCP 指标均为 0", rep.WindowLabel),
			Action:   "可传 `--hours 0` 查看全量历史；首次使用请先执行 `agymate dock check` 与 `agymate dock install-shell-mcp` 完成环境自检。",
		}}
	}

	healthyAction := "保持当前配置；如需进一步压缩端到端耗时，可关注 `mcp_tool_metrics.jsonl` 中的复合工具占比与 `CODEBASE_MAP.md` 覆盖率。"
	if rep.MCP.TotalCalls == 0 {
		healthyAction = "保持当前配置；若尚未绑定本地终端高速通道，可执行 `agymate dock install-shell-mcp` 减少内置弹窗并提速。"
	}
	return []PerfRecommendation{{
		Priority: "info",
		Area:     "task",
		Title:    "全链路运行健康，暂无高优瓶颈",
		Evidence: fmt.Sprintf("任务 %d 个（成功率 %.1f%%），锁 >5s 等待 %d 次，Helper 超时 %d 次",
			rep.Tasks.Total, rep.Tasks.SuccessRate, rep.Lock.WaitOver5sCount, rep.Helper.TimeoutCount),
		Action: healthyAction,
	}}
}

// FormatPerfReport renders a PerfReport as a concise Simplified Chinese CLI report.
func FormatPerfReport(rep PerfReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "AgyMate Dock 性能诊断报告 · 窗口: %s · 状态目录: %s\n", rep.WindowLabel, rep.StateDir)
	fmt.Fprintf(&b, "生成时间: %s\n", rep.GeneratedAt)

	// 1. Tasks
	b.WriteString("\n【1. 任务执行概览】\n")
	if rep.Tasks.Total == 0 {
		fmt.Fprintf(&b, "  暂无已完成任务记录（进行中: %d）\n", rep.Tasks.InFlight)
	} else {
		fmt.Fprintf(&b, "  任务总数: %d（成功 %d / 失败 %d / 超时 %d / 取消 %d；进行中 %d）\n",
			rep.Tasks.Total, rep.Tasks.Done, rep.Tasks.Failed, rep.Tasks.Timeout, rep.Tasks.Cancelled, rep.Tasks.InFlight)
		fmt.Fprintf(&b, "  成功率: %.1f%% · 续跑率: %.1f%%（%d 任务 / 共 %d 次） · 重派: %d · 质量追问: %d\n",
			rep.Tasks.SuccessRate, rep.Tasks.ContinueRate, rep.Tasks.ContinuedTasks, rep.Tasks.ContinueTotal,
			rep.Tasks.RedispatchedTasks, rep.Tasks.QualityFollowupTasks)
		fmt.Fprintf(&b, "  数据来源: task_perf.jsonl=%d, tasks/*.json=%d（已按 task_id 去重）\n",
			rep.Tasks.FromPerfLog, rep.Tasks.FromTaskFiles)
		if len(rep.Tasks.DispatchModeCounts) > 0 {
			modes := make([]string, 0, len(rep.Tasks.DispatchModeCounts))
			for k := range rep.Tasks.DispatchModeCounts {
				modes = append(modes, k)
			}
			sort.Strings(modes)
			parts := make([]string, 0, len(modes))
			for _, m := range modes {
				parts = append(parts, fmt.Sprintf("%s=%d", m, rep.Tasks.DispatchModeCounts[m]))
			}
			fmt.Fprintf(&b, "  派发模式: %s\n", strings.Join(parts, ", "))
		}
		b.WriteString("  阶段耗时（秒）:     P50       P90       Avg       Max\n")
		fmt.Fprintf(&b, "    排队等待:     %7.2fs  %7.2fs  %7.2fs  %7.2fs\n",
			rep.Tasks.QueueWait.P50, rep.Tasks.QueueWait.P90, rep.Tasks.QueueWait.Avg, rep.Tasks.QueueWait.Max)
		fmt.Fprintf(&b, "    派发阶段:     %7.2fs  %7.2fs  %7.2fs  %7.2fs\n",
			rep.Tasks.Dispatch.P50, rep.Tasks.Dispatch.P90, rep.Tasks.Dispatch.Avg, rep.Tasks.Dispatch.Max)
		fmt.Fprintf(&b, "    生成阶段:     %7.2fs  %7.2fs  %7.2fs  %7.2fs\n",
			rep.Tasks.Generate.P50, rep.Tasks.Generate.P90, rep.Tasks.Generate.Avg, rep.Tasks.Generate.Max)
		fmt.Fprintf(&b, "    端到端总计:   %7.2fs  %7.2fs  %7.2fs  %7.2fs\n",
			rep.Tasks.TotalDur.P50, rep.Tasks.TotalDur.P90, rep.Tasks.TotalDur.Avg, rep.Tasks.TotalDur.Max)
	}

	// 2. Lock & Helper
	b.WriteString("\n【2. 锁竞争与 Helper 延迟】\n")
	if rep.Lock.Total == 0 {
		b.WriteString("  dispatch.lock: 暂无记录\n")
	} else {
		fmt.Fprintf(&b, "  dispatch.lock: 获锁 %d 次 · 累计持锁 %.1fs · >5s 等待 %d 次（%.1f%%）\n",
			rep.Lock.Total, rep.Lock.TotalHoldSec, rep.Lock.WaitOver5sCount, rep.Lock.WaitOver5sRate)
		fmt.Fprintf(&b, "    等待耗时: P50=%.2fs / P90=%.2fs / Avg=%.2fs / Max=%.2fs\n",
			rep.Lock.WaitSec.P50, rep.Lock.WaitSec.P90, rep.Lock.WaitSec.Avg, rep.Lock.WaitSec.Max)
		fmt.Fprintf(&b, "    持锁耗时: P50=%.2fs / P90=%.2fs / Avg=%.2fs / Max=%.2fs\n",
			rep.Lock.HoldSec.P50, rep.Lock.HoldSec.P90, rep.Lock.HoldSec.Avg, rep.Lock.HoldSec.Max)
		if len(rep.Lock.TopActions) > 0 {
			b.WriteString("    Top 持锁动作:\n")
			limit := len(rep.Lock.TopActions)
			if limit > 5 {
				limit = 5
			}
			for _, a := range rep.Lock.TopActions[:limit] {
				fmt.Fprintf(&b, "      - %-20s 次数=%-4d 累计持锁=%6.1fs 均持锁=%5.2fs 最大等待=%5.2fs (>5s:%d)\n",
					a.Action, a.Count, a.TotalHoldSec, a.AvgHoldSec, a.MaxWaitSec, a.WaitOver5sCount)
			}
		}
	}
	if rep.Helper.Total == 0 {
		b.WriteString("  gemini-ax-helper: 暂无记录\n")
	} else {
		fmt.Fprintf(&b, "  gemini-ax-helper: 调用 %d 次 · 成功率 %.1f%% · 超时 %d 次\n",
			rep.Helper.Total, rep.Helper.OKRate, rep.Helper.TimeoutCount)
		for _, sc := range rep.Helper.BySubcmd {
			fmt.Fprintf(&b, "    - %-14s 次数=%-4d 成功=%.1f%% 超时=%d P50=%.2fs P90=%.2fs Max=%.2fs\n",
				sc.Subcmd, sc.Count, sc.OKRate, sc.TimeoutCount, sc.DurationSec.P50, sc.DurationSec.P90, sc.DurationSec.Max)
		}
	}

	// 3. Optimization & Guardian
	b.WriteString("\n【3. 加速收益与守护审批】\n")
	fmt.Fprintf(&b, "  活跃跳过巡检 (Active Skip): %d 次（命中 %d 任务，估算节省 AX %.1fs）\n",
		rep.Optimization.ActiveSkipTotal, rep.Optimization.ActiveSkipTasks, rep.Optimization.ActiveSkipEstSavedSec)
	fmt.Fprintf(&b, "  备份提示处理: 探测 %d 次 / 跳过 %d 次 · 批量预检命中: %d（%.1f%%） · 代码地图命中: %d（%.1f%%）\n",
		rep.Optimization.BackupProbesTotal, rep.Optimization.BackupDismissedTotal,
		rep.Optimization.BatchPrecheckTasks, rep.Optimization.BatchPrecheckRate,
		rep.Optimization.CodebaseMapTasks, rep.Optimization.CodebaseMapRate)
	if rep.Guardian.Total == 0 {
		fmt.Fprintf(&b, "  审批守护 (approvals.jsonl): 暂无审批记录（备份提示跳过: %d）\n", rep.Guardian.BackupDismissals)
	} else {
		fmt.Fprintf(&b, "  审批守护: 共 %d 次（放行 %d / 拦截 %d / 其他 %d，放行率 %.1f%%）\n",
			rep.Guardian.Total, rep.Guardian.Approved, rep.Guardian.Blocked, rep.Guardian.Other, rep.Guardian.ApprovalRate)
		if len(rep.Guardian.TopBlockReasons) > 0 {
			parts := make([]string, 0, len(rep.Guardian.TopBlockReasons))
			for _, rc := range rep.Guardian.TopBlockReasons {
				parts = append(parts, fmt.Sprintf("%s=%d", rc.Reason, rc.Count))
			}
			fmt.Fprintf(&b, "    Top 拦截原因: %s\n", strings.Join(parts, ", "))
		}
	}

	// 4. MCP tool telemetry
	b.WriteString("\n【4. MCP 工具调用 (gemini-shell-mcp)】\n")
	if rep.MCP.TotalCalls == 0 {
		b.WriteString("  暂无记录（等待 gemini-shell-mcp 写入 mcp_tool_metrics.jsonl）\n")
	} else {
		fmt.Fprintf(&b, "  总调用: %d 次 · 错误: %d 次（%.1f%%） · 复合工具占比: %.1f%% · host_exec 占比: %.1f%%\n",
			rep.MCP.TotalCalls, rep.MCP.ErrorCount, rep.MCP.ErrorRate, rep.MCP.CompositeSharePct, rep.MCP.HostExecSharePct)
		for _, t := range rep.MCP.Tools {
			errNote := ""
			if t.TopErrorKind != "" {
				errNote = " topErr=" + t.TopErrorKind
			}
			fmt.Fprintf(&b, "    - %-12s 次数=%-4d(%5.1f%%) 错误=%-3d(%5.1f%%) P50=%6.0fms P90=%6.0fms%s\n",
				t.Tool, t.Calls, t.SharePct, t.ErrorCount, t.ErrorRate, t.DurationMs.P50, t.DurationMs.P90, errNote)
		}
	}

	// 5. Top-3 Recommendations
	b.WriteString("\n【5. Top-3 调优建议】\n")
	for i, rec := range rep.Recommendations {
		badge := priorityBadgeZH(rec.Priority)
		fmt.Fprintf(&b, "  %d. %s [%s] %s\n", i+1, badge, rec.Area, rec.Title)
		fmt.Fprintf(&b, "     依据: %s\n", rec.Evidence)
		fmt.Fprintf(&b, "     建议: %s\n", rec.Action)
	}

	return b.String()
}

func priorityBadgeZH(prio string) string {
	switch strings.ToLower(strings.TrimSpace(prio)) {
	case "high":
		return "[高]"
	case "medium":
		return "[中]"
	case "low":
		return "[低]"
	default:
		return "[正常]"
	}
}

func scanJSONLFile(path string, fn func(line []byte)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		fn([]byte(raw))
	}
}

func computeLatencyStats(vals []float64) LatencyStats {
	n := len(vals)
	if n == 0 {
		return LatencyStats{}
	}
	cp := make([]float64, n)
	copy(cp, vals)
	sort.Float64s(cp)
	sum := 0.0
	for _, v := range cp {
		sum += v
	}
	return LatencyStats{
		Count: n,
		P50:   round2(percentileSorted(cp, 0.50)),
		P90:   round2(percentileSorted(cp, 0.90)),
		Avg:   round2(sum / float64(n)),
		Max:   round2(cp[n-1]),
	}
}

func percentileSorted(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 || p <= 0 {
		return sorted[0]
	}
	if p >= 1 {
		return sorted[n-1]
	}
	rank := p * float64(n-1)
	lo := int(math.Floor(rank))
	hi := int(math.Ceil(rank))
	if lo == hi {
		return sorted[lo]
	}
	frac := rank - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func taskStateCompletionTS(st *TaskState) float64 {
	if st == nil {
		return 0
	}
	if st.DispatchedAt > 0 && st.ElapsedSec != nil && *st.ElapsedSec >= 0 {
		return st.DispatchedAt + *st.ElapsedSec
	}
	if st.StartedTS > 0 && st.ElapsedSec != nil && *st.ElapsedSec >= 0 {
		return st.StartedTS + *st.ElapsedSec
	}
	if ts := parseTimestampString(st.FinishedAt); ts > 0 {
		return ts
	}
	if st.StartedTS > 0 {
		return st.StartedTS
	}
	if st.QueuedAt > 0 {
		return st.QueuedAt
	}
	return parseTimestampString(st.StartedAt)
}

func parseTimestampString(raw string) float64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return float64(t.UnixNano()) / 1e9
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", s, time.Local); err == nil {
		return float64(t.UnixNano()) / 1e9
	}
	return 0
}

func extractApprovalTS(row map[string]any) float64 {
	for _, key := range []string{"ts", "timestamp", "ts_unix", "iso"} {
		v, ok := row[key]
		if !ok || v == nil {
			continue
		}
		switch n := v.(type) {
		case float64:
			if n > 0 {
				return n
			}
		case int64:
			if n > 0 {
				return float64(n)
			}
		case int:
			if n > 0 {
				return float64(n)
			}
		case string:
			if ts := parseTimestampString(n); ts > 0 {
				return ts
			}
		}
	}
	return 0
}

func stringField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if ok {
		return s
	}
	return fmt.Sprint(v)
}

func sanitizeReasonCode(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if runes := []rune(s); len(runes) > 64 {
		s = string(runes[:64])
	}
	return s
}

func topReasonCounts(counts map[string]int, limit int) []ReasonCount {
	if len(counts) == 0 {
		return []ReasonCount{}
	}
	out := make([]ReasonCount, 0, len(counts))
	for r, c := range counts {
		out = append(out, ReasonCount{Reason: r, Count: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return out[i].Reason < out[j].Reason
		}
		return out[i].Count > out[j].Count
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func round4(v float64) float64 {
	return math.Round(v*1e4) / 1e4
}
