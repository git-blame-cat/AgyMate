package dock

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
}
