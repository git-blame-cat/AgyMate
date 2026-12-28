package doctor

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
	"github.com/realchendahuang/AgyMate/internal/updater"
)

var (
	updaterDiagnoseFn = func(ctx context.Context, opts updater.Options) updater.Status {
		return updater.Diagnose(ctx, opts)
	}
	cliToolchainStatusFn = func() dock.FleetToolchain {
		return dock.FleetToolchain{
			Installed: true,
			BinDir:    "builtin",
			Commands:  map[string]string{"agymate": "native"},
		}
	}
	fleetCollectFn = func() dock.FleetSnapshot {
		return dock.NewFleetCollector("").Collect(false, 5)
	}
	guardianStatusFn = func() *dock.FleetGuardianSnapshot {
		return dock.GuardianStatusSnapshot()
	}
)

func buildAgyUpdaterCheck(cfg config.Config) CheckResult {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	opts := updater.Options{}
	if p := strings.TrimSpace(config.ExpandPath(cfg.Paths.MainAppPath)); p != "" {
		opts.AppPath = p
	}
	st := updaterDiagnoseFn(ctx, opts)

	c := CheckResult{
		ID:    "agy-updater",
		Title: "Antigravity 更新助手",
	}

	switch {
	case st.State == updater.StateCorruptedPending:
		c.Status = "error"
		c.Summary = "检测到损坏的待安装更新包（校验失败或归档异常）"
		var parts []string
		if st.PendingZipPath != "" {
			parts = append(parts, "缓存包: "+st.PendingZipPath)
		}
		if st.FixCommand != "" {
			parts = append(parts, "修复命令: "+st.FixCommand)
		}
		for _, iss := range st.Issues {
			if iss.Summary != "" {
				parts = append(parts, iss.Summary)
			}
		}
		c.Detail = strings.Join(parts, " · ")

	case st.OwnershipMismatch || st.State == updater.StateBlockedPermissions:
		c.Status = "warn"
		if st.OwnerName != "" && st.CurrentUser != "" {
			c.Summary = fmt.Sprintf("Antigravity.app 属主不匹配（当前属主 %s，运行用户 %s），可能影响自动更新", st.OwnerName, st.CurrentUser)
		} else {
			c.Summary = "Antigravity.app 权限/属主异常，可能影响自动更新"
		}
		var parts []string
		if st.FixCommand != "" {
			parts = append(parts, "修复命令: "+st.FixCommand)
		}
		if st.UpdateAvailable && st.SHA512Valid {
			parts = append(parts, "可直接运行 agymate update-agy --apply")
		}
		c.Detail = strings.Join(parts, " · ")

	case st.PendingExists && st.UpdateAvailable:
		c.Status = "warn"
		if st.InstalledVersion != "" && st.PendingVersion != "" {
			c.Summary = fmt.Sprintf("发现已下载待安装更新 %s → %s", st.InstalledVersion, st.PendingVersion)
		} else if st.PendingVersion != "" {
			c.Summary = fmt.Sprintf("发现已下载待安装更新 %s", st.PendingVersion)
		} else {
			c.Summary = "发现已下载待安装的 Antigravity 更新包"
		}
		c.Detail = "可运行 agymate update-agy --apply 立即执行安全原子更新"

	case !st.Supported:
		c.Status = "ok"
		c.Summary = "当前平台无需 macOS .app 更新诊断"

	case !st.AppExists:
		c.Status = "ok"
		c.Summary = "未安装 Antigravity.app，跳过更新包检查"
		if st.AppPath != "" {
			c.Detail = "检查路径: " + st.AppPath
		}

	default:
		c.Status = "ok"
		if st.InstalledVersion != "" {
			c.Summary = fmt.Sprintf("Antigravity %s 权限与更新状态正常", st.InstalledVersion)
		} else {
			c.Summary = "Antigravity 权限与更新状态正常"
		}
		if st.AppPath != "" {
			c.Detail = st.AppPath
		}
	}
	return c
}

type dockRuntimeContext struct {
	Platform  dock.PlatformInfo
	Pool      dock.PoolSummary
	Health    dock.HealthSummary
	UserAlias string
	StateDir  string
	Enabled   bool
}

func buildGeminiDockFusionCheck() CheckResult {
	return buildGeminiDockFusionCheckWithRuntime(nil)
}

func buildGeminiDockFusionCheckWithRuntime(rt *dockRuntimeContext) CheckResult {
	tc := cliToolchainStatusFn()
	snap := fleetCollectFn()
	g := guardianStatusFn()

	c := CheckResult{
		ID:    "geminidock-fusion",
		Title: "AgyMate Dock 子代理与 Guardian",
	}
	if !tc.Installed {
		c.Status = "warn"
		c.Summary = "原生 Dock 引擎未就绪"
		return c
	}

	stateDir := strings.TrimSpace(snap.StateDir)
	if rt != nil && strings.TrimSpace(rt.StateDir) != "" {
		stateDir = strings.TrimSpace(rt.StateDir)
	}

	var (
		warned       bool
		summaryParts []string
		detailParts  []string
	)

	// 1. Native Dock runtime status (enriched on macOS when Gemini.app is installed or Dock is enabled)
	if rt != nil && (rt.Platform.AppInstalled || rt.Enabled) {
		switch {
		case !rt.Platform.Supported:
			warned = true
			summaryParts = append(summaryParts, rt.Platform.UnsupportedMsg)
			detailParts = append(detailParts, fmt.Sprintf("平台: %s/%s macOS %s", rt.Platform.GOOS, rt.Platform.GOARCH, rt.Platform.MacOSVersion))
		case !rt.Platform.AppInstalled:
			warned = true
			summaryParts = append(summaryParts, "未安装 /Applications/Gemini.app")
			detailParts = append(detailParts, "请安装 Google 官方 macOS Gemini 客户端后启用后台任务派发")
		case rt.Health.Paused:
			warned = true
			reason := ""
			if rt.Health.Pause != nil {
				reason = rt.Health.Pause.Reason
			}
			summaryParts = append(summaryParts, fmt.Sprintf("已触发连续失败停工熔断（%s）", reason))
			detailParts = append(detailParts, "排查修复后可在「子代理」页点击恢复派发，或执行 agymate dock resume")
		case !rt.Platform.HelperBuilt:
			warned = true
			summaryParts = append(summaryParts, "Gemini.app 已就绪，内置辅助功能助手尚未编译")
			if rt.Platform.SwiftcPath == "" {
				detailParts = append(detailParts, "缺少 swiftc，请先运行 xcode-select --install 后执行 agymate dock check")
			} else {
				detailParts = append(detailParts, "首次执行 agymate dock check 或在面板点击「编译助手」将自动原子编译")
			}
		default:
			runTag := "待唤醒"
			if rt.Platform.AppRunning {
				runTag = "运行中"
			}
			acctPart := ""
			if rt.UserAlias != "" {
				acctPart = " · 账号 " + rt.UserAlias
			}
			summaryParts = append(summaryParts, fmt.Sprintf("Gemini.app %s%s · 槽位池 %d（空闲 %d / 运行 %d / 保留 %d）",
				runTag, acctPart, rt.Pool.Total, rt.Pool.Idle, rt.Pool.Busy, rt.Pool.Reserved))
			if rt.Platform.HelperPath != "" {
				detailParts = append(detailParts, "内置助手已就绪: "+rt.Platform.HelperPath)
			}
		}
	} else {
		summaryParts = append(summaryParts, "原生 Dock 引擎就绪")
	}

	// 2. Guardian status
	guardianMode := "managed"
	guardianRunning := false
	guardianInstalled := false
	approvedCount := 0
	blockedCount := 0
	if g != nil {
		if strings.TrimSpace(g.Mode) != "" {
			guardianMode = strings.TrimSpace(g.Mode)
		}
		guardianRunning = g.Running
		guardianInstalled = g.LaunchAgentInstalled
		approvedCount = g.ApprovedCount
		blockedCount = g.BlockedCount
	}
	guardianLabel := "未运行"
	if guardianRunning {
		guardianLabel = "运行中"
	} else if !guardianInstalled {
		guardianLabel = "未安装"
	}

	switch {
	case g != nil && g.FailClosed:
		warned = true
		summaryParts = append(summaryParts, "Guardian 策略异常，已按 fail-closed 降级为 pause")
		detail := strings.TrimSpace(g.PolicyError)
		if detail == "" {
			detail = "请执行 agymate dock guardian policy init 重建审批策略"
		}
		detailParts = append(detailParts, detail)
	case guardianInstalled && !guardianRunning:
		warned = true
		summaryParts = append(summaryParts, fmt.Sprintf("Guardian 已安装但未运行（模式: %s）", guardianMode))
		detailParts = append(detailParts, "可运行 agymate dock guardian install 或重启 LaunchAgent")
	case g != nil && g.State == "waiting_tcc":
		warned = true
		summaryParts = append(summaryParts, fmt.Sprintf("Guardian 等待辅助功能权限（模式: %s · 任务运行期自动走会话级兜底）", guardianMode))
		detailParts = append(detailParts, "如需在非任务时段也自动放行，请在「系统设置 → 隐私与安全性 → 辅助功能」勾选 ~/.local/share/agymate/dock/gemini-ax-helper")
	default:
		summaryParts = append(summaryParts, fmt.Sprintf("Guardian %s（模式: %s · 24h 审批 %d / 拦截 %d）",
			guardianLabel, guardianMode, approvedCount, blockedCount))
	}

	if warned {
		c.Status = "warn"
	} else {
		c.Status = "ok"
	}
	c.Summary = strings.Join(summaryParts, " · ")

	if !warned {
		detailParts = append(detailParts, "内置命令: agymate dock")
	}
	if stateDir != "" {
		detailParts = append(detailParts, "状态目录: "+stateDir)
	}
	c.Detail = strings.Join(detailParts, " · ")
	return c
}
