package dock

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "init")
	return repo
}

func TestBatchConcurrentWorktreesAndClean(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX /bin/sh fake backend script")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	repo := initTempGitRepo(t)
	stateDir := t.TempDir()
	binDir := t.TempDir()
	fakeCLI := writeFakeScript(t, binDir, "fake-gemini-wt", `echo "worktree task done in $(pwd)"`)
	t.Setenv("AGYMATE_BACKEND_GEMINI_BIN", fakeCLI)

	mgr := NewManager(EngineConfig{
		StateDir: stateDir,
		LogFunc:  func(string, ...any) {},
	})

	tasks := make([]BatchTaskSpec, 4)
	for i := range tasks {
		tasks[i] = BatchTaskSpec{
			Dir:       repo,
			BriefText: "concurrent worktree test",
			Backend:   BackendGeminiCLI,
			Worktree:  true,
			Timeout:   1,
		}
	}

	manifest, err := mgr.StartBatch(context.Background(), BatchSpec{
		BatchID:       "wt-concurrent-test",
		MaxConcurrent: 4,
		Tasks:         tasks,
	})
	if err != nil {
		t.Fatalf("StartBatch failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := mgr.WatchBatch(ctx, manifest.BatchID, 20*time.Second)
	if err != nil {
		t.Fatalf("WatchBatch failed: %v", err)
	}
	if st.Status != "done" || st.Done != 4 || st.Failed != 0 {
		t.Fatalf("expected all 4 worktree tasks done, got %+v", st)
	}

	// Verify all 4 worktree directories exist before cleanup.
	wtParent := filepath.Join(stateDir, "worktrees", "batch-"+manifest.BatchID)
	entries, err := os.ReadDir(wtParent)
	if err != nil || len(entries) != 4 {
		t.Fatalf("expected 4 worktree dirs in %s, got len=%d err=%v", wtParent, len(entries), err)
	}

	cleaned, err := mgr.CleanBatchWorktrees(ctx, manifest.BatchID)
	if err != nil {
		t.Fatalf("CleanBatchWorktrees failed: %v", err)
	}
	if cleaned != 4 {
		t.Fatalf("expected cleaned=4, got %d", cleaned)
	}
	if _, err := os.Stat(wtParent); !os.IsNotExist(err) {
		t.Fatalf("expected batch worktree dir %s removed, stat err=%v", wtParent, err)
	}

	// Verify temporary batch/<id>/* branches were deleted.
	out, err := exec.Command("git", "-C", repo, "branch", "--list", "batch/"+manifest.BatchID+"/*").CombinedOutput()
	if err != nil {
		t.Fatalf("git branch list failed: %v", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("expected temporary batch branches deleted, still found:\n%s", string(out))
	}
}
