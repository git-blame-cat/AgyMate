package dock

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBatchIDPathTraversalRejectedAcrossAllEntryPoints(t *testing.T) {
	stateDir := t.TempDir()
	projectDir := t.TempDir()
	mgr := NewManager(EngineConfig{StateDir: stateDir})

	// Seed a sensitive file outside batches/ that traversal attempts try to read/clobber.
	secretPath := filepath.Join(stateDir, "secret.json")
	if err := os.WriteFile(secretPath, []byte(`{"batch_id":"secret","tasks":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	badIDs := []string{
		"../secret",
		"../../etc/passwd",
		"/tmp/escape",
		".",
		"..",
		"-leading-dash",
		".hidden",
		"sub/dir",
		`sub\dir`,
		"foo..bar",
		"bad\x00id",
		"   ",
	}

	for _, bad := range badIDs {
		if _, err := mgr.StartBatch(context.Background(), BatchSpec{
			BatchID:     bad,
			AllowLegacy: true,
			Tasks:       []BatchTaskSpec{{Dir: projectDir, BriefText: "hello"}},
		}); err == nil {
			// Empty/whitespace triggers auto-generation; all non-blank invalid IDs must fail.
			if strings.TrimSpace(bad) != "" {
				t.Fatalf("StartBatch(%q) must fail, got nil", bad)
			}
		}
		if _, err := mgr.ReadBatch(bad); err == nil {
			t.Fatalf("ReadBatch(%q) must fail, got nil", bad)
		}
		if _, err := mgr.WatchBatch(context.Background(), bad, time.Second); err == nil {
			t.Fatalf("WatchBatch(%q) must fail, got nil", bad)
		}
		if _, err := mgr.CancelBatch(context.Background(), bad); err == nil {
			t.Fatalf("CancelBatch(%q) must fail, got nil", bad)
		}
		if _, err := mgr.WatchResearch(context.Background(), bad, time.Second); err == nil {
			t.Fatalf("WatchResearch(%q) must fail, got nil", bad)
		}
	}

	// Symlink inside batches/ escaping to secretPath must also be rejected.
	batchesDir := filepath.Join(stateDir, "batches")
	if err := os.MkdirAll(batchesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(batchesDir, "sym-escape.json")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := mgr.ReadBatch("sym-escape"); err == nil {
		t.Fatal("ReadBatch must reject symlink escaping batches/")
	}
}

func TestSwarmRunIDAndTaskIDPathTraversalRejected(t *testing.T) {
	root := t.TempDir()
	mgr := NewManager(EngineConfig{StateDir: t.TempDir()})

	// Seed an outside state.json to ensure traversal cannot read it.
	outsideDir := filepath.Join(root, "outside")
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "state.json"), []byte(`{"run_id":"outside"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	badRunIDs := []string{
		"../outside",
		"../../etc",
		"/tmp/pwn",
		".",
		"..",
		"-bad",
		".hidden",
		"a/b",
		`a\b`,
		"run..id",
	}
	validPlan := SwarmPlan{
		Goal:        "test",
		ProjectRoot: root,
		Tasks:       []SwarmTask{{ID: "task-1", BriefText: "ok"}},
	}
	for _, bad := range badRunIDs {
		if _, err := SwarmStateDirSafe(root, bad); err == nil {
			t.Fatalf("SwarmStateDirSafe(%q) must fail", bad)
		}
		if _, err := mgr.RunSwarm(context.Background(), validPlan, bad, false, true); err == nil {
			t.Fatalf("RunSwarm(%q) must fail", bad)
		}
		if _, err := LoadSwarmRun(root, bad); err == nil {
			t.Fatalf("LoadSwarmRun(%q) must fail", bad)
		}
		if _, err := ReadSwarmBoard(root, bad, 10); err == nil {
			t.Fatalf("ReadSwarmBoard(%q) must fail", bad)
		}
	}

	// Task IDs & owned paths traversal must be blocked in ValidateSwarmPlan.
	for _, badTaskID := range []string{"../escape", "a/b", "..", "-flag", ".dot"} {
		p := SwarmPlan{
			Goal:        "bad-task",
			ProjectRoot: root,
			Tasks:       []SwarmTask{{ID: badTaskID, BriefText: "x"}},
		}
		if err := ValidateSwarmPlan(p); err == nil {
			t.Fatalf("ValidateSwarmPlan must reject task ID %q", badTaskID)
		}
	}
	for _, badOwned := range []string{"../secret", "/etc/passwd", "src/../../outside"} {
		p := SwarmPlan{
			Goal:        "bad-owned",
			ProjectRoot: root,
			Tasks:       []SwarmTask{{ID: "task-1", BriefText: "x", OwnedPaths: []string{badOwned}}},
		}
		if err := ValidateSwarmPlan(p); err == nil {
			t.Fatalf("ValidateSwarmPlan must reject owned_path %q", badOwned)
		}
	}

	// Symlink escape inside .gemini-swarm must also be rejected.
	swarmRoot := filepath.Join(root, ".gemini-swarm")
	if err := os.MkdirAll(swarmRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(swarmRoot, "sym-run")); err == nil {
		if _, err := LoadSwarmRun(root, "sym-run"); err == nil {
			t.Fatal("LoadSwarmRun must reject symlink escaping .gemini-swarm")
		}
	}
}

func TestResearchPathBoundariesAndTopicsFileValidation(t *testing.T) {
	// 1. Unsafe OutDir values must be rejected.
	home := t.TempDir()
	t.Setenv("HOME", home)
	regularFile := filepath.Join(home, "not-a-dir.txt")
	if err := os.WriteFile(regularFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, badOut := range []string{"/", home, "/etc", regularFile, filepath.Join(home, "bad\x00dir")} {
		if _, _, err := BuildResearchBatch(ResearchOptions{
			Topics: []string{"Go security"},
			OutDir: badOut,
		}); err == nil {
			t.Fatalf("BuildResearchBatch must reject unsafe OutDir %q", badOut)
		}
	}

	// 2. LoadResearchTopicsFile validates regular file, comments, limits, and NUL bytes.
	dir := t.TempDir()
	if _, err := LoadResearchTopicsFile(dir); err == nil {
		t.Fatal("LoadResearchTopicsFile must reject directory")
	}
	topicsPath := filepath.Join(dir, "topics.txt")
	if err := os.WriteFile(topicsPath, []byte("# comment\n\nTopic One\nTopic Two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	topics, err := LoadResearchTopicsFile(topicsPath)
	if err != nil || len(topics) != 2 || topics[0] != "Topic One" || topics[1] != "Topic Two" {
		t.Fatalf("unexpected topics: %v err=%v", topics, err)
	}

	// Too many topics must fail.
	var tooMany strings.Builder
	for i := 0; i < maxResearchTopicsCount+5; i++ {
		tooMany.WriteString("topic\n")
	}
	tooManyPath := filepath.Join(dir, "many.txt")
	if err := os.WriteFile(tooManyPath, []byte(tooMany.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadResearchTopicsFile(tooManyPath); err == nil {
		t.Fatal("LoadResearchTopicsFile must reject topic count above limit")
	}

	// 3. WatchResearch must refuse to write outside outDir even if brief.md is tampered.
	stateDir := t.TempDir()
	outDir := filepath.Join(t.TempDir(), "research-out")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		t.Fatal(err)
	}
	victimPath := filepath.Join(filepath.Dir(outDir), "victim.md")

	taskDir := filepath.Join(outDir, ".gemini-task", "task-r1")
	if err := os.MkdirAll(taskDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tamperedBrief := filepath.Join(taskDir, "brief.md")
	_ = os.WriteFile(tamperedBrief, []byte("# 深度调研任务：Evil\n- 报告输出路径（绝对路径）：`"+victimPath+"`\n"), 0o600)
	resFile := filepath.Join(taskDir, "result.md")
	_ = os.WriteFile(resFile, []byte("summary\nDONE\n"), 0o600)

	mgr := NewManager(EngineConfig{StateDir: stateDir})
	_ = WriteJSONAtomic(filepath.Join(stateDir, "batches", "research-test.json"), BatchManifest{
		BatchID: "research-test",
		OutDir:  outDir,
		Tasks: []BatchTaskRecord{
			{TaskID: "task-r1", Dir: outDir, Name: "evil"},
		},
	}, 0o600)
	_ = WriteJSONAtomic(filepath.Join(stateDir, "tasks", "task-r1.json"), TaskState{
		TaskID:     "task-r1",
		Status:     "done",
		Dir:        outDir,
		BriefCopy:  tamperedBrief,
		ResultPath: resFile,
	}, 0o600)

	res, err := mgr.WatchResearch(context.Background(), "research-test", 5*time.Second)
	if err != nil {
		t.Fatalf("WatchResearch failed: %v", err)
	}
	if _, serr := os.Stat(victimPath); !os.IsNotExist(serr) {
		t.Fatalf("WatchResearch must NOT write to escaped path %s", victimPath)
	}
	if len(res.Items) != 1 || res.Items[0].ReportPath != "" {
		t.Fatalf("escaped report path must be dropped, got %+v", res.Items)
	}
	if res.IndexPath != filepath.Join(CanonicalPath(outDir), "INDEX.md") {
		t.Fatalf("expected INDEX.md inside outDir, got %q", res.IndexPath)
	}
}

func TestGuardianFailClosedPolicyEvaluation(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("AGYMATE_CONFIG", filepath.Join(cfgDir, "config.json"))
	polPath := GuardianPolicyPath()
	eng := NewEngine(EngineConfig{StateDir: t.TempDir()})

	// 1. Corrupted JSON -> fail-closed to pause.
	if err := os.WriteFile(polPath, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := ResolveEffectiveGuardianPolicy(polPath)
	if !st.FailClosed || st.EffectiveMode != "pause" || st.HelperMode != "pause" || st.AllowAutoApprove {
		t.Fatalf("corrupted JSON must fail closed to pause, got %+v", st)
	}
	args := eng.guardianHelperArgs(2*time.Second, "all", polPath, false)
	if !slices.Contains(args, "--mode") || !slices.Contains(args, "pause") || slices.Contains(args, "all") {
		t.Fatalf("corrupted policy must force --mode pause even if scope=all, got %v", args)
	}
	if _, err := eng.ApproveAll(context.Background(), "all", polPath, false); err == nil {
		t.Fatal("ApproveAll must refuse when policy is corrupted")
	}

	// 2. Unknown mode -> fail-closed to pause.
	if err := os.WriteFile(polPath, []byte(`{"mode":"yolo-bypass"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st = ResolveEffectiveGuardianPolicy(polPath)
	if !st.FailClosed || st.EffectiveMode != "pause" || st.AllowAutoApprove {
		t.Fatalf("unknown mode must fail closed to pause, got %+v", st)
	}

	// 3. Missing mode -> fail-closed to pause.
	if err := os.WriteFile(polPath, []byte(`{"debounce_ms":50}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st = ResolveEffectiveGuardianPolicy(polPath)
	if !st.FailClosed || st.EffectiveMode != "pause" || st.AllowAutoApprove {
		t.Fatalf("missing mode must fail closed to pause, got %+v", st)
	}

	// 4. World-writable permissions on Unix -> fail-closed to pause.
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(polPath, []byte(`{"mode":"all"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(polPath, 0o666); err != nil {
			t.Fatal(err)
		}
		st = ResolveEffectiveGuardianPolicy(polPath)
		if !st.FailClosed || st.EffectiveMode != "pause" || st.AllowAutoApprove {
			t.Fatalf("world-writable policy must fail closed to pause, got %+v", st)
		}
		_ = os.Chmod(polPath, 0o600)
	}

	// 5. Restrictive modes ("off", "pause", "strict") map to helper pause & refuse non-dry-run ApproveAll.
	for _, restrictive := range []string{"off", "pause", "strict"} {
		if _, err := SetGuardianMode(restrictive); err != nil {
			t.Fatalf("SetGuardianMode(%q): %v", restrictive, err)
		}
		st = ResolveEffectiveGuardianPolicy(polPath)
		if st.FailClosed || st.HelperMode != "pause" || st.AllowAutoApprove {
			t.Fatalf("mode %q must map to helper pause and AllowAutoApprove=false, got %+v", restrictive, st)
		}
		args = eng.guardianHelperArgs(2*time.Second, "all", polPath, false)
		if !slices.Contains(args, "pause") || slices.Contains(args, "all") {
			t.Fatalf("mode %q must force --mode pause in helper args, got %v", restrictive, args)
		}
		if _, err := eng.ApproveAll(context.Background(), "managed", polPath, false); err == nil {
			t.Fatalf("ApproveAll must refuse in mode %q", restrictive)
		}
	}

	// 6. SetGuardianAuto(true) -> SetGuardianAuto(false) clears auto_session overrides.
	if _, err := SetGuardianAuto(true); err != nil {
		t.Fatalf("SetGuardianAuto(true): %v", err)
	}
	if _, err := SetGuardianAuto(false); err != nil {
		t.Fatalf("SetGuardianAuto(false): %v", err)
	}
	raw, err := os.ReadFile(polPath)
	if err != nil {
		t.Fatal(err)
	}
	var pol map[string]any
	if err := json.Unmarshal(raw, &pol); err != nil {
		t.Fatal(err)
	}
	if pol["mode"] != "managed" {
		t.Fatalf("expected managed after disabling auto, got %v", pol["mode"])
	}
	for _, k := range []string{"tool_run", "permission_card", "remote_network"} {
		if _, exists := pol[k]; exists {
			t.Fatalf("expected %s cleared after SetGuardianAuto(false), got %v", k, pol[k])
		}
	}

	// 7. InstallGuardianLaunchAgent rejects bad scope / interval.
	if _, err := InstallGuardianLaunchAgent("2s", "evil;rm"); err == nil {
		t.Fatal("InstallGuardianLaunchAgent must reject invalid scope")
	}
	if _, err := InstallGuardianLaunchAgent("not-a-duration", "managed"); err == nil {
		t.Fatal("InstallGuardianLaunchAgent must reject invalid interval")
	}
}

func TestListAllTasksCacheTracksUpdatesAndDeletions(t *testing.T) {
	stateDir := t.TempDir()
	eng := NewEngine(EngineConfig{StateDir: stateDir})
	taskFile := filepath.Join(stateDir, "tasks", "task-c1.json")

	if err := WriteJSONAtomic(taskFile, TaskState{TaskID: "task-c1", Status: "running", PID: 10}, 0o600); err != nil {
		t.Fatal(err)
	}
	tasks := eng.ListAllTasks()
	if len(tasks) != 1 || tasks[0].Status != "running" {
		t.Fatalf("initial ListAllTasks mismatch: %+v", tasks)
	}

	// Second call hits cache.
	tasks2 := eng.ListAllTasks()
	if len(tasks2) != 1 || tasks2[0].Status != "running" {
		t.Fatalf("cached ListAllTasks mismatch: %+v", tasks2)
	}

	// Modify content & mtime -> cache must refresh immediately.
	if err := WriteJSONAtomic(taskFile, TaskState{TaskID: "task-c1", Status: "done", PID: 10, Error: "updated-ok"}, 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(taskFile, future, future)

	tasks3 := eng.ListAllTasks()
	if len(tasks3) != 1 || tasks3[0].Status != "done" {
		t.Fatalf("updated ListAllTasks mismatch: %+v", tasks3)
	}

	// Delete file -> cache must drop entry.
	_ = os.Remove(taskFile)
	tasks4 := eng.ListAllTasks()
	if len(tasks4) != 0 {
		t.Fatalf("expected 0 tasks after deletion, got %+v", tasks4)
	}
}
