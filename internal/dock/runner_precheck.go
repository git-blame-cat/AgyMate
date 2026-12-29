package dock

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

func (e *Engine) dispatchNewConversationLocked(
	ctx context.Context,
	projectDir, mountDir, prompt, taskID string,
	myPID int,
	extraExcluded map[string]struct{},
	allowOpenPanel bool,
	convTitle, appTag string,
	opts RunOptions,
) (int, HelperResponse, string) {
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "dispatch-new", LockPriorityHigh, e.dispatchTimeout())
	if err != nil || !ok {
		return ExitMountOrPoolFailed, HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: "等待派发锁超时"}, ""
	}
	defer lease.Release()

	pool := e.LoadPool()
	if ReapDeadPoolLeases(pool) {
		e.savePoolWarn(pool, "precheck-reap-dead-leases")
	}
	exclSet := map[string]struct{}{}
	for cid := range pool.Conversations {
		exclSet[cid] = struct{}{}
	}
	for cid := range extraExcluded {
		exclSet[cid] = struct{}{}
	}
	allExcluded := make([]string, 0, len(exclSet))
	for cid := range exclSet {
		allExcluded = append(allExcluded, cid)
	}
	sort.Strings(allExcluded)

	helperArgs := []string{"dispatch", "--dir", projectDir, "--prompt", prompt, "--skip-post-wait"}
	if mountDir != "" {
		helperArgs = append(helperArgs, "--mount-dir", mountDir)
	}
	helperArgs = appendRunHelperOptions(helperArgs, opts)
	for _, cid := range allExcluded {
		helperArgs = append(helperArgs, "--exclude-conv", cid)
	}
	helperArgs = append(helperArgs, "--allow-folder-menu")
	if allowOpenPanel {
		helperArgs = append(helperArgs, "--allow-open-panel")
	}

	code, resp := e.RunHelperJSON(ctx, helperArgs, e.helperCallTimeout())
	newCID := ""
	if code == 0 && resp.OK {
		newCID = strings.TrimSpace(resp.ConvID)
		actualMount := CanonicalPath(firstNonEmptyStr(resp.MountDir, mountDir, projectDir))
		if newCID != "" {
			prevTurns := 0
			if prev := pool.Conversations[newCID]; prev != nil {
				prevTurns = prev.Turns
			}
			falseVal := false
			pool.Conversations[newCID] = &PoolEntry{
				MountDir:    actualMount,
				Status:      "busy",
				BusyPID:     myPID,
				TaskID:      taskID,
				Turns:       prevTurns + 1,
				LastUsedTS:  float64(time.Now().UnixNano()) / 1e9,
				LastDone:    &falseVal,
				LastOutcome: "running",
				ConvTitle:   convTitle,
				AppTag:      appTag,
			}
			e.savePoolWarn(pool, "precheck-reuse-lease")
			if convTitle != "" {
				e.renameConversationBestEffort(ctx, newCID, convTitle)
			}
		}
	}
	return code, resp, newCID
}

func backupProbeSchedule(windowSec float64) []float64 {
	if windowSec <= 0 {
		return nil
	}
	if math.Abs(windowSec-BackupCheckWindowSec) < 1e-6 {
		return []float64{5.0, 18.0, 40.0}
	}
	ratios := []float64{5.0 / BackupCheckWindowSec, 18.0 / BackupCheckWindowSec, 40.0 / BackupCheckWindowSec}
	out := make([]float64, 0, len(ratios))
	for _, r := range ratios {
		out = append(out, windowSec*r)
	}
	return out
}

func shouldSkipConvStatusForLocalActivity(nowTS, lastLocalActivityTS, activeWindowSec float64, appState string) bool {
	if appState == "needs_attention" || lastLocalActivityTS <= 0 || activeWindowSec <= 0 {
		return false
	}
	return (nowTS - lastLocalActivityTS) <= activeWindowSec
}

func (e *Engine) precheckCandidates(ctx context.Context, prefCandidates []string, dispatchDeadline time.Time) (map[string]struct{}, error) {
	bad, _, err := e.precheckCandidatesWithMeta(ctx, prefCandidates, dispatchDeadline)
	return bad, err
}

func (e *Engine) precheckCandidatesWithMeta(ctx context.Context, prefCandidates []string, dispatchDeadline time.Time) (map[string]struct{}, bool, error) {
	precheckedBad := map[string]struct{}{}
	if len(prefCandidates) == 0 {
		return precheckedBad, false, nil
	}
	checkList := prefCandidates
	if len(checkList) > MaxLiveConvChecks {
		checkList = checkList[:MaxLiveConvChecks]
	}

	// Fast path: when >1 candidate, query all up to MaxLiveConvChecks in ONE conv-status-batch call under ONE short lock.
	if len(checkList) > 1 {
		rem := time.Until(dispatchDeadline)
		if rem <= 0 {
			return precheckedBad, false, nil
		}
		chkTimeout := e.helperConvStatusTimeout()
		if rem < chkTimeout {
			chkTimeout = rem
		}
		leaseBatch, lockedBatch, lerrBatch := AcquireFairLock(ctx, e.stateDir, "precheck-conv-status", LockPriorityLow, rem)
		if lerrBatch != nil {
			return nil, false, lerrBatch
		}
		if !lockedBatch {
			return precheckedBad, false, nil
		}
		batchCode, batchResp := e.RunHelperJSON(ctx, []string{"conv-status-batch", "--conv-id", strings.Join(checkList, ",")}, chkTimeout)
		if !batchResp.Timeout && batchCode == 0 && batchResp.OK && len(batchResp.Conversations) > 0 {
			needsAttnIDs := make([]string, 0)
			for _, cid := range checkList {
				st, exists := batchResp.Conversations[cid]
				switch {
				case !exists || !st.ConvFound:
					precheckedBad[cid] = struct{}{}
					e.logf("跳过候选复用会话 %s：侧边栏未找到该会话（batch）。", cid)
				case st.NeedsAttention:
					precheckedBad[cid] = struct{}{}
					needsAttnIDs = append(needsAttnIDs, cid)
					e.logf("跳过候选复用会话 %s：实时状态为「需要注意」(等人确认)。", cid)
				case st.InProgress:
					precheckedBad[cid] = struct{}{}
					e.logf("跳过候选复用会话 %s：实时状态仍为「进行中」。", cid)
				}
			}
			if len(needsAttnIDs) > 0 {
				pNow := e.LoadPool()
				changed := false
				fVal := false
				for _, cid := range needsAttnIDs {
					if entry := pNow.Conversations[cid]; entry != nil {
						entry.LastDone = &fVal
						entry.LastOutcome = "needs_attention"
						changed = true
					}
				}
				if changed {
					e.savePoolWarn(pNow, "precheck-batch-unhealthy")
				}
			}
			leaseBatch.Release()
			return precheckedBad, true, nil
		}
		leaseBatch.Release()
		e.logf("批量 precheck conv-status-batch 失败（code=%d：%s），回退逐条 conv-status 检查。",
			batchCode, firstNonEmptyStr(batchResp.Error, "empty conversations"))
	}

	// Single-candidate path or fallback when batch fails.
	foundHealthy := false
	for _, cid := range checkList {
		if foundHealthy {
			break
		}
		rem := time.Until(dispatchDeadline)
		if rem <= 0 {
			break
		}
		chkTimeout := e.helperConvStatusTimeout()
		if rem < chkTimeout {
			chkTimeout = rem
		}
		leaseChk, lockedChk, lerrChk := AcquireFairLock(ctx, e.stateDir, "precheck-conv-status", LockPriorityLow, rem)
		if lerrChk != nil {
			return nil, false, lerrChk
		}
		if !lockedChk {
			break
		}
		chkCode, chkData := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", cid}, chkTimeout)
		switch {
		case chkData.Timeout:
			precheckedBad[cid] = struct{}{}
			e.logf("跳过候选复用会话 %s：实时 conv-status 查询超时。", cid)
		case chkCode == 0 && chkData.OK && chkData.ConvFound:
			if chkData.NeedsAttention {
				precheckedBad[cid] = struct{}{}
				pNow := e.LoadPool()
				if entry := pNow.Conversations[cid]; entry != nil {
					fVal := false
					entry.LastDone = &fVal
					entry.LastOutcome = "needs_attention"
					e.savePoolWarn(pNow, "precheck-needs-attention")
				}
				e.logf("跳过候选复用会话 %s：实时状态为「需要注意」(等人确认)。", cid)
			} else if chkData.InProgress {
				precheckedBad[cid] = struct{}{}
				e.logf("跳过候选复用会话 %s：实时状态仍为「进行中」。", cid)
			} else {
				foundHealthy = true
			}
		case chkCode == 0 && chkData.OK && !chkData.ConvFound:
			precheckedBad[cid] = struct{}{}
			e.logf("跳过候选复用会话 %s：侧边栏未找到该会话。", cid)
		default:
			precheckedBad[cid] = struct{}{}
			e.logf("跳过候选复用会话 %s：实时 conv-status 失败（code=%d：%s）。", cid, chkCode, firstNonEmptyStr(chkData.Error, "helper error"))
		}
		leaseChk.Release()
	}
	return precheckedBad, false, nil
}

func (e *Engine) handlePreStartCancel(stateFile string, state *TaskState, queuedTime time.Time, err error) RunResult {
	rc := ExitMountOrPoolFailed
	el := round2(time.Since(queuedTime).Seconds())
	state.Status = "failed"
	state.AppState = "failed"
	state.AppCheckedAt = time.Now().Format("2006-01-02T15:04:05")
	state.FinishedAt = state.AppCheckedAt
	state.ExitCode = &rc
	state.Error = fmt.Sprintf("派发未开工前中断（%v），退出 13 供上层重试或回落", err)
	state.ElapsedSec = &el
	saveTaskState(stateFile, state)
	e.emit(Event{Kind: EventTaskCancelled, Timestamp: time.Now(), TaskID: state.TaskID, Dir: state.Dir, Message: state.Error, ExitCode: rc})
	return RunResult{ExitCode: rc, TaskID: state.TaskID, ResultPath: state.ResultPath, Status: "failed", AppState: "failed", Error: state.Error, ElapsedSec: el, StateFile: stateFile}
}
