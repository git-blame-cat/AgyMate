package dock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestGlobalMaxRunningTasksAndClamp(t *testing.T) {
	t.Setenv(EnvDockMaxRunning, "")
	if GeminiAppMaxRunningTasks != 15 {
		t.Fatalf("GeminiAppMaxRunningTasks = %d, want 15", GeminiAppMaxRunningTasks)
	}
	if got := GlobalMaxRunningTasks(); got != GeminiAppMaxRunningTasks {
		t.Fatalf("default GlobalMaxRunningTasks() = %d, want %d", got, GeminiAppMaxRunningTasks)
	}

	t.Setenv(EnvDockMaxRunning, "8")
	if got := GlobalMaxRunningTasks(); got != 8 {
		t.Fatalf("GlobalMaxRunningTasks() with env=8 = %d, want 8", got)
	}

	t.Setenv(EnvDockMaxRunning, "32")
	if got := GlobalMaxRunningTasks(); got != 15 {
		t.Fatalf("GlobalMaxRunningTasks() with env=32 = %d, want 15", got)
	}

	t.Setenv(EnvDockMaxRunning, "0")
	if got := GlobalMaxRunningTasks(); got != 1 {
		t.Fatalf("GlobalMaxRunningTasks() with env=0 = %d, want 1", got)
	}

	t.Setenv(EnvDockMaxRunning, "-5")
	if got := GlobalMaxRunningTasks(); got != 1 {
		t.Fatalf("GlobalMaxRunningTasks() with env=-5 = %d, want 1", got)
	}

	t.Setenv(EnvDockMaxRunning, "not-a-number")
	if got := GlobalMaxRunningTasks(); got != 15 {
		t.Fatalf("GlobalMaxRunningTasks() with invalid env = %d, want 15", got)
	}

	for _, tc := range []struct {
		in, def, want int
	}{
		{0, 4, 4},
		{-2, 4, 4},
		{12, 4, 12},
		{15, 4, 15},
		{20, 4, 15},
		{32, 4, 15},
	} {
		if got := ClampMaxConcurrent(tc.in, tc.def); got != tc.want {
			t.Errorf("ClampMaxConcurrent(%d, %d) = %d, want %d", tc.in, tc.def, got, tc.want)
		}
	}
}

func TestBatchSwarmResearchMaxConcurrentClampedTo15(t *testing.T) {
	proj := t.TempDir()
	stateDir := t.TempDir()
	mgr := NewManager(EngineConfig{
		StateDir:  stateDir,
		HelperBin: filepath.Join(stateDir, "missing-helper"),
	})

	// 1. Swarm dry-run with max_concurrent > 15 (e.g. 20, 32) clamps to 15.
	plan := SwarmPlan{
		Goal:          "clamp-test",
		ProjectRoot:   proj,
		MaxConcurrent: 32,
		Tasks: []SwarmTask{
			{ID: "n1", Title: "Node 1", BriefText: "hello"},
		},
	}
	st, err := mgr.RunSwarm(context.Background(), plan, "run-clamp-32", false, true)
	if err != nil {
		t.Fatalf("RunSwarm dryRun failed: %v", err)
	}
	if st.Plan.MaxConcurrent != GeminiAppMaxRunningTasks {
		t.Fatalf("Swarm Plan.MaxConcurrent = %d, want %d", st.Plan.MaxConcurrent, GeminiAppMaxRunningTasks)
	}

	// 2. Research batch builder with concurrency = 20 clamps to 15.
	outDir := filepath.Join(proj, "research-out")
	spec, _, err := BuildResearchBatch(ResearchOptions{
		Topics:      []string{"topic-a"},
		OutDir:      outDir,
		Dir:         proj,
		Concurrency: 20,
	})
	if err != nil {
		t.Fatalf("BuildResearchBatch failed: %v", err)
	}
	if spec.MaxConcurrent != GeminiAppMaxRunningTasks {
		t.Fatalf("Research BatchSpec.MaxConcurrent = %d, want %d", spec.MaxConcurrent, GeminiAppMaxRunningTasks)
	}

	// 3. Batch scheduler StartBatch clamps max_concurrent=32 to 15 in persisted manifest.
	batchSpec := BatchSpec{
		BatchID:       "batch-clamp-test",
		MaxConcurrent: 32,
		AllowLegacy:   true,
		Tasks: []BatchTaskSpec{
			{Dir: proj, BriefText: "noop"},
		},
	}
	manifest, err := mgr.StartBatch(context.Background(), batchSpec)
	if err != nil {
		t.Fatalf("StartBatch failed: %v", err)
	}
	_, _ = mgr.CancelBatch(context.Background(), manifest.BatchID)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mgr.mu.Lock()
		for _, c := range mgr.runningCancels {
			c()
		}
		_, batchRunning := mgr.batchCancels[manifest.BatchID]
		activeTasks := len(mgr.runningCancels)
		mgr.mu.Unlock()
		if !batchRunning && activeTasks == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if manifest.MaxConcurrent != GeminiAppMaxRunningTasks {
		t.Fatalf("BatchManifest.MaxConcurrent = %d, want %d", manifest.MaxConcurrent, GeminiAppMaxRunningTasks)
	}
}

func TestGlobalConcurrencyGateBlocksReleasesAndRespectsCtx(t *testing.T) {
	t.Setenv(EnvDockMaxRunning, "")
	stateDir := t.TempDir()
	eng := NewEngine(EngineConfig{StateDir: stateDir})
	if err := eng.ensureStateDirs(); err != nil {
		t.Fatalf("ensureStateDirs: %v", err)
	}

	alivePID := os.Getpid()
	makeFullPool := func(n int) *PoolState {
		p := &PoolState{Conversations: map[string]*PoolEntry{}}
		for i := 1; i <= n; i++ {
			cid := fmt.Sprintf("conv-%02d", i)
			p.Conversations[cid] = &PoolEntry{
				MountDir: "/tmp/proj",
				Status:   "busy",
				BusyPID:  alivePID,
				TaskID:   fmt.Sprintf("task-%02d", i),
			}
		}
		return p
	}

	// Fill 15/15 slots with alive PID.
	if err := eng.SavePool(makeFullPool(GeminiAppMaxRunningTasks)); err != nil {
		t.Fatalf("SavePool: %v", err)
	}

	// Also write a duplicate running task file for task-01 to verify no double counting.
	dupState := TaskState{
		TaskID: "task-01",
		ConvID: "conv-01",
		PID:    alivePID,
		Status: "running",
	}
	if err := WriteJSONAtomic(filepath.Join(eng.tasksDirPath(), "task-01.json"), dupState, 0o600); err != nil {
		t.Fatalf("write dup task state: %v", err)
	}
	if got := eng.CountGlobalRunningTasks(nil); got != 15 {
		t.Fatalf("CountGlobalRunningTasks with duplicate task = %d, want 15", got)
	}

	// Case A: 15/15 full -> blocks until a slot is released in background.
	var waitedCount atomic.Int32
	go func() {
		time.Sleep(60 * time.Millisecond)
		p := eng.LoadPool()
		p.Conversations["conv-15"].Status = "idle"
		p.Conversations["conv-15"].BusyPID = 0
		p.Conversations["conv-15"].TaskID = ""
		_ = eng.SavePool(p)
	}()

	ok, running, maxR, err := eng.WaitForGlobalRunningSlot(
		context.Background(),
		time.Now().Add(2*time.Second),
		15*time.Millisecond,
		func(r, m int) {
			waitedCount.Add(1)
		},
	)
	if err != nil {
		t.Fatalf("Case A WaitForGlobalRunningSlot error: %v", err)
	}
	if !ok {
		t.Fatalf("Case A expected slot to become available, got ok=false (%d/%d)", running, maxR)
	}
	if waitedCount.Load() == 0 {
		t.Fatalf("Case A expected at least one wait callback while 15/15 full")
	}
	if running != 14 || maxR != 15 {
		t.Fatalf("Case A got (%d/%d), want (14/15)", running, maxR)
	}

	// Case B: 15/15 full, then one slot has a dead PID -> reaped immediately and unblocks.
	pDead := makeFullPool(GeminiAppMaxRunningTasks)
	pDead.Conversations["conv-15"].BusyPID = 999999 // non-existent PID
	if err := eng.SavePool(pDead); err != nil {
		t.Fatalf("SavePool dead PID: %v", err)
	}
	ok, running, maxR, err = eng.WaitForGlobalRunningSlot(
		context.Background(),
		time.Now().Add(500*time.Millisecond),
		15*time.Millisecond,
		nil,
	)
	if err != nil || !ok || running != 14 || maxR != 15 {
		t.Fatalf("Case B dead PID reap failed: ok=%v running=%d max=%d err=%v", ok, running, maxR, err)
	}

	// Case C: 15/15 full -> ctx cancellation exits cleanly.
	if err := eng.SavePool(makeFullPool(GeminiAppMaxRunningTasks)); err != nil {
		t.Fatalf("SavePool full for cancel: %v", err)
	}
	ctxCancel, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	ok, _, _, err = eng.WaitForGlobalRunningSlot(ctxCancel, time.Now().Add(5*time.Second), 15*time.Millisecond, nil)
	if ok || err == nil {
		t.Fatalf("Case C expected ctx cancellation error, got ok=%v err=%v", ok, err)
	}

	// Case D: 15/15 full -> deadline expires cleanly with ok=false, err=nil.
	ok, running, maxR, err = eng.WaitForGlobalRunningSlot(
		context.Background(),
		time.Now().Add(50*time.Millisecond),
		15*time.Millisecond,
		nil,
	)
	if err != nil || ok || running != 15 || maxR != 15 {
		t.Fatalf("Case D deadline timeout: ok=%v running=%d max=%d err=%v", ok, running, maxR, err)
	}
}

func TestIsTaskLimitReachedError(t *testing.T) {
	positives := []struct {
		name string
		resp HelperResponse
		err  string
	}{
		{
			name: "flag true",
			resp: HelperResponse{TaskLimitReached: true},
		},
		{
			name: "zh full banner in error",
			resp: HelperResponse{Error: "当前正在运行的任务过多（上限：15 个）。请等待部分任务完成后再启动新任务。"},
		},
		{
			name: "zh limit 15 in limit_hint",
			resp: HelperResponse{LimitHint: "上限：15 个"},
		},
		{
			name: "zh wait phrase in errText",
			err:  "派发失败：请等待部分任务完成后再启动新任务",
		},
		{
			name: "en too many running tasks",
			resp: HelperResponse{Error: "Too many running tasks (limit: 15). Please wait."},
		},
		{
			name: "en maximum number of running tasks",
			err:  "Reached maximum number of running tasks in Gemini.app",
		},
		{
			name: "machine code in errText",
			err:  "helper returned task_limit_reached",
		},
	}
	for _, tc := range positives {
		if !IsTaskLimitReachedError(tc.resp, tc.err) {
			t.Errorf("case %q: expected true, got false", tc.name)
		}
	}

	negatives := []struct {
		name string
		resp HelperResponse
		err  string
	}{
		{name: "empty"},
		{name: "normal send error", resp: HelperResponse{Error: "未找到可用的发送按钮(send_button)"}},
		{name: "model rate limit", resp: HelperResponse{RateLimited: true, Error: "已达到此模型的使用上限"}},
		{name: "generic timeout", err: "context deadline exceeded"},
	}
	for _, tc := range negatives {
		if IsTaskLimitReachedError(tc.resp, tc.err) {
			t.Errorf("case %q: expected false, got true", tc.name)
		}
	}
}

func TestTaskLimitReachedDoesNotTripCircuitBreaker(t *testing.T) {
	stateDir := t.TempDir()
	eng := NewEngine(EngineConfig{StateDir: stateDir})
	for i := 0; i < 10; i++ {
		tripped := eng.RegisterOutcome(fmt.Sprintf("run-limit-%d", i), "task-limit-reached")
		if tripped {
			t.Fatalf("RegisterOutcome tripped circuit breaker on iteration %d for task-limit-reached", i)
		}
	}
	if paused, reason := eng.IsPaused(); paused {
		t.Fatalf("engine should not be paused after task-limit-reached events, reason=%q", reason)
	}
}

func TestCreateTaskDirUniqueAcrossConcurrentWorktrees(t *testing.T) {
	const workers = 16
	ids := make(chan string, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		dir := t.TempDir()
		go func(d string) {
			id, _, err := createTaskDir(d)
			if err != nil {
				errs <- err
				return
			}
			ids <- id
		}(dir)
	}
	seen := make(map[string]bool, workers)
	for i := 0; i < workers; i++ {
		select {
		case err := <-errs:
			t.Fatalf("createTaskDir failed: %v", err)
		case id := <-ids:
			if seen[id] {
				t.Fatalf("duplicate task_id generated concurrently across worktrees: %q", id)
			}
			seen[id] = true
		}
	}
}
