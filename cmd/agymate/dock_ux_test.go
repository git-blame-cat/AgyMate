package main

import (
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

func TestFormatDockCheckRemediationGuidance(t *testing.T) {
	bFalse := false
	bTrue := true
	// 1. Missing Xcode CLT + missing TCC -> actionable one-liners.
	platNoSwift := dock.PlatformInfo{Supported: true, AppInstalled: true, SwiftcPath: ""}
	hints := formatDockCheckRemediation(platNoSwift, 1, dock.HelperResponse{OK: false, Trusted: &bFalse, Error: "未检测到 swiftc"}, false, nil)
	joined := strings.Join(hints, "\n")
	if !strings.Contains(joined, "xcode-select --install") {
		t.Fatalf("expected xcode-select hint, got:\n%s", joined)
	}
	if !strings.Contains(joined, "Privacy_Accessibility") {
		t.Fatalf("expected accessibility hint, got:\n%s", joined)
	}

	// 2. Check OK but missing connected folders, missing shell-mcp, and guardian fail-closed.
	platOK := dock.PlatformInfo{Supported: true, AppInstalled: true, SwiftcPath: "/usr/bin/swiftc", HelperBuilt: true}
	hintsOK := formatDockCheckRemediation(
		platOK,
		0,
		dock.HelperResponse{OK: true, Trusted: &bTrue, ConnectedFolders: nil},
		false,
		&dock.FleetGuardianSnapshot{Mode: "pause", FailClosed: true, PolicyError: "策略损坏"},
	)
	joinedOK := strings.Join(hintsOK, "\n")
	for _, want := range []string{
		"agymate dock setup-roots",
		"agymate dock install-shell-mcp",
		"agymate dock guardian policy init",
	} {
		if !strings.Contains(joinedOK, want) {
			t.Fatalf("expected %q in hints, got:\n%s", want, joinedOK)
		}
	}
}

func TestFormatDockStatusHints(t *testing.T) {
	snap := dock.Snapshot{
		Platform: dock.PlatformInfo{
			Supported:    true,
			AppInstalled: true,
			HelperBuilt:  false,
			SwiftcPath:   "",
		},
	}
	hints := formatDockStatusHints(snap, false, &dock.FleetGuardianSnapshot{FailClosed: true})
	joined := strings.Join(hints, "\n")
	for _, want := range []string{
		"xcode-select --install",
		"agymate dock install-shell-mcp",
		"agymate dock guardian policy init",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in status hints, got:\n%s", want, joined)
		}
	}
}

func TestApplyConfigKeyValueRejectsUnsafeProfilesDir(t *testing.T) {
	cfg := config.DefaultConfig()
	for _, bad := range []string{"/", "~", "/etc"} {
		if err := applyConfigKeyValue(&cfg, "paths.profilesDir", bad); err == nil {
			t.Fatalf("expected applyConfigKeyValue to reject profilesDir=%q", bad)
		}
	}
}
