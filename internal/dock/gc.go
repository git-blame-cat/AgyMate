package dock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const deleteConvBatchSize = 3

// GCOptions configures native Dock state and optional Gemini.app sidebar garbage collection.
type GCOptions struct {
	MaxAgeHours int  `json:"maxAgeHours"`
	Keep        int  `json:"keep"`
	Sidebar     bool `json:"sidebar"`
	DryRun      bool `json:"dryRun"`
}

// GCResult summarizes removed/kept state files and optional sidebar cleanup.
type GCResult struct {
	DryRun             bool     `json:"dryRun"`
	StateDir           string   `json:"stateDir"`
	RemovedTasks       int      `json:"removedTasks"`
	RemovedBatches     int      `json:"removedBatches"`
	RemovedLogs        int      `json:"removedLogs"`
	KeptTasks          int      `json:"keptTasks"`
	KeptBatches        int      `json:"keptBatches"`
	RemovedFiles       []string `json:"removedFiles,omitempty"`
	SidebarEnabled     bool     `json:"sidebarEnabled,omitempty"`
	SidebarCandidates  []string `json:"sidebarCandidates,omitempty"`
	SidebarDeleted     []string `json:"sidebarDeleted,omitempty"`
	SidebarMissing     []string `json:"sidebarMissing,omitempty"`
	SidebarSkippedBusy []string `json:"sidebarSkippedBusy,omitempty"`
	SidebarFailed      []string `json:"sidebarFailed,omitempty"`
	SidebarProtected   int      `json:"sidebarProtected,omitempty"`
	SidebarError       string   `json:"sidebarError,omitempty"`
}

// DeleteConversationsResult summarizes one or more batched `delete-conv` helper calls.
type DeleteConversationsResult struct {
	DryRun      bool     `json:"dryRun"`
	Requested   []string `json:"requested,omitempty"`
	Matched     []string `json:"matched,omitempty"`
	Missing     []string `json:"missing,omitempty"`
	Deleted     []string `json:"deleted,omitempty"`
	SkippedBusy []string `json:"skippedBusy,omitempty"`
	Failed      []string `json:"failed,omitempty"`
}

// DeleteConversations safely deletes managed `sidebar.conversation.*` entries in Gemini.app
// via batched `delete-conv` helper calls under the low-priority fair lock.
func (e *Engine) DeleteConversations(ctx context.Context, convIDs []string, dryRun bool) (DeleteConversationsResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	res := DeleteConversationsResult{DryRun: dryRun}

	seen := map[string]struct{}{}
	clean := make([]string, 0, len(convIDs))
	for _, raw := range convIDs {
		cid := strings.TrimSpace(raw)
		if !IsValidSidebarConvID(cid) {
			continue
		}
		if _, dup := seen[cid]; dup {
			continue
		}
		seen[cid] = struct{}{}
		clean = append(clean, cid)
	}
	if len(clean) == 0 {
		return res, nil
	}
	res.Requested = clean

	if err := e.ensureStateDirs(); err != nil {
		return res, err
	}

	matchedSet := map[string]struct{}{}
	missingSet := map[string]struct{}{}
	deletedSet := map[string]struct{}{}
	skippedSet := map[string]struct{}{}
	failedSet := map[string]struct{}{}
	appendUnique := func(dst *[]string, set map[string]struct{}, items []string) {
		for _, item := range items {
			cid := strings.TrimSpace(item)
			if cid == "" {
				continue
			}
			if _, ok := set[cid]; ok {
				continue
			}
			set[cid] = struct{}{}
			*dst = append(*dst, cid)
		}
	}

	syncRemoved := func(removed []string) {
		if dryRun || len(removed) == 0 {
			return
		}
		pool := e.LoadPool()
		poolChanged := false
		nowISO := time.Now().Format("2006-01-02T15:04:05")
		for _, cid := range removed {
			if !IsValidSidebarConvID(cid) {
				continue
			}
			if entry := pool.Conversations[cid]; entry != nil {
				if !(entry.Status == "busy" && PIDAlive(entry.BusyPID)) {
					delete(pool.Conversations, cid)
					poolChanged = true
				}
			}
			e.appendConvLedgerWarn(ConvLedgerEntry{
				ConvID:     cid,
				FinishedAt: nowISO,
				Status:     "deleted",
			}, "gc-sidebar-deleted")
		}
		if poolChanged {
			e.savePoolWarn(pool, "gc-sidebar-prune")
			e.emit(Event{Kind: EventPoolUpdated, Timestamp: time.Now()})
		}
	}

	var partialErrs []string
	for start := 0; start < len(clean); start += deleteConvBatchSize {
		end := start + deleteConvBatchSize
		if end > len(clean) {
			end = len(clean)
		}
		chunk := clean[start:end]
		stopNow, batchErr := func() (bool, error) {
			lease, ok, err := AcquireFairLock(ctx, e.stateDir, "delete-conv", LockPriorityLow, e.dispatchTimeout())
			if err != nil {
				return true, err
			}
			if !ok {
				return true, fmt.Errorf("等待派发锁超时")
			}
			defer lease.Release()

			args := []string{"delete-conv", "--conv-id", strings.Join(chunk, ",")}
			if dryRun {
				args = append(args, "--dry-run")
			}
			code, resp := e.RunHelperJSON(ctx, args, e.helperCallTimeout())
			appendUnique(&res.Matched, matchedSet, resp.Matched)
			appendUnique(&res.Missing, missingSet, resp.Missing)
			appendUnique(&res.Deleted, deletedSet, resp.Deleted)
			appendUnique(&res.SkippedBusy, skippedSet, resp.SkippedBusy)
			appendUnique(&res.Failed, failedSet, resp.Failed)

			if !dryRun {
				batchRemoved := make([]string, 0, len(resp.Deleted)+len(resp.Missing))
				batchRemoved = append(batchRemoved, resp.Deleted...)
				batchRemoved = append(batchRemoved, resp.Missing...)
				syncRemoved(batchRemoved)
			}

			if code != 0 || !resp.OK {
				errMsg := firstNonEmptyStr(resp.Error, resp.Message, fmt.Sprintf("delete-conv 失败（退出码 %d）", code))
				// Partial per-item delete failure (code=14 while Gemini.app is alive) should not abort remaining chunks.
				if code == 14 && len(resp.Failed) > 0 && !resp.Timeout && (resp.GeminiRunning == nil || *resp.GeminiRunning) {
					return false, fmt.Errorf("%s", errMsg)
				}
				return true, fmt.Errorf("%s", errMsg)
			}
			return false, nil
		}()
		if batchErr != nil {
			if stopNow {
				return res, batchErr
			}
			partialErrs = append(partialErrs, batchErr.Error())
		}
	}
	if len(partialErrs) > 0 {
		return res, fmt.Errorf("%s", strings.Join(partialErrs, "; "))
	}

	return res, nil
}

// GC removes terminal task/batch JSON and old logs from the native Dock state
// directory while preserving active tasks and the newest Keep records.
func (e *Engine) GC(opts GCOptions) (GCResult, error) {
	return e.GCContext(context.Background(), opts)
}

// GCContext performs native Dock state GC and, when opts.Sidebar is true,
// three-tier protected Gemini.app sidebar managed-conversation cleanup.
func (e *Engine) GCContext(ctx context.Context, opts GCOptions) (GCResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	maxAge := opts.MaxAgeHours
	if maxAge <= 0 {
		maxAge = 72
	}
	keep := opts.Keep
	if keep < 0 {
		keep = 50
	}
	now := time.Now()
	cutoff := now.Add(-time.Duration(maxAge) * time.Hour)
	res := GCResult{DryRun: opts.DryRun, StateDir: e.StateDir(), RemovedFiles: []string{}}
	if err := os.MkdirAll(e.StateDir(), 0o700); err != nil {
		return res, err
	}

	// Execute sidebar managed-conversation GC BEFORE deleting old tasks/*.json so
	// conversations tracked only in task files are not missed.
	if opts.Sidebar {
		res.SidebarEnabled = true
		candidates, protectedCount := e.selectSidebarGCCandidates(now, cutoff, keep, opts.DryRun)
		res.SidebarProtected = protectedCount
		res.SidebarCandidates = candidates
		if len(candidates) > 0 {
			delRes, delErr := e.DeleteConversations(ctx, candidates, opts.DryRun)
			res.SidebarDeleted = delRes.Deleted
			res.SidebarMissing = delRes.Missing
			res.SidebarSkippedBusy = delRes.SkippedBusy
			res.SidebarFailed = delRes.Failed
			if delErr != nil {
				res.SidebarError = delErr.Error()
			}
		}
	}

	remove := func(path string) {
		res.RemovedFiles = append(res.RemovedFiles, path)
		if !opts.DryRun {
			_ = os.Remove(path)
		}
	}

	// Task JSON files.
	tasksDir := filepath.Join(e.StateDir(), "tasks")
	if entries, err := os.ReadDir(tasksDir); err == nil {
		type item struct {
			path     string
			mtime    time.Time
			st       TaskState
			hasState bool
		}
		var items []item
		active := map[string]bool{}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			path := filepath.Join(tasksDir, ent.Name())
			info, err := ent.Info()
			if err != nil {
				continue
			}
			var st TaskState
			hasState := ReadJSONFile(path, &st)
			items = append(items, item{path: path, mtime: info.ModTime(), st: st, hasState: hasState})
			if hasState && !isTerminalTaskStatus(st.Status) && PIDAlive(st.PID) {
				active[path] = true
			}
		}
		var ledgerIDs map[string]bool
		if !opts.DryRun {
			ledgerIDs = loadConvLedgerIDs(e.StateDir())
		}
		sort.Slice(items, func(i, j int) bool { return items[i].mtime.After(items[j].mtime) })
		for i, it := range items {
			if i < keep || it.mtime.After(cutoff) || active[it.path] {
				res.KeptTasks++
				continue
			}
			if !opts.DryRun && it.hasState {
				cid := strings.TrimSpace(it.st.ConvID)
				if IsValidSidebarConvID(cid) && !ledgerIDs[cid] {
					createdAt := strings.TrimSpace(it.st.StartedAt)
					if createdAt == "" && it.st.StartedTS > 0 {
						createdAt = time.Unix(int64(it.st.StartedTS), 0).Format("2006-01-02T15:04:05")
					}
					if createdAt == "" {
						createdAt = it.mtime.Format("2006-01-02T15:04:05")
					}
					finishedAt := firstNonEmptyStr(it.st.FinishedAt, it.st.AppCheckedAt)
					e.appendConvLedgerWarn(ConvLedgerEntry{
						ConvID:     cid,
						TaskID:     it.st.TaskID,
						Dir:        it.st.Dir,
						Mode:       firstNonEmptyStr(it.st.Mode, "task"),
						CreatedAt:  createdAt,
						FinishedAt: finishedAt,
						Status:     firstNonEmptyStr(it.st.Status, "done"),
						Model:      firstNonEmptyStr(it.st.ActualModel, it.st.Model, it.st.ModelTier),
					}, "gc-backfill-ledger")
					ledgerIDs[cid] = true
				}
			}
			remove(it.path)
			res.RemovedTasks++
		}
	}

	// Batch JSON files.
	batchesDir := filepath.Join(e.StateDir(), "batches")
	if entries, err := os.ReadDir(batchesDir); err == nil {
		type item struct {
			path  string
			mtime time.Time
		}
		var items []item
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			info, err := ent.Info()
			if err != nil {
				continue
			}
			items = append(items, item{path: filepath.Join(batchesDir, ent.Name()), mtime: info.ModTime()})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].mtime.After(items[j].mtime) })
		for i, it := range items {
			if i < keep || it.mtime.After(cutoff) {
				res.KeptBatches++
				continue
			}
			remove(it.path)
			res.RemovedBatches++
		}
	}

	// Old logs.
	logsDir := filepath.Join(e.StateDir(), "logs")
	if entries, err := os.ReadDir(logsDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			info, err := ent.Info()
			if err != nil || info.ModTime().After(cutoff) {
				continue
			}
			remove(filepath.Join(logsDir, ent.Name()))
			res.RemovedLogs++
		}
	}
	return res, nil
}

// selectSidebarGCCandidates computes deletable sidebar conversation IDs using
// three-tier lifecycle protection:
//  1. Active non-terminal tasks with live PIDs;
//  2. Active warm-pool slots: live busy slots, reserved hot-window slots, and up to
//     maxIdlePerMount() healthiest idle slots per canonical mount_dir;
//  3. Retention policy: newest `keep` managed conversations and any conversation active after `cutoff`.
func (e *Engine) selectSidebarGCCandidates(now, cutoff time.Time, keep int, _ bool) (candidates []string, protectedCount int) {
	managed := LoadManagedConvs(e.StateDir())
	if len(managed) == 0 {
		return nil, 0
	}

	protected := map[string]bool{}

	// Layer 1: active tasks with alive PIDs.
	tasksDir := filepath.Join(e.StateDir(), "tasks")
	if entries, err := os.ReadDir(tasksDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			var st TaskState
			if ReadJSONFile(filepath.Join(tasksDir, ent.Name()), &st) && !isTerminalTaskStatus(st.Status) && PIDAlive(st.PID) {
				if cid := strings.TrimSpace(st.ConvID); IsValidSidebarConvID(cid) {
					protected[cid] = true
				}
			}
		}
	}

	// Layer 2: pool busy / reserved / healthiest idle slots per mount_dir.
	// Keep this computation strictly read-only (reap dead leases in memory only without
	// calling SavePool outside dispatch.lock) to avoid lost-update races on conv_pool.json.
	pool := e.LoadPool()
	ReapDeadPoolLeases(pool)
	nowTS := float64(now.UnixNano()) / 1e9
	idleLimit := e.maxIdlePerMount()
	if idleLimit < MinIdleConvsPerMount {
		idleLimit = MinIdleConvsPerMount
	}

	type idleCand struct {
		healthRank int
		negLastTS  float64
		turns      int
		cid        string
	}
	byMount := map[string][]idleCand{}
	for cid, entry := range pool.Conversations {
		if entry == nil || !IsValidSidebarConvID(cid) {
			continue
		}
		if entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			protected[cid] = true
			continue
		}
		if entry.ReservedUntil > nowTS {
			protected[cid] = true
			continue
		}
		healthy := (entry.LastDone == nil || *entry.LastDone) && (entry.LastOutcome == "" || entry.LastOutcome == "done")
		if !healthy {
			continue
		}
		mountKey := ""
		if entry.MountDir != "" {
			mountKey = CanonicalPath(entry.MountDir)
		}
		byMount[mountKey] = append(byMount[mountKey], idleCand{
			healthRank: 0,
			negLastTS:  -entry.LastUsedTS,
			turns:      entry.Turns,
			cid:        cid,
		})
	}
	for _, list := range byMount {
		sort.Slice(list, func(i, j int) bool {
			if list[i].healthRank != list[j].healthRank {
				return list[i].healthRank < list[j].healthRank
			}
			if list[i].negLastTS != list[j].negLastTS {
				return list[i].negLastTS < list[j].negLastTS
			}
			if list[i].turns != list[j].turns {
				return list[i].turns < list[j].turns
			}
			return list[i].cid < list[j].cid
		})
		limit := idleLimit
		if len(list) < limit {
			limit = len(list)
		}
		for _, keepSlot := range list[:limit] {
			protected[keepSlot.cid] = true
		}
	}

	// Layer 3: filter managed whitelist (Owned && !Deleted), then retain newest `keep` and `LastActive > cutoff`.
	var unprotected []ManagedConvRecord
	for cid, rec := range managed {
		if !rec.Owned || rec.Deleted || !IsValidSidebarConvID(cid) {
			continue
		}
		if protected[cid] {
			protectedCount++
			continue
		}
		unprotected = append(unprotected, rec)
	}

	sort.Slice(unprotected, func(i, j int) bool {
		if !unprotected[i].LastActive.Equal(unprotected[j].LastActive) {
			return unprotected[i].LastActive.After(unprotected[j].LastActive)
		}
		return unprotected[i].ConvID < unprotected[j].ConvID
	})

	for i, rec := range unprotected {
		if i < keep || rec.LastActive.After(cutoff) {
			protectedCount++
			continue
		}
		candidates = append(candidates, rec.ConvID)
	}
	return candidates, protectedCount
}

func (r GCResult) String() string {
	mode := "applied"
	if r.DryRun {
		mode = "dry-run"
	}
	base := fmt.Sprintf("gc %s: removed tasks=%d batches=%d logs=%d (kept tasks=%d batches=%d) dir=%s",
		mode, r.RemovedTasks, r.RemovedBatches, r.RemovedLogs, r.KeptTasks, r.KeptBatches, r.StateDir)
	if !r.SidebarEnabled {
		return base
	}
	sidebar := fmt.Sprintf(" | sidebar: candidates=%d deleted=%d missing=%d busy=%d failed=%d protected=%d",
		len(r.SidebarCandidates), len(r.SidebarDeleted), len(r.SidebarMissing),
		len(r.SidebarSkippedBusy), len(r.SidebarFailed), r.SidebarProtected)
	if r.SidebarError != "" {
		sidebar += fmt.Sprintf(" error=%q", r.SidebarError)
	}
	return base + sidebar
}
