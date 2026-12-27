package dock

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func readLockHoldEntries(t *testing.T, stateDir string) []LockHoldEntry {
	t.Helper()
	path := filepath.Join(stateDir, "lock_hold.jsonl")
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("open lock_hold.jsonl: %v", err)
	}
	defer f.Close()
	var out []LockHoldEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e LockHoldEntry
		if err := json.Unmarshal([]byte(line), &e); err == nil {
			out = append(out, e)
		}
	}
	return out
}

func TestLockPriorityDispatchPreemptsPatrol(t *testing.T) {
	stateDir := t.TempDir()

	// Hold dispatch.lock while queuing a low-priority patrol waiter first, then a high-priority dispatch waiter.
	holder, ok, err := AcquireFairLock(context.Background(), stateDir, "holder", LockPriorityHigh, 2*time.Second)
	if err != nil || !ok {
		t.Fatalf("failed to acquire initial holder lock: ok=%v err=%v", ok, err)
	}

	var orderMu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	wg.Add(2)

	// Enqueue Low priority patrol FIRST.
	go func() {
		defer wg.Done()
		lease, ok, err := AcquireFairLock(context.Background(), stateDir, "conv-status", LockPriorityLow, 5*time.Second)
		if err != nil || !ok {
			t.Errorf("low-priority conv-status failed: ok=%v err=%v", ok, err)
			return
		}
		orderMu.Lock()
		order = append(order, "conv-status")
		orderMu.Unlock()
		time.Sleep(15 * time.Millisecond)
		lease.Release()
	}()

	// Give low-priority waiter time to write its ticket first.
	time.Sleep(40 * time.Millisecond)

	// Enqueue High priority dispatch SECOND (later timestamp, must still preempt Low).
	go func() {
		defer wg.Done()
		lease, ok, err := AcquireFairLock(context.Background(), stateDir, "dispatch", LockPriorityHigh, 5*time.Second)
		if err != nil || !ok {
			t.Errorf("high-priority dispatch failed: ok=%v err=%v", ok, err)
			return
		}
		orderMu.Lock()
		order = append(order, "dispatch")
		orderMu.Unlock()
		time.Sleep(15 * time.Millisecond)
		lease.Release()
	}()

	// Let both tickets settle in lock_queue before releasing the holder.
	time.Sleep(60 * time.Millisecond)
	holder.Release()
	wg.Wait()

	if len(order) != 2 || order[0] != "dispatch" || order[1] != "conv-status" {
		t.Fatalf("expected high-priority dispatch to preempt low-priority conv-status, got order=%v", order)
	}
}

func TestActionLockPrioritiesAndNonBlockingDismissBackup(t *testing.T) {
	stateDir := t.TempDir()
	projDir := t.TempDir()
	canonProj := CanonicalPath(projDir)

	helperBin := writeFakeHelper(t, `
cmd="$1"
case "$cmd" in
  resolve-mount)
    echo '{"ok":true,"code":0,"folder_mode":"exact","mount_dir":"`+canonProj+`"}'
    exit 0
    ;;
  dispatch)
    latest=$(ls -1dt "`+canonProj+`/.gemini-task/"* 2>/dev/null | head -n 1)
    if [ -n "$latest" ]; then
      printf "ok\nDONE\n" > "$latest/result.md"
    fi
    echo '{"ok":true,"code":0,"conv_id":"conv-prio-1","mount_dir":"`+canonProj+`","folder_mode":"exact","dispatch_mode":"reuse"}'
    exit 0
    ;;
  conv-status)
    echo '{"ok":true,"code":0,"conv_id":"conv-prio-1","conv_found":true,"in_progress":false,"needs_attention":false}'
    exit 0
    ;;
  continue-conv)
    echo '{"ok":true,"code":0,"conv_id":"conv-prio-1","continued":true}'
    exit 0
    ;;
  dismiss-backup-prompt)
    echo '{"ok":true,"code":0,"backup_skipped":false}'
    exit 0
    ;;
  read-conv-reply)
    echo '{"ok":true,"code":0,"reply_text":"hello"}'
    exit 0
    ;;
  download-conv-media)
    echo '{"ok":true,"code":0,"downloaded_files":["`+canonProj+`/out.png"]}'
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

	// Non-blocking DismissBackupPrompt must fail immediately (wait=0) when lock is held.
	holder, ok, err := AcquireFairLock(context.Background(), stateDir, "test-holder", LockPriorityHigh, time.Second)
	if err != nil || !ok {
		t.Fatalf("acquire holder: ok=%v err=%v", ok, err)
	}
	t0 := time.Now()
	skipped, resp := eng.DismissBackupPrompt(context.Background(), true)
	elapsed := time.Since(t0)
	holder.Release()
	if skipped || !resp.LockBusy {
		t.Fatalf("expected non-blocking DismissBackupPrompt to report LockBusy, got skipped=%v resp=%+v", skipped, resp)
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("non-blocking DismissBackupPrompt blocked for %v", elapsed)
	}

	// Exercise foreground and patrol locked calls to verify recorded priorities in lock_hold.jsonl.
	eng.DismissBackupPrompt(context.Background(), true)
	eng.TryCheckConvStatus(context.Background(), "conv-prio-1", false)
	eng.ContinueConvLocked(context.Background(), "conv-prio-1", canonProj, "continue")
	eng.SteerConvLocked(context.Background(), "conv-prio-1", canonProj, "steer")
	eng.RunChat(context.Background(), ChatOptions{Dir: projDir, BriefText: "hi", TimeoutMin: 1})
	eng.RunMedia(context.Background(), MediaOptions{Kind: "image", Prompt: "cat", OutDir: t.TempDir(), Dir: projDir, TimeoutMin: 1})
	res := eng.Run(context.Background(), RunOptions{Dir: projDir, BriefText: "task", TimeoutMin: 1})
	if res.ExitCode != ExitOK {
		t.Fatalf("expected ExitOK, got %d (%s)", res.ExitCode, res.Error)
	}

	entries := readLockHoldEntries(t, stateDir)
	gotPrio := map[string]int{}
	for _, e := range entries {
		gotPrio[e.Action] = e.Priority
	}

	wantHigh := []string{"dispatch", "continue-conv", "steer-conv", "dispatch-chat", "dispatch-media", "release-lease"}
	for _, act := range wantHigh {
		p, exists := gotPrio[act]
		if !exists {
			t.Errorf("expected lock_hold entry for high-priority action %q", act)
			continue
		}
		if p != LockPriorityHigh {
			t.Errorf("action %q recorded priority=%d, want LockPriorityHigh(%d)", act, p, LockPriorityHigh)
		}
	}

	wantLow := []string{"conv-status", "dismiss-backup", "pool-read"}
	for _, act := range wantLow {
		p, exists := gotPrio[act]
		if !exists {
			t.Errorf("expected lock_hold entry for low-priority action %q", act)
			continue
		}
		if p != LockPriorityLow {
			t.Errorf("action %q recorded priority=%d, want LockPriorityLow(%d)", act, p, LockPriorityLow)
		}
	}
}

func TestDismissBackupStopsAfter45sWindow(t *testing.T) {
	// Verify default 45s schedule has at most 3 probes within 45s.
	sched := backupProbeSchedule(BackupCheckWindowSec)
	if len(sched) != MaxBackupCheckProbes {
		t.Fatalf("expected %d backup probes in 45s window, got %v", MaxBackupCheckProbes, sched)
	}
	for i, off := range sched {
		if off <= 0 || off > BackupCheckWindowSec {
			t.Fatalf("probe[%d]=%.2f outside (0, %.1f]", i, off, BackupCheckWindowSec)
		}
		if i > 0 && off <= sched[i-1] {
			t.Fatalf("probe offsets not strictly increasing: %v", sched)
		}
	}

	// End-to-end run: compress the 45s window to 0.35s, let task run ~1.0s, confirm probes stop after window.
	t.Setenv("GEMINI_APP_RUN_BACKUP_WINDOW_SEC", "0.35")
	t.Setenv("GEMINI_APP_RUN_CONTINUE_CHECK_SEC", "60")

	stateDir := t.TempDir()
	projDir := t.TempDir()
	canonProj := CanonicalPath(projDir)
	logFile := filepath.Join(t.TempDir(), "backup_calls.log")

	helperBin := writeFakeHelper(t, `
cmd="$1"
case "$cmd" in
  resolve-mount)
    echo '{"ok":true,"code":0,"folder_mode":"exact","mount_dir":"`+canonProj+`"}'
    exit 0
    ;;
  dispatch)
    echo '{"ok":true,"code":0,"conv_id":"conv-bak-1","mount_dir":"`+canonProj+`","folder_mode":"exact","dispatch_mode":"reuse"}'
    exit 0
    ;;
  dismiss-backup-prompt)
    date +%s >> "`+logFile+`"
    echo '{"ok":true,"code":0,"backup_skipped":false}'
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

	// Finish the task well after the 0.35s backup window (~1.0s).
	doneCh := make(chan RunResult, 1)
	go func() {
		doneCh <- eng.Run(context.Background(), RunOptions{
			Dir:        projDir,
			BriefText:  "backup window test",
			TimeoutMin: 1,
			PollSec:    0.1,
		})
	}()

	time.Sleep(1050 * time.Millisecond)
	matches, _ := filepath.Glob(filepath.Join(canonProj, ".gemini-task", "*", "brief.md"))
	if len(matches) == 0 {
		t.Fatalf("expected task dir created under %s/.gemini-task", canonProj)
	}
	resPath := filepath.Join(filepath.Dir(matches[0]), "result.md")
	if err := os.WriteFile(resPath, []byte("done\nDONE\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := <-doneCh
	if res.ExitCode != ExitOK {
		t.Fatalf("expected ExitOK, got %d (%s)", res.ExitCode, res.Error)
	}

	raw, _ := os.ReadFile(logFile)
	lines := nonEmptyLines(string(raw))
	if len(lines) == 0 || len(lines) > MaxBackupCheckProbes {
		t.Fatalf("expected 1..%d dismiss-backup calls within window, got %d", MaxBackupCheckProbes, len(lines))
	}
}

func TestActiveLocalFileSkipsConvStatusLock(t *testing.T) {
	// Direct helper checks.
	if shouldSkipConvStatusForLocalActivity(100, 0, ActiveLocalSkipWindowSec, "working") {
		t.Fatalf("should NOT skip when no post-dispatch local activity has occurred")
	}
	if !shouldSkipConvStatusForLocalActivity(100, 30, ActiveLocalSkipWindowSec, "working") {
		t.Fatalf("should skip when local activity moved 70s ago (<=90s) and working")
	}
	if shouldSkipConvStatusForLocalActivity(100, 30, ActiveLocalSkipWindowSec, "needs_attention") {
		t.Fatalf("should NOT skip when appState is needs_attention")
	}
	if shouldSkipConvStatusForLocalActivity(200, 100, ActiveLocalSkipWindowSec, "working") {
		t.Fatalf("should NOT skip when silent 100s (>90s)")
	}

	// End-to-end test: while result.md grows within activeSkipWindow, conv-status must NOT be called;
	// after going silent > activeSkipWindow, conv-status fallback MUST run.
	t.Setenv("GEMINI_APP_RUN_CONTINUE_CHECK_SEC", "0.2")
	t.Setenv("GEMINI_APP_RUN_ACTIVE_SKIP_SEC", "0.7")
	t.Setenv("GEMINI_APP_RUN_BACKUP_WINDOW_SEC", "0.1")

	stateDir := t.TempDir()
	projDir := t.TempDir()
	canonProj := CanonicalPath(projDir)
	statusLog := filepath.Join(t.TempDir(), "conv_status_calls.log")

	helperBin := writeFakeHelper(t, `
cmd="$1"
case "$cmd" in
  resolve-mount)
    echo '{"ok":true,"code":0,"folder_mode":"exact","mount_dir":"`+canonProj+`"}'
    exit 0
    ;;
  dispatch)
    echo '{"ok":true,"code":0,"conv_id":"conv-active-1","mount_dir":"`+canonProj+`","folder_mode":"exact","dispatch_mode":"reuse"}'
    exit 0
    ;;
  conv-status)
    echo "call" >> "`+statusLog+`"
    echo '{"ok":true,"code":0,"conv_id":"conv-active-1","conv_found":true,"in_progress":true,"needs_attention":false}'
    exit 0
    ;;
  dismiss-backup-prompt)
    echo '{"ok":true,"code":0,"backup_skipped":false}'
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

	doneCh := make(chan RunResult, 1)
	go func() {
		doneCh <- eng.Run(context.Background(), RunOptions{
			Dir:        projDir,
			BriefText:  "active skip test",
			TimeoutMin: 1,
			PollSec:    0.1,
		})
	}()

	// Wait until dispatch completes (.alive created), then continuously grow result.md so local activity stays fresh.
	var taskDir string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob(filepath.Join(canonProj, ".gemini-task", "*", AliveFilename))
		if len(matches) > 0 {
			taskDir = filepath.Dir(matches[0])
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if taskDir == "" {
		t.Fatalf("task dir (.alive) was not created in time")
	}
	resPath := filepath.Join(taskDir, "result.md")

	// Write partial updates over ~0.65s (covering 3 patrol ticks at 0.2s each).
	_ = os.WriteFile(resPath, []byte("step 1\n"), 0o600)
	time.Sleep(220 * time.Millisecond)
	_ = os.WriteFile(resPath, []byte("step 1\nstep 2\n"), 0o600)
	time.Sleep(220 * time.Millisecond)
	_ = os.WriteFile(resPath, []byte("step 1\nstep 2\nstep 3\n"), 0o600)
	time.Sleep(220 * time.Millisecond)

	rawDuringActive, _ := os.ReadFile(statusLog)
	if calls := len(nonEmptyLines(string(rawDuringActive))); calls != 0 {
		t.Fatalf("expected 0 conv-status AX calls while local files actively moving, got %d", calls)
	}

	// Now go silent longer than activeSkipWindow (0.7s) + patrol interval (0.2s) so fallback triggers.
	fallbackDeadline := time.Now().Add(2500 * time.Millisecond)
	sawFallback := false
	for time.Now().Before(fallbackDeadline) {
		rawAfterSilent, _ := os.ReadFile(statusLog)
		if len(nonEmptyLines(string(rawAfterSilent))) > 0 {
			sawFallback = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sawFallback {
		t.Fatalf("expected conv-status AX fallback after task went silent > activeSkipWindow")
	}

	// Finish cleanly.
	_ = os.WriteFile(resPath, []byte("step 1\nstep 2\nstep 3\nDONE\n"), 0o600)
	res := <-doneCh
	if res.ExitCode != ExitOK {
		t.Fatalf("expected ExitOK, got %d (%s)", res.ExitCode, res.Error)
	}
}

func TestPrecheckCandidatesBatchAndFallback(t *testing.T) {
	t.Run("batch_single_lock_and_pool_update", func(t *testing.T) {
		stateDir := t.TempDir()
		callLog := filepath.Join(t.TempDir(), "calls.log")

		helperBin := writeFakeHelper(t, `
echo "$*" >> "`+callLog+`"
cmd="$1"
case "$cmd" in
  conv-status-batch)
    echo '{"ok":true,"code":0,"gemini_running":true,"step_timings_ms":{"sidebar_scan_ms":12.3},"conversations":{"c1":{"conv_found":true,"in_progress":false,"needs_attention":true,"sidebar_desc":"needs attn"},"c2":{"conv_found":true,"in_progress":true,"needs_attention":false,"sidebar_desc":"running"},"c3":{"conv_found":true,"in_progress":false,"needs_attention":false,"sidebar_desc":"idle"}}}'
    exit 0
    ;;
  *)
    echo '{"ok":false,"code":2,"error":"unexpected single call"}'
    exit 2
    ;;
esac
`)

		eng := NewEngine(EngineConfig{
			StateDir:           stateDir,
			HelperBin:          helperBin,
			DisableAutoRestart: true,
			LogFunc:            func(string, ...any) {},
		})
		tVal := true
		_ = eng.SavePool(&PoolState{
			Conversations: map[string]*PoolEntry{
				"c1": {MountDir: "/tmp/m", Status: "idle", LastDone: &tVal, LastOutcome: "done"},
				"c2": {MountDir: "/tmp/m", Status: "idle", LastDone: &tVal, LastOutcome: "done"},
				"c3": {MountDir: "/tmp/m", Status: "idle", LastDone: &tVal, LastOutcome: "done"},
				"c4": {MountDir: "/tmp/m", Status: "idle", LastDone: &tVal, LastOutcome: "done"},
			},
		})

		bad, err := eng.precheckCandidates(context.Background(), []string{"c1", "c2", "c3", "c4"}, time.Now().Add(10*time.Second))
		if err != nil {
			t.Fatalf("precheckCandidates error: %v", err)
		}
		if _, ok := bad["c1"]; !ok {
			t.Fatalf("expected c1 (needs_attention) in precheckedBad: %v", bad)
		}
		if _, ok := bad["c2"]; !ok {
			t.Fatalf("expected c2 (in_progress) in precheckedBad: %v", bad)
		}
		if _, ok := bad["c3"]; ok {
			t.Fatalf("expected healthy c3 NOT in precheckedBad: %v", bad)
		}

		raw, _ := os.ReadFile(callLog)
		calls := nonEmptyLines(string(raw))
		if len(calls) != 1 || calls[0] != "conv-status-batch --conv-id c1,c2,c3" {
			t.Fatalf("expected single batch call for top %d candidates, got %v", MaxLiveConvChecks, calls)
		}

		// Verify only ONE precheck-conv-status lock acquisition at LockPriorityLow.
		lockEntries := readLockHoldEntries(t, stateDir)
		precheckLocks := 0
		for _, le := range lockEntries {
			if le.Action == "precheck-conv-status" {
				precheckLocks++
				if le.Priority != LockPriorityLow {
					t.Fatalf("expected precheck-conv-status at LockPriorityLow, got %d", le.Priority)
				}
			}
		}
		if precheckLocks != 1 {
			t.Fatalf("expected exactly 1 precheck lock acquisition, got %d", precheckLocks)
		}

		// Verify pool entry c1 was marked needs_attention.
		poolAfter := eng.LoadPool()
		if poolAfter.Conversations["c1"] == nil || poolAfter.Conversations["c1"].LastOutcome != "needs_attention" {
			t.Fatalf("expected c1 marked needs_attention in pool, got %+v", poolAfter.Conversations["c1"])
		}
	})

	t.Run("batch_failure_falls_back_to_single", func(t *testing.T) {
		stateDir := t.TempDir()
		callLog := filepath.Join(t.TempDir(), "calls.log")

		helperBin := writeFakeHelper(t, `
echo "$*" >> "`+callLog+`"
cmd="$1"
case "$cmd" in
  conv-status-batch)
    echo '{"ok":false,"code":2,"error":"unsupported"}'
    exit 2
    ;;
  conv-status)
    if [ "$3" = "c1" ]; then
      echo '{"ok":true,"code":0,"conv_id":"c1","conv_found":true,"in_progress":true,"needs_attention":false}'
    else
      echo '{"ok":true,"code":0,"conv_id":"c2","conv_found":true,"in_progress":false,"needs_attention":false}'
    fi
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

		bad, err := eng.precheckCandidates(context.Background(), []string{"c1", "c2", "c3"}, time.Now().Add(10*time.Second))
		if err != nil {
			t.Fatalf("precheckCandidates fallback error: %v", err)
		}
		if _, ok := bad["c1"]; !ok {
			t.Fatalf("expected c1 in bad set: %v", bad)
		}
		if _, ok := bad["c2"]; ok {
			t.Fatalf("expected healthy c2 NOT in bad set: %v", bad)
		}

		raw, _ := os.ReadFile(callLog)
		calls := nonEmptyLines(string(raw))
		if len(calls) != 3 || !strings.HasPrefix(calls[0], "conv-status-batch") || calls[1] != "conv-status --conv-id c1" || calls[2] != "conv-status --conv-id c2" {
			t.Fatalf("unexpected fallback call sequence: %v", calls)
		}
	})

	t.Run("single_candidate_skips_batch", func(t *testing.T) {
		stateDir := t.TempDir()
		callLog := filepath.Join(t.TempDir(), "calls.log")

		helperBin := writeFakeHelper(t, `
echo "$*" >> "`+callLog+`"
echo '{"ok":true,"code":0,"conv_id":"c1","conv_found":true,"in_progress":false,"needs_attention":false}'
exit 0
`)

		eng := NewEngine(EngineConfig{
			StateDir:           stateDir,
			HelperBin:          helperBin,
			DisableAutoRestart: true,
			LogFunc:            func(string, ...any) {},
		})

		bad, err := eng.precheckCandidates(context.Background(), []string{"c1"}, time.Now().Add(10*time.Second))
		if err != nil || len(bad) != 0 {
			t.Fatalf("unexpected result for healthy single candidate: bad=%v err=%v", bad, err)
		}
		raw, _ := os.ReadFile(callLog)
		calls := nonEmptyLines(string(raw))
		if len(calls) != 1 || calls[0] != "conv-status --conv-id c1" {
			t.Fatalf("expected single conv-status call, got %v", calls)
		}
	})
}

func TestFastLocalResultDoneDetection(t *testing.T) {
	if DefaultPollSec > 0.5 || MaxLocalResultPollSec > 0.5 {
		t.Fatalf("expected DefaultPollSec(%.2f) and MaxLocalResultPollSec(%.2f) <= 0.5s", DefaultPollSec, MaxLocalResultPollSec)
	}

	t.Setenv("GEMINI_APP_RUN_CONTINUE_CHECK_SEC", "60")
	t.Setenv("GEMINI_APP_RUN_BACKUP_WINDOW_SEC", "60")

	stateDir := t.TempDir()
	projDir := t.TempDir()
	canonProj := CanonicalPath(projDir)

	helperBin := writeFakeHelper(t, `
cmd="$1"
case "$cmd" in
  resolve-mount)
    echo '{"ok":true,"code":0,"folder_mode":"exact","mount_dir":"`+canonProj+`"}'
    exit 0
    ;;
  dispatch)
    echo '{"ok":true,"code":0,"conv_id":"conv-fast-done","mount_dir":"`+canonProj+`","folder_mode":"exact","dispatch_mode":"reuse"}'
    exit 0
    ;;
  *)
    echo '{"ok":false,"code":2,"error":"no AX poll expected"}'
    exit 2
    ;;
esac
`)

	eng := NewEngine(EngineConfig{
		StateDir:           stateDir,
		HelperBin:          helperBin,
		DisableAutoRestart: true,
		LogFunc:            func(string, ...any) {},
	})

	doneCh := make(chan RunResult, 1)
	go func() {
		// Even if a legacy caller passes PollSec: 2.0, local DONE detection stays <= 0.5s.
		doneCh <- eng.Run(context.Background(), RunOptions{
			Dir:        projDir,
			BriefText:  "fast done test",
			TimeoutMin: 1,
			PollSec:    2.0,
		})
	}()

	var taskDir string
	waitDirDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDirDeadline) {
		matches, _ := filepath.Glob(filepath.Join(canonProj, ".gemini-task", "*", "brief.md"))
		if len(matches) > 0 {
			taskDir = filepath.Dir(matches[0])
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if taskDir == "" {
		t.Fatalf("task dir not created")
	}
	time.Sleep(150 * time.Millisecond)
	writtenAt := time.Now()
	if err := os.WriteFile(filepath.Join(taskDir, "result.md"), []byte("fast result\nDONE\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := <-doneCh
	detectLatency := time.Since(writtenAt)
	if res.ExitCode != ExitOK {
		t.Fatalf("expected ExitOK, got %d (%s)", res.ExitCode, res.Error)
	}
	if detectLatency > 1200*time.Millisecond {
		t.Fatalf("expected fast local DONE detection (<1.2s including recheck), took %v", detectLatency)
	}
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, ln := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			out = append(out, t)
		}
	}
	return out
}
