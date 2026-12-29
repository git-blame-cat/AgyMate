package doctor

import (
	"context"
	"strings"
	"testing"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/updater"
)

func TestBuildAgyUpdaterCheck(t *testing.T) {
	orig := updaterDiagnoseFn
	t.Cleanup(func() { updaterDiagnoseFn = orig })
	cfg := config.DefaultConfig()

	// 1. Ownership mismatch / blocked_permissions -> warn with FixCommand
	updaterDiagnoseFn = func(_ context.Context, _ updater.Options) updater.Status {
		return updater.Status{
			Supported:         true,
			AppExists:         true,
			InstalledVersion:  "1.20.0",
			OwnerName:         "root",
			CurrentUser:       "alice",
			OwnershipMismatch: true,
			State:             updater.StateBlockedPermissions,
			FixCommand:        "agymate update-agy --fix-permissions",
		}
	}
	c := buildAgyUpdaterCheck(cfg)
	if c.ID != "agy-updater" || c.Status != "warn" || !strings.Contains(c.Detail, "agymate update-agy --fix-permissions") {
		t.Fatalf("expected warn with FixCommand, got %+v", c)
	}

	// 2. Corrupted pending update -> error
	updaterDiagnoseFn = func(_ context.Context, _ updater.Options) updater.Status {
		return updater.Status{
			Supported:      true,
			AppExists:      true,
			State:          updater.StateCorruptedPending,
			PendingZipPath: "/tmp/pending.zip",
			Issues:         []updater.Issue{{Code: updater.IssueSHA512Mismatch, Summary: "SHA-512 mismatch"}},
		}
	}
	c = buildAgyUpdaterCheck(cfg)
	if c.Status != "error" || !strings.Contains(c.Detail, "SHA-512 mismatch") {
		t.Fatalf("expected error on corrupted_pending, got %+v", c)
	}

	// 3. PendingExists && UpdateAvailable -> warn with agymate update-agy --apply hint
	updaterDiagnoseFn = func(_ context.Context, _ updater.Options) updater.Status {
		return updater.Status{
			Supported:        true,
			AppExists:        true,
			InstalledVersion: "1.20.0",
			PendingExists:    true,
			PendingVersion:   "1.21.0",
			UpdateAvailable:  true,
			State:            updater.StatePendingReady,
		}
	}
	c = buildAgyUpdaterCheck(cfg)
	if c.Status != "warn" || !strings.Contains(c.Detail, "agymate update-agy --apply") {
		t.Fatalf("expected warn with apply hint, got %+v", c)
	}

	// 4. Healthy -> ok
	updaterDiagnoseFn = func(_ context.Context, _ updater.Options) updater.Status {
		return updater.Status{
			Supported:        true,
			AppExists:        true,
			InstalledVersion: "1.21.0",
			State:            updater.StateUpToDate,
		}
	}
	c = buildAgyUpdaterCheck(cfg)
	if c.Status != "ok" {
		t.Fatalf("expected ok when up_to_date, got %+v", c)
	}
}

func TestBuildGeminiDockFusionCheck(t *testing.T) {
	origTC := cliToolchainStatusFn
	origFleet := fleetCollectFn
	origGuardian := guardianStatusFn
	t.Cleanup(func() {
		cliToolchainStatusFn = origTC
		fleetCollectFn = origFleet
		guardianStatusFn = origGuardian
	})

	// 1. Missing toolchain -> warn
	cliToolchainStatusFn = func() dock.FleetToolchain {
		return dock.FleetToolchain{Installed: false, Commands: map[string]string{}}
	}
	fleetCollectFn = func() dock.FleetSnapshot {
		return dock.FleetSnapshot{StateDir: "/tmp/state"}
	}
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return &dock.FleetGuardianSnapshot{Mode: "balanced"}
	}
	c := buildGeminiDockFusionCheck()
	if c.ID != "geminidock-fusion" || c.Status != "warn" {
		t.Fatalf("expected warn when toolchain missing, got %+v", c)
	}

	// 2. Installed toolchain + LaunchAgent installed but stopped -> warn
	cliToolchainStatusFn = func() dock.FleetToolchain {
		return dock.FleetToolchain{
			Installed: true,
			BinDir:    "builtin",
			Commands:  map[string]string{"agymate": "native"},
		}
	}
	fleetCollectFn = func() dock.FleetSnapshot {
		return dock.FleetSnapshot{StateDir: "/tmp/state"}
	}
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return &dock.FleetGuardianSnapshot{
			Mode:                 "balanced",
			LaunchAgentInstalled: true,
			Running:              false,
		}
	}
	c = buildGeminiDockFusionCheck()
	if c.Status != "warn" || !strings.Contains(c.Summary, "未运行") {
		t.Fatalf("expected warn when guardian stopped, got %+v", c)
	}

	// 3. Installed toolchain + Guardian running -> ok (and no "legacy" wording)
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return &dock.FleetGuardianSnapshot{
			Mode:                 "strict",
			LaunchAgentInstalled: true,
			Running:              true,
			ApprovedCount:        12,
			BlockedCount:         2,
		}
	}
	c = buildGeminiDockFusionCheck()
	if c.Status != "ok" || !strings.Contains(c.Summary, "运行中") || !strings.Contains(c.Summary, "strict") {
		t.Fatalf("expected ok when toolchain & guardian running, got %+v", c)
	}
	if strings.Contains(strings.ToLower(c.Summary+c.Detail), "legacy") {
		t.Fatalf("unexpected legacy wording in check output: %+v", c)
	}
	if !strings.Contains(c.Detail, "状态目录: /tmp/state") {
		t.Fatalf("expected clean state dir label in detail, got %q", c.Detail)
	}

	// 4. Guardian waiting_tcc -> warn
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return &dock.FleetGuardianSnapshot{
			Mode:                 "all",
			LaunchAgentInstalled: true,
			Running:              true,
			State:                "waiting_tcc",
			Trusted:              false,
		}
	}
	c = buildGeminiDockFusionCheck()
	if c.Status != "warn" || !strings.Contains(c.Summary, "等待辅助功能权限") {
		t.Fatalf("expected warn when guardian waiting_tcc, got %+v", c)
	}

	// 5. Guardian fail-closed -> warn with remediation
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return &dock.FleetGuardianSnapshot{
			Mode:        "pause",
			FailClosed:  true,
			PolicyError: "审批策略文件 JSON 损坏",
		}
	}
	c = buildGeminiDockFusionCheck()
	if c.Status != "warn" || !strings.Contains(c.Summary, "fail-closed") || !strings.Contains(c.Detail, "JSON 损坏") {
		t.Fatalf("expected warn for fail-closed guardian, got %+v", c)
	}

	// 6. Merged macOS Dock runtime + Guardian healthy -> ok with full runtime summary
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return &dock.FleetGuardianSnapshot{
			Mode:                 "balanced",
			LaunchAgentInstalled: true,
			Running:              true,
			ApprovedCount:        5,
			BlockedCount:         1,
		}
	}
	rt := &dockRuntimeContext{
		Platform: dock.PlatformInfo{
			GOOS:         "darwin",
			GOARCH:       "arm64",
			MacOSVersion: "15.2",
			Supported:    true,
			AppInstalled: true,
			AppRunning:   true,
			HelperBuilt:  true,
			HelperPath:   "/tmp/gemini-ax-helper",
		},
		Pool: dock.PoolSummary{
			Total:    6,
			Idle:     3,
			Busy:     1,
			Reserved: 2,
		},
		UserAlias: "alice",
		StateDir:  "/tmp/dock-state",
		Enabled:   true,
	}
	c = buildGeminiDockFusionCheckWithRuntime(rt)
	if c.ID != "geminidock-fusion" || c.Status != "ok" {
		t.Fatalf("expected ok for merged healthy runtime + guardian, got %+v", c)
	}
	for _, want := range []string{"Gemini.app 运行中", "账号 alice", "槽位池 6（空闲 3 / 运行 1 / 保留 2）", "Guardian 运行中"} {
		if !strings.Contains(c.Summary, want) {
			t.Fatalf("expected summary to contain %q, got %q", want, c.Summary)
		}
	}
	if !strings.Contains(c.Detail, "内置助手已就绪: /tmp/gemini-ax-helper") || !strings.Contains(c.Detail, "状态目录: /tmp/dock-state") {
		t.Fatalf("unexpected merged detail: %q", c.Detail)
	}
	if strings.Contains(strings.ToLower(c.Summary+c.Detail), "legacy") {
		t.Fatalf("unexpected legacy wording in merged check: %+v", c)
	}

	// 7. Merged macOS runtime with circuit-breaker paused -> warn
	rtPaused := *rt
	rtPaused.Health = dock.HealthSummary{
		Paused: true,
		Pause:  &dock.PauseReceipt{Reason: "dispatch-14"},
	}
	c = buildGeminiDockFusionCheckWithRuntime(&rtPaused)
	if c.Status != "warn" || !strings.Contains(c.Summary, "停工熔断") || !strings.Contains(c.Summary, "dispatch-14") {
		t.Fatalf("expected warn on circuit-breaker pause, got %+v", c)
	}

	// 8. Merged macOS runtime with helper unbuilt -> warn
	rtNoHelper := *rt
	rtNoHelper.Platform.HelperBuilt = false
	rtNoHelper.Platform.SwiftcPath = "/usr/bin/swiftc"
	c = buildGeminiDockFusionCheckWithRuntime(&rtNoHelper)
	if c.Status != "warn" || !strings.Contains(c.Summary, "助手尚未编译") {
		t.Fatalf("expected warn when helper unbuilt, got %+v", c)
	}
}
