package dock

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShouldFastFailEarlyLost_DefaultBoundaries(t *testing.T) {
	t.Setenv("AGYMATE_DOCK_EARLY_LOST_SEC", "")

	cases := []struct {
		name                       string
		sinceDispatchSec           float64
		sinceLastArtifactChangeSec float64
		consecutiveLost            int
		resultExists               bool
		want                       bool
	}{
		{
			name:                       "no output, 2 consecutive lost, exact 60s threshold triggers",
			sinceDispatchSec:           60.0,
			sinceLastArtifactChangeSec: 60.0,
			consecutiveLost:            2,
			resultExists:               false,
			want:                       true,
		},
		{
			name:                       "no output, 3 consecutive lost, over 60s triggers",
			sinceDispatchSec:           95.0,
			sinceLastArtifactChangeSec: 100.0,
			consecutiveLost:            3,
			resultExists:               false,
			want:                       true,
		},
		{
			name:                       "no artifact change sentinel (-1) triggers when >=60s and 2 lost",
			sinceDispatchSec:           75.0,
			sinceLastArtifactChangeSec: -1.0,
			consecutiveLost:            2,
			resultExists:               false,
			want:                       true,
		},
		{
			name:                       "only 1 consecutive lost does not trigger",
			sinceDispatchSec:           90.0,
			sinceLastArtifactChangeSec: 90.0,
			consecutiveLost:            1,
			resultExists:               false,
			want:                       false,
		},
		{
			name:                       "zero consecutive lost does not trigger",
			sinceDispatchSec:           120.0,
			sinceLastArtifactChangeSec: 120.0,
			consecutiveLost:            0,
			resultExists:               false,
			want:                       false,
		},
		{
			name:                       "under 60s since dispatch does not trigger",
			sinceDispatchSec:           59.9,
			sinceLastArtifactChangeSec: 59.9,
			consecutiveLost:            2,
			resultExists:               false,
			want:                       false,
		},
		{
			name:                       "result.md exists never triggers fast-fail",
			sinceDispatchSec:           180.0,
			sinceLastArtifactChangeSec: 180.0,
			consecutiveLost:            5,
			resultExists:               true,
			want:                       false,
		},
		{
			name:                       "recent file write in task dir does not trigger",
			sinceDispatchSec:           90.0,
			sinceLastArtifactChangeSec: 12.0,
			consecutiveLost:            3,
			resultExists:               false,
			want:                       false,
		},
		{
			name:                       "post-dispatch file write even >60s ago does not trigger",
			sinceDispatchSec:           150.0,
			sinceLastArtifactChangeSec: 80.0,
			consecutiveLost:            3,
			resultExists:               false,
			want:                       false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := shouldFastFailEarlyLost(
				tc.sinceDispatchSec,
				tc.sinceLastArtifactChangeSec,
				tc.consecutiveLost,
				tc.resultExists,
			)
			if got != tc.want {
				t.Fatalf("shouldFastFailEarlyLost(dispatch=%.1f, artifact=%.1f, lost=%d, result=%v) = %v, want %v",
					tc.sinceDispatchSec, tc.sinceLastArtifactChangeSec, tc.consecutiveLost, tc.resultExists, got, tc.want)
			}
		})
	}
}

func TestShouldFastFailEarlyLost_EnvOverride(t *testing.T) {
	t.Run("custom shorter threshold", func(t *testing.T) {
		t.Setenv("AGYMATE_DOCK_EARLY_LOST_SEC", "25")
		if shouldFastFailEarlyLost(24.9, 24.9, 2, false) {
			t.Fatalf("expected false below custom 25s threshold")
		}
		if !shouldFastFailEarlyLost(25.0, 25.0, 2, false) {
			t.Fatalf("expected true at custom 25s threshold")
		}
		if shouldFastFailEarlyLost(30.0, 10.0, 2, false) {
			t.Fatalf("expected false when recent artifact change exists under custom threshold")
		}
	})

	t.Run("custom longer threshold", func(t *testing.T) {
		t.Setenv("AGYMATE_DOCK_EARLY_LOST_SEC", "120")
		if shouldFastFailEarlyLost(90.0, 90.0, 3, false) {
			t.Fatalf("expected false below custom 120s threshold")
		}
		if !shouldFastFailEarlyLost(120.0, 125.0, 2, false) {
			t.Fatalf("expected true at custom 120s threshold")
		}
	})

	t.Run("invalid and non-positive values fall back to default 60s", func(t *testing.T) {
		for _, bad := range []string{"not-a-number", "0", "-15", "NaN", "Inf"} {
			t.Setenv("AGYMATE_DOCK_EARLY_LOST_SEC", bad)
			if shouldFastFailEarlyLost(59.0, 59.0, 2, false) {
				t.Fatalf("env=%q: expected fallback to 60s (false at 59s)", bad)
			}
			if !shouldFastFailEarlyLost(60.0, 60.0, 2, false) {
				t.Fatalf("env=%q: expected fallback to 60s (true at 60s)", bad)
			}
		}
	})
}

func TestEngineRun_EarlyLostFastRedispatchAndFastExit(t *testing.T) {
	t.Setenv("AGYMATE_DOCK_EARLY_LOST_SEC", "0.25")
	t.Setenv("GEMINI_APP_RUN_CONTINUE_CHECK_SEC", "0.2")
	t.Setenv("GEMINI_APP_RUN_CONV_LOST_SEC", "600")
	t.Setenv("GEMINI_APP_RUN_BACKUP_WINDOW_SEC", "0")
	t.Setenv("GEMINI_APP_DISABLE_SESSION_GUARDIAN", "1")

	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "proj")
	stateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(projDir, 0o700); err != nil {
		t.Fatal(err)
	}
	counterFile := filepath.Join(tmp, "dispatch_count")
	argsLogFile := filepath.Join(tmp, "dispatch_args.log")

	helperPath := filepath.Join(tmp, "fake-helper.sh")
	script := `#!/bin/sh
cmd="$1"
case "$cmd" in
  resolve-mount)
    echo '{"ok":true,"folder_mode":"exact","mount_dir":"` + projDir + `"}'
    exit 0
    ;;
  dispatch)
    echo "$*" >> "` + argsLogFile + `"
    c=0
    if [ -f "` + counterFile + `" ]; then
      c=$(cat "` + counterFile + `")
    fi
    c=$((c + 1))
    echo "$c" > "` + counterFile + `"
    echo "{\"ok\":true,\"conv_id\":\"conv-early-$c\",\"mount_dir\":\"` + projDir + `\",\"dispatch_mode\":\"new_menu\"}"
    exit 0
    ;;
  conv-status)
    echo '{"ok":true,"conv_found":false,"in_progress":false,"needs_attention":false}'
    exit 0
    ;;
  *)
    echo '{"ok":true}'
    exit 0
    ;;
esac
`
	if err := os.WriteFile(helperPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var logs []string
	eng := NewEngine(EngineConfig{
		StateDir:  stateDir,
		HelperBin: helperPath,
		LogFunc: func(format string, args ...any) {
			logs = append(logs, format)
		},
	})

	res := eng.Run(context.Background(), RunOptions{
		Dir:        projDir,
		BriefText:  "test early lost fast fail",
		TimeoutMin: 1,
		PollSec:    0.05,
	})

	if res.ExitCode != ExitConvLost {
		t.Fatalf("expected ExitConvLost (%d), got %d (status=%s err=%s)", ExitConvLost, res.ExitCode, res.Status, res.Error)
	}
	if res.AppState != "lost" {
		t.Fatalf("expected AppState=lost, got %q", res.AppState)
	}
	if res.ElapsedSec >= 30 {
		t.Fatalf("expected fast convergence well under 600s, took %.2fs", res.ElapsedSec)
	}

	rawArgs, err := os.ReadFile(argsLogFile)
	if err != nil {
		t.Fatalf("read dispatch args log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 1 initial dispatch + 1 --new-conv auto-redispatch (2 total), got %d:\n%s", len(lines), string(rawArgs))
	}
	if !strings.Contains(lines[1], "--new-conv") {
		t.Fatalf("expected auto-redispatch to pass --new-conv, got: %s", lines[1])
	}
	if !strings.Contains(res.Error, "早期失联") {
		t.Fatalf("expected clear Chinese early-lost error message, got: %q", res.Error)
	}
}
