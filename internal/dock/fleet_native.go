package dock

import (
	"path/filepath"
	"sort"
	"time"
)

// NativeSnapshotToFleet converts the native AgyMate Dock snapshot into the
// FleetSnapshot shape consumed by the Web UI (/api/geminidock/fleet) and CLI.
func NativeSnapshotToFleet(snap Snapshot, now time.Time) FleetSnapshot {
	stateDir := snap.StateDir
	active := make([]TaskState, 0, len(snap.RunningTasks)+len(snap.QueuedTasks))
	active = append(active, snap.RunningTasks...)
	active = append(active, snap.QueuedTasks...)

	activeFleet := make([]FleetTask, 0, len(active))
	statuses := make(map[string]string, len(active)+len(snap.RecentTasks))
	for _, st := range active {
		activeFleet = append(activeFleet, nativeTaskToFleet(st, now))
		if st.TaskID != "" {
			statuses[st.TaskID] = st.Status
		}
	}
	recentFleet := make([]FleetTask, 0, len(snap.RecentTasks))
	for _, st := range snap.RecentTasks {
		recentFleet = append(recentFleet, nativeTaskToFleet(st, now))
		if st.TaskID != "" {
			statuses[st.TaskID] = st.Status
		}
	}
	sortFleetTasks(recentFleet)

	activeBatches, recentBatches := readBatchFiles(filepath.Join(stateDir, "batches"), statuses, nil)
	for i := range activeBatches {
		activeBatches[i].Source = "native"
	}
	for i := range recentBatches {
		recentBatches[i].Source = "native"
	}

	activeSwarms := readSwarmFiles(stateDir)
	ledgerConvCount := readLedgerConvCount(filepath.Join(stateDir, "conv_ledger.jsonl"))

	out := FleetSnapshot{
		OK:              true,
		Available:       len(activeFleet) > 0 || len(recentFleet) > 0 || len(recentBatches) > 0 || len(activeSwarms) > 0 || ledgerConvCount > 0 || snap.Pool.Total > 0,
		StateDir:        stateDir,
		NativeStateDir:  stateDir,
		GeneratedAt:     snap.CheckedAt,
		ActiveCount:     len(activeFleet),
		ActiveTasks:     activeFleet,
		RecentTasks:     recentFleet,
		ActiveBatches:   activeBatches,
		RecentBatches:   recentBatches,
		ActiveSwarms:    activeSwarms,
		LedgerConvCount: ledgerConvCount,
		Toolchain: &FleetToolchain{
			Installed: true,
			BinDir:    "",
			Commands:  map[string]string{"agymate": "native"},
		},
		Guardian: GuardianStatusSnapshot(),
	}
	if out.GeneratedAt == 0 {
		out.GeneratedAt = now.Unix()
	}
	out.Window24h = aggregateFleetWindow(recentFleet, now.Add(-24*time.Hour).Unix())
	out.Window7d = aggregateFleetWindow(recentFleet, now.Add(-7*24*time.Hour).Unix())
	out.TotalRuns24h = out.Window24h.TotalRuns
	out.TotalRuns7d = out.Window7d.TotalRuns
	out.SuccessRate = out.Window24h.SuccessRate
	out.AvgLatencySec = out.Window24h.AvgLatencySec
	out.FallbackCount = out.Window24h.FallbackCount
	out.ModelDistribution = copyIntMap(out.Window24h.ModelDistribution)
	if len(out.Window24h.ProfileDistribution) > 0 {
		out.ProfileDistribution = copyIntMap(out.Window24h.ProfileDistribution)
	}
	return out
}

func nativeTaskToFleet(st TaskState, now time.Time) FleetTask {
	elapsed := 0.0
	if st.ElapsedSec != nil {
		elapsed = *st.ElapsedSec
	} else if st.StartedTS > 0 && !isTerminalTaskStatus(st.Status) {
		elapsed = float64(now.Unix()) - st.StartedTS
	}
	exitCode := 0
	if st.ExitCode != nil {
		exitCode = *st.ExitCode
	}
	return FleetTask{
		TaskID:        st.TaskID,
		Status:        st.Status,
		AppState:      st.AppState,
		RequestedTier: firstNonEmptyStr(st.RequestedTier, st.RequestedModelTier),
		ResolvedTier:  firstNonEmptyStr(st.ResolvedTier, st.ModelTier),
		ActualModel:   firstNonEmptyStr(st.ActualModel, st.ModelTier),
		FallbackFrom:  st.FallbackFrom,
		ElapsedSec:    round2(elapsed),
		Profile:       st.Profile,
		Dir:           st.Dir,
		ConvID:        st.ConvID,
		BatchID:       st.BatchID,
		Error:         st.Error,
		ExitCode:      exitCode,
		PID:           st.PID,
		Timestamp:     int64(st.StartedTS),
		ISOTimestamp:  st.StartedAt,
		Source:        "native",
	}
}

func sortFleetTasks(tasks []FleetTask) {
	sort.SliceStable(tasks, func(i, j int) bool {
		if tasks[i].Timestamp != tasks[j].Timestamp {
			return tasks[i].Timestamp > tasks[j].Timestamp
		}
		return tasks[i].ISOTimestamp > tasks[j].ISOTimestamp
	})
}
