package dock

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestConvLedgerAppendMergeAndInvalidFilter(t *testing.T) {
	stateDir := t.TempDir()

	// Invalid IDs must be silently ignored and never create or pollute conv_ledger.jsonl.
	for _, bad := range []string{
		"",
		"c_12345",
		"sidebar.conversation.",
		"sidebar.conversation.bad,id",
		"sidebar.conversation.bad id",
		"sidebar.conversation.bad\tid",
	} {
		if err := AppendConvLedger(stateDir, ConvLedgerEntry{
			ConvID: bad,
			Mode:   "task",
			Status: "running",
		}); err != nil {
			t.Fatalf("AppendConvLedger(%q) unexpected err: %v", bad, err)
		}
	}
	if _, err := os.Stat(filepath.Join(stateDir, "conv_ledger.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("expected conv_ledger.jsonl not created for invalid IDs, got err=%v", err)
	}

	t1 := "2026-12-26T10:00:00"
	t2 := "2026-12-26T10:30:00"
	t3 := "2026-12-26T11:00:00"
	falseVal := false

	if err := AppendConvLedger(stateDir, ConvLedgerEntry{
		ConvID:    "sidebar.conversation.c_alpha",
		TaskID:    "t-1",
		Dir:       "/tmp/proj",
		Mode:      "task",
		CreatedAt: t1,
		Status:    "running",
		Model:     "Neon",
	}); err != nil {
		t.Fatal(err)
	}
	if err := AppendConvLedger(stateDir, ConvLedgerEntry{
		ConvID:     "sidebar.conversation.c_alpha",
		TaskID:     "t-1",
		CreatedAt:  t1,
		FinishedAt: t2,
		Status:     "done",
	}); err != nil {
		t.Fatal(err)
	}
	if err := AppendConvLedger(stateDir, ConvLedgerEntry{
		ConvID:     "sidebar.conversation.c_deleted",
		Mode:       "chat",
		CreatedAt:  t1,
		Status:     "done",
		FinishedAt: t2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := AppendConvLedger(stateDir, ConvLedgerEntry{
		ConvID:     "sidebar.conversation.c_deleted",
		Status:     "deleted",
		FinishedAt: t3,
	}); err != nil {
		t.Fatal(err)
	}
	if err := AppendConvLedger(stateDir, ConvLedgerEntry{
		ConvID:            "sidebar.conversation.c_unowned",
		Mode:              "chat",
		CreatedAt:         t1,
		Status:            "done",
		OwnedByGeminiDock: &falseVal,
	}); err != nil {
		t.Fatal(err)
	}

	// Supplement from tasks/*.json (including one that was already deleted in ledger).
	tasksDir := filepath.Join(stateDir, "tasks")
	if err := os.MkdirAll(tasksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = WriteJSONAtomic(filepath.Join(tasksDir, "from-task.json"), TaskState{
		TaskID:     "t-from-file",
		ConvID:     "sidebar.conversation.c_task_only",
		Dir:        "/tmp/proj2",
		Status:     "done",
		StartedAt:  t1,
		FinishedAt: t2,
	}, 0o600)
	_ = WriteJSONAtomic(filepath.Join(tasksDir, "stale-deleted.json"), TaskState{
		TaskID:     "t-del",
		ConvID:     "sidebar.conversation.c_deleted",
		Dir:        "/tmp/proj",
		Status:     "done",
		StartedAt:  t1,
		FinishedAt: t2,
	}, 0o600)

	managed := LoadManagedConvs(stateDir)
	if len(managed) != 4 {
		t.Fatalf("expected 4 managed convs, got %d: %+v", len(managed), managed)
	}

	alpha := managed["sidebar.conversation.c_alpha"]
	if !alpha.Owned || alpha.Deleted || alpha.Status != "done" || alpha.Dir != "/tmp/proj" || alpha.Model != "Neon" {
		t.Fatalf("unexpected merged alpha record: %+v", alpha)
	}
	wantT2, _ := parseLedgerTime(t2)
	if !alpha.LastActive.Equal(wantT2) {
		t.Fatalf("expected alpha LastActive=%v, got %v", wantT2, alpha.LastActive)
	}

	delRec := managed["sidebar.conversation.c_deleted"]
	if !delRec.Deleted || delRec.Status != "deleted" {
		t.Fatalf("expected c_deleted to remain deleted even with task json present, got %+v", delRec)
	}

	unowned := managed["sidebar.conversation.c_unowned"]
	if unowned.Owned {
		t.Fatalf("expected c_unowned Owned=false, got %+v", unowned)
	}

	taskOnly := managed["sidebar.conversation.c_task_only"]
	if !taskOnly.Owned || taskOnly.Deleted || taskOnly.TaskID != "t-from-file" {
		t.Fatalf("unexpected c_task_only record: %+v", taskOnly)
	}
}

func TestSidebarGCThreeTierProtection(t *testing.T) {
	stateDir := t.TempDir()
	mountA := t.TempDir()
	mountB := t.TempDir()
	eng := NewEngine(EngineConfig{
		StateDir:        stateDir,
		MaxIdlePerMount: 2,
		LogFunc:         func(string, ...any) {},
	})

	now := time.Now()
	nowTS := float64(now.UnixNano()) / 1e9
	old1 := now.Add(-48 * time.Hour).Format("2006-01-02T15:04:05")
	old2 := now.Add(-36 * time.Hour).Format("2006-01-02T15:04:05")
	old3 := now.Add(-24 * time.Hour).Format("2006-01-02T15:04:05")
	old4 := now.Add(-12 * time.Hour).Format("2006-01-02T15:04:05")
	recent := now.Add(-1 * time.Hour).Format("2006-01-02T15:04:05")
	trueVal := true
	falseVal := false

	// Populate ledger with managed convs across all protection tiers + 2 deletable candidates.
	entries := []ConvLedgerEntry{
		{ConvID: "sidebar.conversation.c_active_task", Mode: "task", CreatedAt: old1, Status: "running"},
		{ConvID: "sidebar.conversation.c_pool_busy", Mode: "task", CreatedAt: old1, Status: "running"},
		{ConvID: "sidebar.conversation.c_pool_reserved", Mode: "task", CreatedAt: old1, Status: "done"},
		{ConvID: "sidebar.conversation.c_pool_idle_best1", Mode: "pool", CreatedAt: old1, Status: "done"},
		{ConvID: "sidebar.conversation.c_pool_idle_best2", Mode: "pool", CreatedAt: old1, Status: "done"},
		{ConvID: "sidebar.conversation.c_pool_idle_excess", Mode: "pool", CreatedAt: old1, Status: "done"},
		{ConvID: "sidebar.conversation.c_pool_mountB", Mode: "pool", CreatedAt: old1, Status: "done"},
		{ConvID: "sidebar.conversation.c_recent", Mode: "chat", CreatedAt: recent, Status: "done"},
		{ConvID: "sidebar.conversation.c_keep_newest", Mode: "chat", CreatedAt: old4, Status: "done"},
		{ConvID: "sidebar.conversation.c_old_deletable_1", Mode: "chat", CreatedAt: old2, Status: "done"},
		{ConvID: "sidebar.conversation.c_old_deletable_2", Mode: "media", CreatedAt: old3, Status: "done"},
		{ConvID: "sidebar.conversation.c_unowned_manual", Mode: "chat", CreatedAt: old1, Status: "done", OwnedByGeminiDock: &falseVal},
		{ConvID: "sidebar.conversation.c_already_deleted", Mode: "chat", CreatedAt: old1, Status: "deleted"},
	}
	for _, e := range entries {
		if err := AppendConvLedger(stateDir, e); err != nil {
			t.Fatal(err)
		}
	}

	// Layer 1: Active task with live PID.
	tasksDir := filepath.Join(stateDir, "tasks")
	if err := os.MkdirAll(tasksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = WriteJSONAtomic(filepath.Join(tasksDir, "active.json"), TaskState{
		TaskID:    "t-active",
		PID:       os.Getpid(),
		Status:    "running",
		ConvID:    "sidebar.conversation.c_active_task",
		StartedAt: old1,
	}, 0o600)

	// Layer 2: Warm pool with busy, reserved, 3 idle slots on mountA (limit=2), 1 idle on mountB, plus 1 unmanaged ID.
	pool := &PoolState{
		Conversations: map[string]*PoolEntry{
			"sidebar.conversation.c_pool_busy":        {MountDir: mountA, Status: "busy", BusyPID: os.Getpid(), LastUsedTS: nowTS - 100},
			"sidebar.conversation.c_pool_reserved":    {MountDir: mountA, Status: "idle", LastUsedTS: nowTS - 500, LastDone: &trueVal, LastOutcome: "done", ReservedUntil: nowTS + 3600},
			"sidebar.conversation.c_pool_idle_best1":  {MountDir: mountA, Status: "idle", Turns: 1, LastUsedTS: nowTS - 10, LastDone: &trueVal, LastOutcome: "done"},
			"sidebar.conversation.c_pool_idle_best2":  {MountDir: mountA, Status: "idle", Turns: 2, LastUsedTS: nowTS - 20, LastDone: &trueVal, LastOutcome: "done"},
			"sidebar.conversation.c_pool_idle_excess": {MountDir: mountA, Status: "idle", Turns: 5, LastUsedTS: nowTS - 999, LastDone: &trueVal, LastOutcome: "done"},
			"sidebar.conversation.c_pool_mountB":      {MountDir: mountB, Status: "idle", Turns: 1, LastUsedTS: nowTS - 30, LastDone: &trueVal, LastOutcome: "done"},
		},
	}
	if err := WriteJSONAtomic(filepath.Join(stateDir, "conv_pool.json"), pool, 0o600); err != nil {
		t.Fatal(err)
	}

	// Keep=2 protects: c_recent (index 0) and c_keep_newest (index 1) among unprotected managed convs.
	// Remaining unprotected older than 6h: c_old_deletable_2 (24h), c_old_deletable_1 (36h), c_pool_idle_excess (48h).
	candidates, protectedCount := eng.selectSidebarGCCandidates(now, now.Add(-6*time.Hour), 2, true)
	want := []string{
		"sidebar.conversation.c_old_deletable_2",
		"sidebar.conversation.c_old_deletable_1",
		"sidebar.conversation.c_pool_idle_excess",
	}
	if !reflect.DeepEqual(candidates, want) {
		t.Fatalf("candidates mismatch:\n got: %v\nwant: %v", candidates, want)
	}
	// Protected count = 6 (active/busy/reserved/idle_best1/idle_best2/mountB) + 2 (c_recent, c_keep_newest) = 8.
	if protectedCount != 8 {
		t.Fatalf("expected protectedCount=8, got %d", protectedCount)
	}
}

func TestSelectSidebarGCCandidatesReadOnlyDoesNotSavePool(t *testing.T) {
	stateDir := t.TempDir()
	mountDir := t.TempDir()
	eng := NewEngine(EngineConfig{
		StateDir:        stateDir,
		MaxIdlePerMount: 1,
		LogFunc:         func(string, ...any) {},
	})

	now := time.Now()
	oldISO := now.Add(-48 * time.Hour).Format("2006-01-02T15:04:05")
	falseVal := false
	const deadCID = "sidebar.conversation.c_dead_busy"

	if err := AppendConvLedger(stateDir, ConvLedgerEntry{
		ConvID:    deadCID,
		Mode:      "task",
		CreatedAt: oldISO,
		Status:    "done",
	}); err != nil {
		t.Fatal(err)
	}

	poolPath := filepath.Join(stateDir, "conv_pool.json")
	origPool := &PoolState{
		Conversations: map[string]*PoolEntry{
			deadCID: {
				MountDir:    mountDir,
				Status:      "busy",
				BusyPID:     99999999, // dead PID
				LastDone:    &falseVal,
				LastOutcome: "failed",
			},
		},
	}
	if err := WriteJSONAtomic(poolPath, origPool, 0o600); err != nil {
		t.Fatal(err)
	}
	beforeRaw, err := os.ReadFile(poolPath)
	if err != nil {
		t.Fatal(err)
	}

	// Non-dry-run selectSidebarGCCandidates must remain strictly read-only on disk
	// while still reaping the dead busy lease in memory so it is not falsely protected.
	candidates, _ := eng.selectSidebarGCCandidates(now, now.Add(-6*time.Hour), 0, false)
	if !reflect.DeepEqual(candidates, []string{deadCID}) {
		t.Fatalf("expected dead busy conv %q as candidate, got %v", deadCID, candidates)
	}

	afterRaw, err := os.ReadFile(poolPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterRaw) != string(beforeRaw) {
		t.Fatalf("selectSidebarGCCandidates must not write conv_pool.json without dispatch.lock:\nbefore=%s\nafter=%s", string(beforeRaw), string(afterRaw))
	}
}

func TestGCContextSidebarDryRunAndApplyConvergence(t *testing.T) {
	stateDir := t.TempDir()
	mountDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "helper_calls.log")

	helperBin := writeFakeHelper(t, `
echo "$@" >> "`+logFile+`"
cmd="$1"
shift
if [ "$cmd" = "delete-conv" ]; then
  ids=""
  dry=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --conv-id) ids="$2"; shift 2 ;;
      --dry-run) dry=1; shift ;;
      *) shift ;;
    esac
  done
  if [ "$dry" = "1" ]; then
    echo '{"ok":true,"code":0,"dry_run":true,"matched":["sidebar.conversation.c_old_1","sidebar.conversation.c_old_2"],"missing":[],"deleted":[],"skipped_busy":[],"failed":[]}'
  else
    echo '{"ok":true,"code":0,"dry_run":false,"matched":["sidebar.conversation.c_old_1"],"missing":["sidebar.conversation.c_old_2"],"deleted":["sidebar.conversation.c_old_1"],"skipped_busy":[],"failed":[]}'
  fi
  exit 0
fi
echo '{"ok":false,"code":2,"error":"unexpected cmd"}'
exit 2
`)

	eng := NewEngine(EngineConfig{
		StateDir:        stateDir,
		HelperBin:       helperBin,
		MaxIdlePerMount: 1,
		LogFunc:         func(string, ...any) {},
	})

	oldISO := time.Now().Add(-24 * time.Hour).Format("2006-01-02T15:04:05")
	_ = AppendConvLedger(stateDir, ConvLedgerEntry{ConvID: "sidebar.conversation.c_old_1", Mode: "task", CreatedAt: oldISO, Status: "done"})
	_ = AppendConvLedger(stateDir, ConvLedgerEntry{ConvID: "sidebar.conversation.c_old_2", Mode: "chat", CreatedAt: oldISO, Status: "done"})

	// Put c_old_1 into pool as unhealthy so it is NOT protected by warm pool, and verify pool cleanup on delete.
	falseVal := false
	_ = WriteJSONAtomic(filepath.Join(stateDir, "conv_pool.json"), &PoolState{
		Conversations: map[string]*PoolEntry{
			"sidebar.conversation.c_old_1": {MountDir: mountDir, Status: "idle", LastDone: &falseVal, LastOutcome: "failed"},
		},
	}, 0o600)

	// 1. Dry-run: must pass --dry-run and NOT mutate pool or ledger.
	dryRes, err := eng.GCContext(context.Background(), GCOptions{MaxAgeHours: 6, Keep: 0, Sidebar: true, DryRun: true})
	if err != nil {
		t.Fatalf("dry-run GCContext error: %v", err)
	}
	if !dryRes.SidebarEnabled || len(dryRes.SidebarCandidates) != 2 {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}
	if _, ok := eng.LoadPool().Conversations["sidebar.conversation.c_old_1"]; !ok {
		t.Fatalf("dry-run must not remove pool entry")
	}
	if managed := LoadManagedConvs(stateDir); managed["sidebar.conversation.c_old_1"].Deleted {
		t.Fatalf("dry-run must not mark ledger deleted")
	}

	// 2. Apply: must invoke delete-conv without --dry-run, clean pool, and append deleted tombstones.
	applyRes, err := eng.GCContext(context.Background(), GCOptions{MaxAgeHours: 6, Keep: 0, Sidebar: true, DryRun: false})
	if err != nil {
		t.Fatalf("apply GCContext error: %v", err)
	}
	if len(applyRes.SidebarDeleted) != 1 || applyRes.SidebarDeleted[0] != "sidebar.conversation.c_old_1" {
		t.Fatalf("unexpected SidebarDeleted: %+v", applyRes)
	}
	if len(applyRes.SidebarMissing) != 1 || applyRes.SidebarMissing[0] != "sidebar.conversation.c_old_2" {
		t.Fatalf("unexpected SidebarMissing: %+v", applyRes)
	}
	if _, ok := eng.LoadPool().Conversations["sidebar.conversation.c_old_1"]; ok {
		t.Fatalf("expected c_old_1 removed from pool after apply")
	}
	managedAfter := LoadManagedConvs(stateDir)
	if !managedAfter["sidebar.conversation.c_old_1"].Deleted || !managedAfter["sidebar.conversation.c_old_2"].Deleted {
		t.Fatalf("expected both deleted and missing convs marked deleted in ledger: %+v", managedAfter)
	}

	// Verify helper received expected CLI args.
	rawLog, _ := os.ReadFile(logFile)
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "delete-conv") || !strings.Contains(lines[0], "--dry-run") || strings.Contains(lines[1], "--dry-run") {
		t.Fatalf("unexpected helper calls:\n%s", string(rawLog))
	}

	// 3. Second run must converge with 0 candidates and no extra helper call.
	res2, err := eng.GCContext(context.Background(), GCOptions{MaxAgeHours: 6, Keep: 0, Sidebar: true, DryRun: false})
	if err != nil {
		t.Fatalf("second GCContext error: %v", err)
	}
	if len(res2.SidebarCandidates) != 0 {
		t.Fatalf("expected 0 candidates on second run, got %v", res2.SidebarCandidates)
	}
	rawLog2, _ := os.ReadFile(logFile)
	if len(strings.Split(strings.TrimSpace(string(rawLog2)), "\n")) != 2 {
		t.Fatalf("expected no additional helper call on converged second run")
	}
}

func TestGCContextSidebarGracefulDegradationWhenAppUnavailable(t *testing.T) {
	stateDir := t.TempDir()
	helperBin := writeFakeHelper(t, `
echo '{"ok":false,"code":11,"error":"Gemini.app 未运行"}'
exit 11
`)
	eng := NewEngine(EngineConfig{
		StateDir:  stateDir,
		HelperBin: helperBin,
		LogFunc:   func(string, ...any) {},
	})

	oldTime := time.Now().Add(-24 * time.Hour)
	oldISO := oldTime.Format("2006-01-02T15:04:05")
	_ = AppendConvLedger(stateDir, ConvLedgerEntry{ConvID: "sidebar.conversation.c_old_app_off", Mode: "task", CreatedAt: oldISO, Status: "done"})

	// Also plant an old terminal task file to verify local state GC still succeeds.
	tasksDir := filepath.Join(stateDir, "tasks")
	_ = os.MkdirAll(tasksDir, 0o700)
	taskFile := filepath.Join(tasksDir, "old-task.json")
	_ = WriteJSONAtomic(taskFile, TaskState{TaskID: "old-task", Status: "done", ConvID: "sidebar.conversation.c_old_app_off"}, 0o600)
	_ = os.Chtimes(taskFile, oldTime, oldTime)

	res, err := eng.GCContext(context.Background(), GCOptions{MaxAgeHours: 6, Keep: 0, Sidebar: true, DryRun: false})
	if err != nil {
		t.Fatalf("expected nil error on app-unavailable graceful degradation, got: %v", err)
	}
	if !strings.Contains(res.SidebarError, "Gemini.app 未运行") {
		t.Fatalf("expected SidebarError recorded, got %+v", res)
	}
	if res.RemovedTasks != 1 {
		t.Fatalf("expected local state GC still removed 1 old task, got %+v", res)
	}
	if !strings.Contains(res.String(), "sidebar:") || !strings.Contains(res.String(), "error=") {
		t.Fatalf("expected GCResult.String() to include sidebar summary & error, got %q", res.String())
	}
}

func TestRunChatAndMediaEphemeralMode(t *testing.T) {
	stateDir := t.TempDir()
	outDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "ephemeral_calls.log")

	helperBin := writeFakeHelper(t, `
echo "$@" >> "`+logFile+`"
cmd="$1"
shift
case "$cmd" in
  dispatch)
    mode=""
    while [ $# -gt 0 ]; do
      case "$1" in
        --mode) mode="$2"; shift 2 ;;
        *) shift ;;
      esac
    done
    if [ "$mode" = "chat" ]; then
      echo '{"ok":true,"code":0,"conv_id":"sidebar.conversation.c_chat_eph"}'
    else
      echo '{"ok":true,"code":0,"conv_id":"sidebar.conversation.c_media_eph"}'
    fi
    exit 0
    ;;
  continue-conv)
    echo '{"ok":true,"code":0,"conv_id":"sidebar.conversation.c_chat_follow","continued":true}'
    exit 0
    ;;
  conv-status)
    echo '{"ok":true,"code":0,"conv_found":true,"in_progress":false,"needs_attention":false}'
    exit 0
    ;;
  read-conv-reply)
    echo '{"ok":true,"code":0,"reply_text":"hello ephemeral"}'
    exit 0
    ;;
  download-conv-media)
    echo '{"ok":true,"code":0,"downloaded_files":["`+filepath.Join(outDir, "img1.png")+`"]}'
    exit 0
    ;;
  delete-conv)
    ids=""
    while [ $# -gt 0 ]; do
      case "$1" in
        --conv-id) ids="$2"; shift 2 ;;
        *) shift ;;
      esac
    done
    echo '{"ok":true,"code":0,"dry_run":false,"matched":["'"$ids"'"],"deleted":["'"$ids"'"],"missing":[],"skipped_busy":[],"failed":[]}'
    exit 0
    ;;
  *)
    echo '{"ok":false,"code":2,"error":"unknown"}'
    exit 2
    ;;
esac
`)

	eng := NewEngine(EngineConfig{
		StateDir:  stateDir,
		HelperBin: helperBin,
		LogFunc:   func(string, ...any) {},
	})

	// 1. RunChat with Ephemeral=true and no ConvID -> deletes conv and sets ConvDeleted=true.
	chatRes := eng.RunChat(context.Background(), ChatOptions{
		BriefText:  "ping",
		TimeoutMin: 1,
		Ephemeral:  true,
	})
	if chatRes.ExitCode != ExitOK || !chatRes.ConvDeleted || chatRes.ConvID != "sidebar.conversation.c_chat_eph" {
		t.Fatalf("expected ephemeral chat deleted, got %+v", chatRes)
	}

	// 2. RunChat with Ephemeral=true AND existing ConvID (followup) -> must NOT delete.
	followRes := eng.RunChat(context.Background(), ChatOptions{
		BriefText:  "followup",
		ConvID:     "sidebar.conversation.c_chat_follow",
		TimeoutMin: 1,
		Ephemeral:  true,
	})
	if followRes.ExitCode != ExitOK || followRes.ConvDeleted {
		t.Fatalf("expected followup chat NOT deleted, got %+v", followRes)
	}

	// 3. RunMedia with Ephemeral=true and downloaded files -> deletes conv and sets ConvDeleted=true.
	mediaRes := eng.RunMedia(context.Background(), MediaOptions{
		Kind:       "image",
		Prompt:     "a cat",
		OutDir:     outDir,
		TimeoutMin: 1,
		Ephemeral:  true,
	})
	if mediaRes.ExitCode != ExitOK || !mediaRes.ConvDeleted || mediaRes.ConvID != "sidebar.conversation.c_media_eph" {
		t.Fatalf("expected ephemeral media deleted, got %+v", mediaRes)
	}

	// Verify ledger recorded deleted status for ephemeral convs and NOT for followup conv.
	managed := LoadManagedConvs(stateDir)
	if !managed["sidebar.conversation.c_chat_eph"].Deleted {
		t.Fatalf("expected c_chat_eph marked deleted in ledger")
	}
	if !managed["sidebar.conversation.c_media_eph"].Deleted {
		t.Fatalf("expected c_media_eph marked deleted in ledger")
	}
	if managed["sidebar.conversation.c_chat_follow"].Deleted {
		t.Fatalf("expected c_chat_follow NOT deleted in ledger")
	}

	// 4. Failure case: when download-conv-media fails, ephemeral must NOT delete the conv.
	failHelperBin := writeFakeHelper(t, `
cmd="$1"
case "$cmd" in
  dispatch)
    echo '{"ok":true,"code":0,"conv_id":"sidebar.conversation.c_media_fail"}'
    exit 0
    ;;
  conv-status)
    echo '{"ok":true,"code":0,"conv_found":true,"in_progress":false,"needs_attention":false}'
    exit 0
    ;;
  download-conv-media)
    echo '{"ok":false,"code":15,"error":"download failed"}'
    exit 15
    ;;
  delete-conv)
    echo '{"ok":false,"code":99,"error":"should not be called"}'
    exit 99
    ;;
esac
`)
	failEng := NewEngine(EngineConfig{StateDir: stateDir, HelperBin: failHelperBin, LogFunc: func(string, ...any) {}})
	failRes := failEng.RunMedia(context.Background(), MediaOptions{
		Kind:       "image",
		Prompt:     "fail case",
		OutDir:     outDir,
		TimeoutMin: 1,
		Ephemeral:  true,
	})
	if failRes.ExitCode == ExitOK || failRes.ConvDeleted {
		t.Fatalf("expected failed media not deleted, got %+v", failRes)
	}
}

func TestNightshiftSidebarGCDryRun(t *testing.T) {
	stateDir := t.TempDir()
	reportDir := t.TempDir()

	helperBin := writeFakeHelper(t, `
cmd="$1"
if [ "$cmd" = "delete-conv" ]; then
  echo '{"ok":true,"code":0,"dry_run":true,"matched":["sidebar.conversation.c_ns_old"],"missing":[],"deleted":[],"skipped_busy":[],"failed":[]}'
  exit 0
fi
echo '{"ok":true,"code":0}'
exit 0
`)

	mgr := NewManager(EngineConfig{
		StateDir:  stateDir,
		HelperBin: helperBin,
		LogFunc:   func(string, ...any) {},
	})

	// Seed 16 old managed convs so with Keep=15, 1 candidate is selected by sidebar-gc.
	baseTime := time.Now().Add(-24 * time.Hour)
	for i := 0; i < 16; i++ {
		ts := baseTime.Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:05")
		cid := "sidebar.conversation.c_ns_old"
		if i > 0 {
			cid = "sidebar.conversation.c_ns_" + string(rune('a'+i))
		}
		if err := AppendConvLedger(stateDir, ConvLedgerEntry{
			ConvID:    cid,
			Mode:      "task",
			CreatedAt: ts,
			Status:    "done",
		}); err != nil {
			t.Fatal(err)
		}
	}

	res, err := mgr.RunNightshift(context.Background(), NightshiftOptions{
		Recipe: "sidebar-gc",
		OutDir: reportDir,
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("RunNightshift sidebar-gc dry-run error: %v", err)
	}
	if res.Status != "done" {
		t.Fatalf("expected status=done, got %+v", res)
	}

	var gcRes GCResult
	if err := json.Unmarshal([]byte(res.Output), &gcRes); err != nil {
		t.Fatalf("failed to decode nightshift GC output: %v\n%s", err, res.Output)
	}
	if !gcRes.SidebarEnabled || !gcRes.DryRun {
		t.Fatalf("expected sidebarEnabled=true dryRun=true, got %+v", gcRes)
	}
	if len(gcRes.SidebarCandidates) != 1 || gcRes.SidebarCandidates[0] != "sidebar.conversation.c_ns_old" {
		t.Fatalf("expected 1 sidebar candidate c_ns_old, got %+v", gcRes.SidebarCandidates)
	}
	if gcRes.SidebarProtected != 15 {
		t.Fatalf("expected 15 protected convs, got %d", gcRes.SidebarProtected)
	}
}

func TestDeleteConversationsBatchChunkingAndPartialPersistence(t *testing.T) {
	stateDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "batch_calls.log")

	helperBin := writeFakeHelper(t, `
cmd="$1"
shift
if [ "$cmd" = "delete-conv" ]; then
  ids=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --conv-id) ids="$2"; shift 2 ;;
      *) shift ;;
    esac
  done
  echo "$ids" >> "`+logFile+`"
  arr=$(echo "$ids" | awk -F',' '{printf "["; for(i=1;i<=NF;i++){if(i>1) printf ","; printf "\"%s\"", $i} printf "]"}')
  echo "{\"ok\":true,\"code\":0,\"dry_run\":false,\"matched\":$arr,\"deleted\":$arr,\"missing\":[],\"skipped_busy\":[],\"failed\":[]}"
  exit 0
fi
echo '{"ok":false,"code":2,"error":"unexpected"}'
exit 2
`)

	eng := NewEngine(EngineConfig{
		StateDir:  stateDir,
		HelperBin: helperBin,
		LogFunc:   func(string, ...any) {},
	})

	ids := []string{
		"sidebar.conversation.c_b1",
		"sidebar.conversation.c_b2",
		"sidebar.conversation.c_b3",
		"sidebar.conversation.c_b4",
		"sidebar.conversation.c_b5",
		"sidebar.conversation.c_b6",
		"sidebar.conversation.c_b7",
	}
	res, err := eng.DeleteConversations(context.Background(), ids, false)
	if err != nil {
		t.Fatalf("DeleteConversations error: %v", err)
	}
	if len(res.Deleted) != 7 {
		t.Fatalf("expected 7 deleted, got %+v", res)
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read batch log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 helper batches for 7 IDs (batch size 3), got %d:\n%s", len(lines), string(rawLog))
	}
	wantCounts := []int{3, 3, 1}
	for i, line := range lines {
		parts := strings.Split(line, ",")
		if len(parts) != wantCounts[i] {
			t.Fatalf("batch %d: got %d IDs (%q), want %d", i, len(parts), line, wantCounts[i])
		}
	}

	// Verify partial persistence when a later batch fails/times out.
	stateDir2 := t.TempDir()
	callCountFile := filepath.Join(t.TempDir(), "count.txt")
	partialHelper := writeFakeHelper(t, `
count=0
if [ -f "`+callCountFile+`" ]; then count=$(cat "`+callCountFile+`"); fi
count=$((count + 1))
echo "$count" > "`+callCountFile+`"
ids=""
shift
while [ $# -gt 0 ]; do
  case "$1" in
    --conv-id) ids="$2"; shift 2 ;;
    *) shift ;;
  esac
done
if [ "$count" -eq 1 ]; then
  arr=$(echo "$ids" | awk -F',' '{printf "["; for(i=1;i<=NF;i++){if(i>1) printf ","; printf "\"%s\"", $i} printf "]"}')
  echo "{\"ok\":true,\"code\":0,\"dry_run\":false,\"matched\":$arr,\"deleted\":$arr,\"missing\":[],\"skipped_busy\":[],\"failed\":[]}"
  exit 0
fi
echo '{"ok":false,"code":124,"error":"helper timeout"}'
exit 124
`)
	eng2 := NewEngine(EngineConfig{StateDir: stateDir2, HelperBin: partialHelper, LogFunc: func(string, ...any) {}})
	partRes, partErr := eng2.DeleteConversations(context.Background(), ids[:5], false)
	if partErr == nil {
		t.Fatalf("expected error on second batch failure")
	}
	if len(partRes.Deleted) != 3 {
		t.Fatalf("expected first 3 IDs recorded as deleted before batch 2 failed, got %+v", partRes)
	}
	managed2 := LoadManagedConvs(stateDir2)
	for _, cid := range ids[:3] {
		if !managed2[cid].Deleted {
			t.Fatalf("expected %s persisted as deleted in ledger after batch 1", cid)
		}
	}
	for _, cid := range ids[3:5] {
		if managed2[cid].Deleted {
			t.Fatalf("expected %s NOT marked deleted after batch 2 failed", cid)
		}
	}
}

func TestGCContextBackfillsUnrecordedTaskConvIDsToLedger(t *testing.T) {
	oldTime := time.Now().Add(-48 * time.Hour)
	oldStart := oldTime.Format("2006-01-02T15:04:05")
	oldFinish := oldTime.Add(15 * time.Minute).Format("2006-01-02T15:04:05")

	// Case 1: Sidebar GC fails (e.g. helper timeout), then GCContext deletes old tasks/*.json.
	// Unrecorded valid conv_id must be backfilled into conv_ledger.jsonl; existing deleted entry must stay deleted.
	stateDir := t.TempDir()
	failHelper := writeFakeHelper(t, `
echo '{"ok":false,"code":124,"error":"gemini-ax-helper delete-conv 超时 (> 150.0s)"}'
exit 124
`)
	eng := NewEngine(EngineConfig{
		StateDir:  stateDir,
		HelperBin: failHelper,
		LogFunc:   func(string, ...any) {},
	})

	if err := AppendConvLedger(stateDir, ConvLedgerEntry{
		ConvID:     "sidebar.conversation.c_already_del",
		Status:     "deleted",
		FinishedAt: oldFinish,
	}); err != nil {
		t.Fatal(err)
	}

	tasksDir := filepath.Join(stateDir, "tasks")
	if err := os.MkdirAll(tasksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	plantTask := func(name string, st TaskState) {
		p := filepath.Join(tasksDir, name)
		if err := WriteJSONAtomic(p, st, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	plantTask("old-unrecorded.json", TaskState{
		TaskID:     "t-unrec-1",
		Dir:        "/tmp/work-a",
		Status:     "done",
		ConvID:     "sidebar.conversation.c_backfill_1",
		StartedAt:  oldStart,
		FinishedAt: oldFinish,
	})
	plantTask("old-already-del.json", TaskState{
		TaskID:     "t-del-1",
		Dir:        "/tmp/work-b",
		Status:     "done",
		ConvID:     "sidebar.conversation.c_already_del",
		StartedAt:  oldStart,
		FinishedAt: oldFinish,
	})
	plantTask("old-invalid.json", TaskState{
		TaskID:     "t-inv-1",
		Dir:        "/tmp/work-c",
		Status:     "done",
		ConvID:     "invalid_conv_id",
		StartedAt:  oldStart,
		FinishedAt: oldFinish,
	})

	// Dry-run first: must NOT backfill or delete task files.
	dryRes, err := eng.GCContext(context.Background(), GCOptions{MaxAgeHours: 6, Keep: 0, Sidebar: false, DryRun: true})
	if err != nil {
		t.Fatalf("dry-run GCContext error: %v", err)
	}
	if dryRes.RemovedTasks != 3 {
		t.Fatalf("expected dry-run RemovedTasks=3, got %+v", dryRes)
	}
	if ledgerIDs := loadConvLedgerIDs(stateDir); ledgerIDs["sidebar.conversation.c_backfill_1"] {
		t.Fatalf("dry-run must not backfill conv_ledger.jsonl")
	}

	// Real run with Sidebar: true hitting timeout error.
	res, err := eng.GCContext(context.Background(), GCOptions{MaxAgeHours: 6, Keep: 0, Sidebar: true, DryRun: false})
	if err != nil {
		t.Fatalf("GCContext unexpected err: %v", err)
	}
	if res.SidebarError == "" {
		t.Fatalf("expected SidebarError from timed-out helper, got %+v", res)
	}
	if res.RemovedTasks != 3 {
		t.Fatalf("expected 3 old tasks removed, got %+v", res)
	}

	// Even with tasks/*.json gone, conv_ledger.jsonl must retain c_backfill_1 with original metadata.
	ledgerIDs := loadConvLedgerIDs(stateDir)
	if !ledgerIDs["sidebar.conversation.c_backfill_1"] {
		t.Fatalf("expected c_backfill_1 backfilled into conv_ledger.jsonl")
	}
	if ledgerIDs["invalid_conv_id"] {
		t.Fatalf("invalid_conv_id must not be written to conv_ledger.jsonl")
	}
	managed := LoadManagedConvs(stateDir)
	rec, ok := managed["sidebar.conversation.c_backfill_1"]
	if !ok || !rec.Owned || rec.Deleted || rec.TaskID != "t-unrec-1" || rec.Dir != "/tmp/work-a" || rec.Status != "done" {
		t.Fatalf("unexpected backfilled managed record: %+v", rec)
	}
	wantFinish, _ := parseLedgerTime(oldFinish)
	if !rec.LastActive.Equal(wantFinish) {
		t.Fatalf("expected backfilled LastActive=%v, got %v", wantFinish, rec.LastActive)
	}
	if !managed["sidebar.conversation.c_already_del"].Deleted {
		t.Fatalf("expected already-deleted ledger entry to remain deleted")
	}

	// Case 2: Sidebar: false also backfills unrecorded conv_id before deleting old tasks/*.json.
	stateDir2 := t.TempDir()
	eng2 := NewEngine(EngineConfig{StateDir: stateDir2, LogFunc: func(string, ...any) {}})
	tasksDir2 := filepath.Join(stateDir2, "tasks")
	if err := os.MkdirAll(tasksDir2, 0o700); err != nil {
		t.Fatal(err)
	}
	p2 := filepath.Join(tasksDir2, "old-nosidebar.json")
	if err := WriteJSONAtomic(p2, TaskState{
		TaskID:     "t-nosb-1",
		Dir:        "/tmp/work-d",
		Status:     "failed",
		ConvID:     "sidebar.conversation.c_backfill_nosidebar",
		StartedAt:  oldStart,
		FinishedAt: oldFinish,
	}, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(p2, oldTime, oldTime)

	res2, err := eng2.GCContext(context.Background(), GCOptions{MaxAgeHours: 6, Keep: 0, Sidebar: false, DryRun: false})
	if err != nil {
		t.Fatalf("GCContext Sidebar:false error: %v", err)
	}
	if res2.RemovedTasks != 1 {
		t.Fatalf("expected 1 removed task, got %+v", res2)
	}
	if !loadConvLedgerIDs(stateDir2)["sidebar.conversation.c_backfill_nosidebar"] {
		t.Fatalf("expected c_backfill_nosidebar backfilled into conv_ledger.jsonl when Sidebar=false")
	}
}
