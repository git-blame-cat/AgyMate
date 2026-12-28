package dock

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCLIBackendOutputCapped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX /bin/sh fake backend script")
	}
	isolateBackendEnv(t)

	origCap := cliBackendOutputCap
	cliBackendOutputCap = 4096
	t.Cleanup(func() { cliBackendOutputCap = origCap })

	binDir := t.TempDir()
	// Emit 32KB of 'A' characters to stdout.
	noisyScript := writeFakeScript(t, binDir, "fake-gemini-noisy", `dd if=/dev/zero bs=1024 count=32 2>/dev/null | tr '\0' 'A'`)
	t.Setenv("AGYMATE_BACKEND_GEMINI_BIN", noisyScript)

	eng := NewEngine(EngineConfig{StateDir: t.TempDir()})
	res := NewCLIBackend(BackendGeminiCLI).Run(context.Background(), eng, RunOptions{
		Dir:       t.TempDir(),
		BriefText: "测试输出封顶",
	})
	if res.ExitCode != ExitOK || res.Status != "done" {
		t.Fatalf("expected done, got %+v", res)
	}
	// ResultText includes capped stdout (<= 4096B) plus appended "\nDONE\n".
	if len(res.ResultText) > 4096+64 {
		t.Fatalf("expected stdout capped near 4096B, got len=%d", len(res.ResultText))
	}
}

func TestCLIBackendCancelKillsProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX /bin/sh process group")
	}
	isolateBackendEnv(t)

	binDir := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	script := writeFakeScript(t, binDir, "fake-claude-pg", `
sleep 30 &
echo $! > "`+pidFile+`"
wait
`)
	t.Setenv("AGYMATE_BACKEND_CLAUDE_BIN", script)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	eng := NewEngine(EngineConfig{StateDir: t.TempDir()})
	resCh := make(chan RunResult, 1)
	go func() {
		resCh <- NewCLIBackend(BackendClaude).Run(ctx, eng, RunOptions{
			Dir:        t.TempDir(),
			BriefText:  "测试取消清理进程组",
			TimeoutMin: 1,
		})
	}()

	// Wait until child PID file is written.
	var childPID int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(pidFile); err == nil {
			if p, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && p > 0 {
				childPID = p
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if childPID == 0 {
		t.Fatal("timed out waiting for child process PID")
	}

	cancel()

	var res RunResult
	select {
	case res = <-resCh:
	case <-time.After(5 * time.Second):
		t.Fatal("CLIBackend.Run did not return promptly after ctx cancel")
	}
	if res.ExitCode != ExitInterrupted || res.Status != "cancelled" {
		t.Fatalf("expected ExitInterrupted/cancelled, got %+v", res)
	}

	// Child process in the same process group must be terminated.
	killDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(killDeadline) {
		if !PIDAlive(childPID) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("child process %d is still alive after CLIBackend cancel", childPID)
}
