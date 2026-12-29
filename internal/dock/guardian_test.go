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

func TestIsTrustedGuardianActive(t *testing.T) {
	dir := t.TempDir()

	// Missing guardian.json -> false
	if IsTrustedGuardianActive(dir, 30*time.Second) {
		t.Fatal("expected false when guardian.json does not exist")
	}

	writeStatus := func(obj map[string]any) {
		t.Helper()
		raw, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "guardian.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Live trusted guardian with fresh timestamp -> true
	writeStatus(map[string]any{
		"pid":        os.Getpid(),
		"state":      "running",
		"trusted":    true,
		"updated_at": time.Now().Format(time.RFC3339),
	})
	if !IsTrustedGuardianActive(dir, 30*time.Second) {
		t.Fatal("expected true for live trusted guardian with fresh heartbeat")
	}

	// waiting_tcc -> false
	writeStatus(map[string]any{
		"pid":        os.Getpid(),
		"state":      "waiting_tcc",
		"trusted":    false,
		"updated_at": time.Now().Format(time.RFC3339),
	})
	if IsTrustedGuardianActive(dir, 30*time.Second) {
		t.Fatal("expected false for waiting_tcc guardian")
	}

	// Stale heartbeat -> false
	writeStatus(map[string]any{
		"pid":        os.Getpid(),
		"state":      "running",
		"trusted":    true,
		"updated_at": time.Now().Add(-2 * time.Minute).Format(time.RFC3339),
	})
	if IsTrustedGuardianActive(dir, 30*time.Second) {
		t.Fatal("expected false for stale guardian heartbeat")
	}
}

func TestGuardianHelperArgs(t *testing.T) {
	eng := NewEngine(EngineConfig{StateDir: "/tmp/test-dock-state"})
	args := eng.guardianHelperArgs(2*time.Second, "all", "/tmp/policy.json", true)
	if len(args) == 0 || args[0] != "guardian" {
		t.Fatalf("unexpected args: %v", args)
	}
	for _, want := range []string{"--policy", "/tmp/policy.json", "--state-dir", "/tmp/test-dock-state", "--sweep-sec", "2", "--mode", "all", "--exit-if-locked"} {
		if !slices.Contains(args, want) {
			t.Fatalf("expected %q in args %v", want, args)
		}
	}

	// Minimum sweep clamp (0.1s -> 0.5s), unknown scope omitted, exitIfLocked=false omitted
	argsMin := eng.guardianHelperArgs(100*time.Millisecond, "invalid", "/tmp/policy.json", false)
	if !slices.Contains(argsMin, "0.5") {
		t.Fatalf("expected clamped sweep-sec 0.5 in %v", argsMin)
	}
	if slices.Contains(argsMin, "--mode") {
		t.Fatalf("did not expect --mode for invalid scope in %v", argsMin)
	}
	if slices.Contains(argsMin, "--exit-if-locked") {
		t.Fatalf("did not expect --exit-if-locked when false in %v", argsMin)
	}
}

func TestSetGuardianModePolicyDefaults(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("AGYMATE_CONFIG", filepath.Join(cfgDir, "config.json"))

	path, err := SetGuardianMode("managed")
	if err != nil {
		t.Fatalf("SetGuardianMode(managed) failed: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read policy failed: %v", err)
	}
	var policy map[string]any
	if err := json.Unmarshal(raw, &policy); err != nil {
		t.Fatalf("unmarshal policy failed: %v", err)
	}
	if policy["mode"] != "managed" {
		t.Fatalf("expected mode=managed, got %v", policy["mode"])
	}
	if got, ok := policy["debounce_ms"].(float64); !ok || got != 50 {
		t.Fatalf("expected debounce_ms=50, got %v", policy["debounce_ms"])
	}
	if got, ok := policy["sweep_interval_sec"].(float64); !ok || got != 2 {
		t.Fatalf("expected sweep_interval_sec=2, got %v", policy["sweep_interval_sec"])
	}

	// Switching mode preserves existing fields (e.g. debounce_ms)
	if _, err := SetGuardianMode("all"); err != nil {
		t.Fatalf("SetGuardianMode(all) failed: %v", err)
	}
	raw2, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read policy 2 failed: %v", err)
	}
	var policy2 map[string]any
	if err := json.Unmarshal(raw2, &policy2); err != nil {
		t.Fatalf("unmarshal policy 2 failed: %v", err)
	}
	if policy2["mode"] != "all" {
		t.Fatalf("expected mode=all, got %v", policy2["mode"])
	}
	if got, ok := policy2["debounce_ms"].(float64); !ok || got != 50 {
		t.Fatalf("expected preserved debounce_ms=50, got %v", policy2["debounce_ms"])
	}
}

func TestApprovalTimestamp(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	if got := approvalTimestamp(map[string]any{"ts": now.Format(time.RFC3339)}); got != now.Unix() {
		t.Fatalf("RFC3339 parse mismatch: got %d want %d", got, now.Unix())
	}
	if got := approvalTimestamp(map[string]any{"ts": float64(1700000000)}); got != 1700000000 {
		t.Fatalf("float64 parse mismatch: got %d", got)
	}
	if got := approvalTimestamp(map[string]any{"ts_unix": int64(1700000123)}); got != 1700000123 {
		t.Fatalf("int64 parse mismatch: got %d", got)
	}
}

func TestLaunchAgentPlatformGuard(t *testing.T) {
	if err := checkLaunchAgentPlatform("darwin"); err != nil {
		t.Fatalf("expected darwin allowed, got %v", err)
	}
	for _, goos := range []string{"linux", "windows"} {
		err := checkLaunchAgentPlatform(goos)
		if err == nil || !strings.Contains(err.Error(), "macOS") || !strings.Contains(err.Error(), goos) {
			t.Fatalf("expected Chinese macOS-only error for %s, got %v", goos, err)
		}
	}
	if runtime.GOOS != "darwin" {
		if _, err := InstallGuardianLaunchAgent("2s", "managed"); err == nil {
			t.Fatalf("expected InstallGuardianLaunchAgent error on %s", runtime.GOOS)
		}
		if err := UninstallGuardianLaunchAgent(); err == nil {
			t.Fatalf("expected UninstallGuardianLaunchAgent error on %s", runtime.GOOS)
		}
	} else {
		if _, err := InstallGuardianLaunchAgent("10ms", "managed"); err == nil {
			t.Fatalf("expected invalid interval error")
		}
		if _, err := InstallGuardianLaunchAgent("2s", "invalid-scope"); err == nil {
			t.Fatalf("expected invalid scope error")
		}
	}
}

func TestRunGuardianDaemonBuiltinWindowsUIA(t *testing.T) {
	orig := builtinHelperRunner
	t.Cleanup(func() { builtinHelperRunner = orig })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var gotArgs []string
	var gotTimeout time.Duration
	called := make(chan struct{}, 1)

	builtinHelperRunner = func(rctx context.Context, args []string, timeout time.Duration) (int, HelperResponse, bool) {
		gotArgs = append([]string(nil), args...)
		gotTimeout = timeout
		select {
		case called <- struct{}{}:
		default:
		}
		<-rctx.Done()
		return ExitOK, HelperResponse{OK: true, Code: ExitOK}, true
	}

	eng := NewEngine(EngineConfig{
		StateDir:  t.TempDir(),
		HelperBin: BuiltinWindowsUIAHelper,
	})

	errCh := make(chan error, 1)
	go func() {
		errCh <- eng.RunGuardianDaemon(ctx, 1500*time.Millisecond, "pause", filepath.Join(t.TempDir(), "missing-policy.json"))
	}()

	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatal("builtinHelperRunner was not invoked by RunGuardianDaemon")
	}
	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("RunGuardianDaemon returned unexpected error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunGuardianDaemon did not exit promptly on ctx cancel")
	}

	if len(gotArgs) == 0 || gotArgs[0] != "guardian-loop" {
		t.Fatalf("expected guardian-loop subcommand, got %v", gotArgs)
	}
	if !slices.Contains(gotArgs, "--interval") || !slices.Contains(gotArgs, "1.5") {
		t.Fatalf("expected --interval 1.5 in %v", gotArgs)
	}
	if !slices.Contains(gotArgs, "--dry-run") {
		t.Fatalf("expected --dry-run when scope=pause, got %v", gotArgs)
	}
	if gotTimeout != 0 {
		t.Fatalf("expected timeout=0 (ctx-controlled) for guardian-loop, got %v", gotTimeout)
	}
}

func TestStartSessionGuardianBuiltinWindowsUIA(t *testing.T) {
	orig := builtinHelperRunner
	t.Cleanup(func() { builtinHelperRunner = orig })

	cfgDir := t.TempDir()
	t.Setenv("AGYMATE_CONFIG", filepath.Join(cfgDir, "config.json"))
	if _, err := SetGuardianMode("managed"); err != nil {
		t.Fatalf("SetGuardianMode failed: %v", err)
	}

	if supportsSessionGuardian("linux", "/usr/bin/fake") {
		t.Fatal("linux external helper should not be supported for session guardian")
	}
	if !supportsSessionGuardian("windows", `C:\helper.exe`) || !supportsSessionGuardian("darwin", "/usr/bin/helper") {
		t.Fatal("darwin/windows external helper should be supported")
	}

	started := make(chan []string, 1)
	exited := make(chan struct{})
	builtinHelperRunner = func(rctx context.Context, args []string, _ time.Duration) (int, HelperResponse, bool) {
		started <- append([]string(nil), args...)
		<-rctx.Done()
		close(exited)
		return ExitOK, HelperResponse{OK: true, Code: ExitOK}, true
	}

	if !supportsSessionGuardian("windows", BuiltinWindowsUIAHelper) {
		t.Fatal("BuiltinWindowsUIAHelper should be supported when builtinHelperRunner is set")
	}

	eng := NewEngine(EngineConfig{
		StateDir:  t.TempDir(),
		HelperBin: BuiltinWindowsUIAHelper,
	})

	stop, ok := eng.StartSessionGuardian(context.Background())
	if !ok || stop == nil {
		t.Fatal("expected StartSessionGuardian to succeed with BuiltinWindowsUIAHelper")
	}

	select {
	case args := <-started:
		if len(args) == 0 || args[0] != "guardian-loop" {
			t.Fatalf("expected guardian-loop args, got %v", args)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("StartSessionGuardian did not launch builtinHelperRunner")
	}

	stop()
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("StartSessionGuardian stop() did not cancel builtinHelperRunner")
	}

	// Idempotent stop must not panic or block.
	stop()

	// Restrictive policy (pause) must prevent StartSessionGuardian from starting.
	if _, err := SetGuardianMode("pause"); err != nil {
		t.Fatalf("SetGuardianMode(pause) failed: %v", err)
	}
	if s2, ok2 := eng.StartSessionGuardian(context.Background()); ok2 || s2 != nil {
		t.Fatal("expected StartSessionGuardian to refuse starting under pause policy")
	}
}

func TestStateWriteWarnHelpers(t *testing.T) {
	// Point stateDir to a regular file so SavePool / AppendConvLedger / writeSwarmState fail deterministically.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	var logs []string
	eng := NewEngine(EngineConfig{
		StateDir: blocker,
		LogFunc: func(format string, args ...any) {
			logs = append(logs, strings.TrimSpace(format))
		},
	})
	eng.savePoolWarn(&PoolState{Conversations: map[string]*PoolEntry{}}, "unit-save-pool")
	eng.appendConvLedgerWarn(ConvLedgerEntry{ConvID: "sidebar.conversation.c1", Status: "done"}, "unit-append-ledger")
	writeSwarmStateWarn(eng.logf, blocker, SwarmRunState{RunID: "r1"}, "unit-write-swarm")

	if len(logs) != 3 {
		t.Fatalf("expected 3 warning log calls, got %d: %v", len(logs), logs)
	}
	if !strings.Contains(logs[0], "SavePool") || !strings.Contains(logs[1], "AppendConvLedger") || !strings.Contains(logs[2], "writeSwarmState") {
		t.Fatalf("unexpected warning log templates: %v", logs)
	}
}
