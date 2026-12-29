package hub

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/dock"
)

func TestOverviewSlimDockSnapshot(t *testing.T) {
	bigPrompt := strings.Repeat("p", 1024)
	hugeRunningPrompt := strings.Repeat("r", 4096)
	elapsed1 := 42.5
	elapsed2 := 12.0

	recentTasks := make([]dock.TaskState, 40)
	for i := range recentTasks {
		recentTasks[i] = dock.TaskState{
			TaskID:     fmt.Sprintf("recent-%02d", i),
			Status:     "done",
			AppState:   "done",
			Dir:        "/Users/dev/code/AgyMate",
			Prompt:     bigPrompt,
			BriefSrc:   fmt.Sprintf("/Users/dev/code/AgyMate/.gemini-task/recent-%02d/brief.md", i),
			BriefCopy:  fmt.Sprintf("/tmp/state/briefs/recent-%02d.md", i),
			ResultPath: fmt.Sprintf("/Users/dev/code/AgyMate/.gemini-task/recent-%02d/result.md", i),
		}
	}

	slots := make([]dock.PoolSlotView, 30)
	for i := range slots {
		slots[i] = dock.PoolSlotView{
			ConvID:      fmt.Sprintf("sidebar.conversation.c_%02d", i),
			MountDir:    "/Users/dev/code",
			Status:      "idle",
			RawStatus:   "idle",
			Turns:       i + 1,
			ConvTitle:   fmt.Sprintf("Slot Title %02d", i),
			AppTag:      "agym",
			LastOutcome: "done",
		}
	}

	trusted := true
	full := dock.Snapshot{
		Enabled:          true,
		StateDir:         "/Users/dev/.local/state/geminidock",
		CheckedAt:        1766930000,
		Trusted:          &trusted,
		ActiveUserAlias:  "dev@example.com",
		ConnectedFolders: []string{"/Users/dev/code"},
		Platform: dock.PlatformInfo{
			GOOS:         "darwin",
			GOARCH:       "arm64",
			Supported:    true,
			AppInstalled: true,
			AppRunning:   true,
			HelperBuilt:  true,
		},
		Health: dock.HealthSummary{
			Paused: true,
			Pause:  &dock.PauseReceipt{Reason: "dispatch-14", At: "2026-12-28T10:00:00Z"},
		},
		Pool: dock.PoolSummary{
			Total:     30,
			Idle:      20,
			Busy:      5,
			Reserved:  3,
			Unhealthy: 2,
			Slots:     slots,
		},
		RunningTasks: []dock.TaskState{
			{
				TaskID:        "run-01",
				BatchID:       "batch-01",
				Status:        "running",
				AppState:      "needs_attention",
				Dir:           "/Users/dev/code/AgyMate",
				ModelTier:     "Carbon",
				StartedAt:     "2026-12-28T10:01:00Z",
				ElapsedSec:    &elapsed1,
				Prompt:        hugeRunningPrompt,
				BriefSrc:      "/Users/dev/code/AgyMate/.gemini-task/run-01/brief.md",
				BriefCopy:     "/tmp/brief-copy.md",
				ResultPath:    "/Users/dev/code/AgyMate/.gemini-task/run-01/result.md",
				QualityIssues: []string{"very long issue detail"},
			},
		},
		QueuedTasks: []dock.TaskState{
			{
				TaskID:     "queue-01",
				BatchID:    "batch-01",
				Status:     "queued",
				AppState:   "queued",
				Dir:        "/Users/dev/code/AgyMate",
				ModelTier:  "Neon",
				StartedAt:  "2026-12-28T10:02:00Z",
				ElapsedSec: &elapsed2,
				Prompt:     hugeRunningPrompt,
				BriefSrc:   "/Users/dev/code/AgyMate/.gemini-task/queue-01/brief.md",
			},
		},
		RecentTasks: recentTasks,
	}

	fullBytes, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal full dock snapshot: %v", err)
	}
	if len(fullBytes) <= 50*1024 {
		t.Fatalf("expected full dock snapshot > 50KB, got %d bytes", len(fullBytes))
	}

	slim := slimOverviewDockSnapshot(full)
	slimBytes, err := json.Marshal(slim)
	if err != nil {
		t.Fatalf("marshal slim dock snapshot: %v", err)
	}
	if len(slimBytes) >= 5*1024 {
		t.Fatalf("expected slim dock snapshot < 5KB, got %d bytes (full=%d bytes)", len(slimBytes), len(fullBytes))
	}

	// Verify stripped fields
	if slim.RecentTasks != nil {
		t.Fatalf("expected slim.RecentTasks to be nil, got len=%d", len(slim.RecentTasks))
	}
	if slim.Pool.Slots != nil {
		t.Fatalf("expected slim.Pool.Slots to be nil, got len=%d", len(slim.Pool.Slots))
	}

	// Verify preserved lightweight fields
	if !slim.Enabled || slim.StateDir != full.StateDir || len(slim.ConnectedFolders) != 1 {
		t.Fatalf("lightweight top-level fields not preserved: %+v", slim)
	}
	if !slim.Platform.Supported || !slim.Platform.AppRunning {
		t.Fatalf("Platform fields not preserved: %+v", slim.Platform)
	}
	if !slim.Health.Paused || slim.Health.Pause == nil || slim.Health.Pause.Reason != "dispatch-14" {
		t.Fatalf("Health fields not preserved: %+v", slim.Health)
	}
	if slim.Pool.Total != 30 || slim.Pool.Idle != 20 || slim.Pool.Busy != 5 || slim.Pool.Reserved != 3 || slim.Pool.Unhealthy != 2 {
		t.Fatalf("Pool summary counts not preserved: %+v", slim.Pool)
	}

	// Verify RunningTasks & QueuedTasks stripped large text while preserving core fields
	if len(slim.RunningTasks) != 1 || len(slim.QueuedTasks) != 1 {
		t.Fatalf("expected 1 running and 1 queued task, got running=%d queued=%d", len(slim.RunningTasks), len(slim.QueuedTasks))
	}
	rt := slim.RunningTasks[0]
	if rt.Prompt != "" || rt.BriefSrc != "" || rt.BriefCopy != "" || rt.ResultPath != "" || len(rt.QualityIssues) != 0 {
		t.Fatalf("expected large text fields stripped from running task, got %+v", rt)
	}
	if rt.TaskID != "run-01" || rt.Status != "running" || rt.AppState != "needs_attention" ||
		rt.Dir != "/Users/dev/code/AgyMate" || rt.ModelTier != "Carbon" ||
		rt.StartedAt != "2026-12-28T10:01:00Z" || rt.ElapsedSec == nil || *rt.ElapsedSec != 42.5 ||
		rt.BatchID != "batch-01" {
		t.Fatalf("running task core fields not preserved: %+v", rt)
	}

	qt := slim.QueuedTasks[0]
	if qt.Prompt != "" || qt.BriefSrc != "" {
		t.Fatalf("expected large text fields stripped from queued task, got %+v", qt)
	}
	if qt.TaskID != "queue-01" || qt.Status != "queued" || qt.AppState != "queued" || qt.ModelTier != "Neon" || qt.BatchID != "batch-01" {
		t.Fatalf("queued task core fields not preserved: %+v", qt)
	}

	// Ensure original snapshot was not mutated
	if full.RunningTasks[0].Prompt != hugeRunningPrompt || len(full.RecentTasks) != 40 || len(full.Pool.Slots) != 30 {
		t.Fatalf("slimOverviewDockSnapshot mutated original snapshot")
	}
}

func TestOverviewSlimFleetSnapshot(t *testing.T) {
	recentTasks := make([]dock.FleetTask, 30)
	for i := range recentTasks {
		recentTasks[i] = dock.FleetTask{
			TaskID:       fmt.Sprintf("fleet-task-%02d", i),
			Status:       "done",
			ActualModel:  "Neon",
			ElapsedSec:   18.5,
			Dir:          "/Users/dev/code/AgyMate",
			ConvID:       fmt.Sprintf("sidebar.conversation.f_%02d", i),
			Error:        strings.Repeat("e", 256),
			ISOTimestamp: "2026-12-28T10:00:00Z",
		}
	}
	recentBatches := make([]dock.FleetBatch, 15)
	for i := range recentBatches {
		recentBatches[i] = dock.FleetBatch{
			BatchID:   fmt.Sprintf("batch-%02d", i),
			CreatedAt: "2026-12-28T09:00:00Z",
			Total:     4,
			Done:      4,
			Status:    "done",
		}
	}
	approvals := make([]dock.FleetApprovalEvent, 20)
	for i := range approvals {
		approvals[i] = dock.FleetApprovalEvent{
			Timestamp: 1766930000 + int64(i),
			Decision:  "approved",
			Tool:      "host_exec",
			Title:     fmt.Sprintf("Approval Event %02d", i),
			Reason:    strings.Repeat("a", 128),
		}
	}

	full := dock.FleetSnapshot{
		OK:            true,
		Available:     true,
		StateDir:      "/Users/dev/.local/state/geminidock",
		ActiveCount:   2,
		TotalRuns24h:  18,
		TotalRuns7d:   95,
		SuccessRate:   94.4,
		AvgLatencySec: 12.5,
		FallbackCount: 1,
		Window24h: dock.FleetWindowStats{
			TotalRuns:         18,
			DoneCount:         17,
			FailedCount:       1,
			SuccessRate:       94.4,
			AvgLatencySec:     12.5,
			FallbackCount:     1,
			ModelDistribution: map[string]int{"Helium": 6, "Neon": 10, "Carbon": 2},
		},
		Window7d: dock.FleetWindowStats{
			TotalRuns:         95,
			DoneCount:         90,
			FailedCount:       5,
			SuccessRate:       94.7,
			AvgLatencySec:     14.2,
			ModelDistribution: map[string]int{"Helium": 30, "Neon": 55, "Carbon": 10},
		},
		ActiveBatches: []dock.FleetBatch{
			{BatchID: "batch-live", Total: 3, Done: 1, Active: 2, Status: "active"},
		},
		ActiveSwarms: []dock.FleetSwarm{
			{RunID: "swarm-1", Status: "running", TotalNodes: 5, DoneNodes: 2, ActiveNodes: 2},
		},
		RecentTasks:   recentTasks,
		RecentBatches: recentBatches,
		Guardian: &dock.FleetGuardianSnapshot{
			Mode:            "balanced",
			Running:         true,
			ApprovedCount:   15,
			BlockedCount:    2,
			TotalCount:      17,
			RecentApprovals: approvals,
		},
	}

	fullBytes, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal full fleet snapshot: %v", err)
	}
	slim := slimOverviewFleetSnapshot(full)
	slimBytes, err := json.Marshal(slim)
	if err != nil {
		t.Fatalf("marshal slim fleet snapshot: %v", err)
	}
	if len(slimBytes) >= 5*1024 {
		t.Fatalf("expected slim fleet snapshot < 5KB, got %d bytes (full=%d bytes)", len(slimBytes), len(fullBytes))
	}
	if len(slimBytes)*4 >= len(fullBytes) {
		t.Fatalf("expected substantial size reduction: full=%d bytes, slim=%d bytes", len(fullBytes), len(slimBytes))
	}

	if slim.RecentTasks != nil || slim.RecentBatches != nil {
		t.Fatalf("expected RecentTasks and RecentBatches nil, got tasks=%d batches=%d", len(slim.RecentTasks), len(slim.RecentBatches))
	}
	if slim.Guardian == nil || slim.Guardian.RecentApprovals != nil || !slim.Guardian.Running || slim.Guardian.ApprovedCount != 15 {
		t.Fatalf("expected Guardian summary preserved with RecentApprovals nil, got %+v", slim.Guardian)
	}
	if !slim.Available || slim.ActiveCount != 2 || slim.TotalRuns24h != 18 || slim.TotalRuns7d != 95 ||
		slim.SuccessRate != 94.4 || slim.AvgLatencySec != 12.5 || slim.FallbackCount != 1 ||
		slim.StateDir != full.StateDir || len(slim.ActiveBatches) != 1 || len(slim.ActiveSwarms) != 1 ||
		slim.Window24h.TotalRuns != 18 || slim.Window7d.TotalRuns != 95 {
		t.Fatalf("FleetSnapshot summary fields not preserved: %+v", slim)
	}

	// Ensure original snapshot and Guardian pointer were not mutated
	if len(full.RecentTasks) != 30 || len(full.RecentBatches) != 15 || len(full.Guardian.RecentApprovals) != 20 {
		t.Fatalf("slimOverviewFleetSnapshot mutated original snapshot")
	}
}
