package dock

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/config"
)

// GuardianPolicyState is the fail-closed evaluation of approve-policy.json.
// Whenever a policy file exists but is unreadable, corrupted, has overly permissive
// permissions on Unix, or declares an unknown/missing mode, FailClosed is true and
// EffectiveMode / HelperMode force "pause" with AllowAutoApprove = false.
type GuardianPolicyState struct {
	Path             string
	Exists           bool
	RawMode          string
	EffectiveMode    string
	HelperMode       string // all | managed | pause
	AllowAutoApprove bool
	FailClosed       bool
	Reason           string
	Policy           map[string]any
}

// GuardianPolicyPath returns the AgyMate-owned approval policy path.
func GuardianPolicyPath() string {
	return filepath.Join(filepath.Dir(config.ConfigPath()), "approve-policy.json")
}

// ResolveEffectiveGuardianPolicy loads and validates approve-policy.json with strict
// fail-closed semantics: corrupted JSON, unknown/missing modes, unreadable files,
// non-regular files, or group/world-writable Unix permissions never silently widen
// privileges and always degrade to "pause" (no auto-approval).
func ResolveEffectiveGuardianPolicy(overridePath string) GuardianPolicyState {
	var candidates []string
	if p := strings.TrimSpace(overridePath); p != "" {
		candidates = []string{configExpandPath(p)}
	} else {
		primary := GuardianPolicyPath()
		legacy := filepath.Join(hostHome(), ".config", "geminidock", "approve-policy.json")
		candidates = []string{primary}
		if filepath.Clean(legacy) != filepath.Clean(primary) {
			candidates = append(candidates, legacy)
		}
	}

	for _, path := range candidates {
		linfo, lerr := os.Lstat(path)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				continue
			}
			return GuardianPolicyState{
				Path:             path,
				Exists:           true,
				EffectiveMode:    "pause",
				HelperMode:       "pause",
				AllowAutoApprove: false,
				FailClosed:       true,
				Reason:           fmt.Sprintf("无法检查审批策略文件权限（%v），已按安全优先降级为 pause", lerr),
			}
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			return GuardianPolicyState{
				Path:             path,
				Exists:           true,
				EffectiveMode:    "pause",
				HelperMode:       "pause",
				AllowAutoApprove: false,
				FailClosed:       true,
				Reason:           "拒绝读取符号链接审批策略文件，已按安全优先降级为 pause；请执行 agymate dock guardian policy init 重建",
			}
		}
		if !linfo.Mode().IsRegular() {
			return GuardianPolicyState{
				Path:             path,
				Exists:           true,
				EffectiveMode:    "pause",
				HelperMode:       "pause",
				AllowAutoApprove: false,
				FailClosed:       true,
				Reason:           "审批策略路径不是普通文件，已按安全优先降级为 pause",
			}
		}
		if runtime.GOOS != "windows" && linfo.Mode().Perm()&0o022 != 0 {
			return GuardianPolicyState{
				Path:             path,
				Exists:           true,
				EffectiveMode:    "pause",
				HelperMode:       "pause",
				AllowAutoApprove: false,
				FailClosed:       true,
				Reason:           fmt.Sprintf("审批策略文件权限过于宽松（%04o，存在篡改风险），已按安全优先降级为 pause；请执行 chmod 600 %s", linfo.Mode().Perm(), path),
			}
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return GuardianPolicyState{
				Path:             path,
				Exists:           true,
				EffectiveMode:    "pause",
				HelperMode:       "pause",
				AllowAutoApprove: false,
				FailClosed:       true,
				Reason:           fmt.Sprintf("读取审批策略文件失败（%v），已按安全优先降级为 pause", rerr),
			}
		}
		var policy map[string]any
		if jerr := json.Unmarshal(raw, &policy); jerr != nil || policy == nil {
			return GuardianPolicyState{
				Path:             path,
				Exists:           true,
				EffectiveMode:    "pause",
				HelperMode:       "pause",
				AllowAutoApprove: false,
				FailClosed:       true,
				Reason:           "审批策略文件 JSON 损坏，已按安全优先降级为 pause；请执行 agymate dock guardian policy init 修复",
			}
		}
		rawModeVal, ok := policy["mode"].(string)
		mode := strings.TrimSpace(rawModeVal)
		if !ok || mode == "" {
			return GuardianPolicyState{
				Path:             path,
				Exists:           true,
				EffectiveMode:    "pause",
				HelperMode:       "pause",
				AllowAutoApprove: false,
				FailClosed:       true,
				Reason:           "审批策略文件缺少有效 mode 字段，已按安全优先降级为 pause；请执行 agymate dock guardian policy init 修复",
				Policy:           policy,
			}
		}
		if ValidateGuardianMode(mode) != nil {
			return GuardianPolicyState{
				Path:             path,
				Exists:           true,
				RawMode:          mode,
				EffectiveMode:    "pause",
				HelperMode:       "pause",
				AllowAutoApprove: false,
				FailClosed:       true,
				Reason:           fmt.Sprintf("审批策略包含未知模式 %q，已按安全优先降级为 pause；请执行 agymate dock guardian mode managed 修复", mode),
				Policy:           policy,
			}
		}

		helperMode, allow := mapGuardianModeToHelper(mode)
		return GuardianPolicyState{
			Path:             path,
			Exists:           true,
			RawMode:          mode,
			EffectiveMode:    mode,
			HelperMode:       helperMode,
			AllowAutoApprove: allow,
			FailClosed:       false,
			Policy:           policy,
		}
	}

	// No policy file configured yet: default managed baseline (scoped only to managed tasks).
	return GuardianPolicyState{
		Path:             candidates[0],
		Exists:           false,
		EffectiveMode:    "managed",
		HelperMode:       "managed",
		AllowAutoApprove: true,
		FailClosed:       false,
	}
}

func mapGuardianModeToHelper(mode string) (helperMode string, allowAutoApprove bool) {
	switch mode {
	case "off", "pause", "strict":
		// ax_helper.swift only recognizes all|managed|pause and would fail open to managed
		// if given off/strict; force helper to pause so no card is auto-approved.
		return "pause", false
	case "all", "auto":
		return "all", true
	case "managed", "balanced":
		return "managed", true
	default:
		return "pause", false
	}
}

// GuardianStatusSnapshot reads policy + approvals + LaunchAgent state.
func GuardianStatusSnapshot() *FleetGuardianSnapshot {
	out := &FleetGuardianSnapshot{RecentApprovals: []FleetApprovalEvent{}}
	polState := ResolveEffectiveGuardianPolicy("")
	out.PolicyExists = polState.Exists
	out.PolicyPath = polState.Path
	out.Policy = polState.Policy
	out.Mode = polState.EffectiveMode
	out.FailClosed = polState.FailClosed
	out.PolicyError = polState.Reason

	home := hostHome()
	label := "com.agymate.dock.guardian"
	out.LaunchAgentPath = filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	if _, err := os.Stat(out.LaunchAgentPath); err == nil {
		out.LaunchAgentInstalled = true
	}
	if runtime.GOOS == "darwin" {
		lctx, lcancel := context.WithTimeout(context.Background(), 3*time.Second)
		out.Running = exec.CommandContext(lctx, "launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Run() == nil
		lcancel()
	}

	// Read live runtime telemetry from guardian.json (native dock state dir first).
	statusPaths := []string{
		filepath.Join(DefaultStateDir(""), "guardian.json"),
		filepath.Join(home, ".local", "state", "geminidock", "guardian.json"),
	}
	for _, path := range statusPaths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var rt rawGuardianStatusJSON
		if json.Unmarshal(raw, &rt) != nil {
			continue
		}
		out.PID = rt.PID
		out.State = strings.TrimSpace(rt.State)
		out.Trusted = rt.Trusted
		out.AXObserverActive = rt.AXObserverActive
		out.LastSweepAt = strings.TrimSpace(rt.LastSweepAt)
		out.UpdatedAt = strings.TrimSpace(rt.UpdatedAt)
		if rt.PID > 0 && PIDAlive(rt.PID) {
			out.Running = true
		}
		if !polState.FailClosed && out.Mode == "" {
			if rtMode := strings.TrimSpace(rt.Mode); rtMode != "" && ValidateGuardianMode(rtMode) == nil {
				out.Mode = rtMode
			}
		}
		break
	}

	ledgerPaths := []string{
		filepath.Join(DefaultStateDir(""), "approvals.jsonl"),
		filepath.Join(filepath.Dir(config.ConfigPath()), "approvals.jsonl"),
		filepath.Join(home, ".config", "geminidock", "approvals.jsonl"),
	}
	cutoff := time.Now().Add(-24 * time.Hour).Unix()
	for _, path := range ledgerPaths {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		approved, blocked, total := 0, 0, 0
		var recent []FleetApprovalEvent
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
		for sc.Scan() {
			var row map[string]any
			if json.Unmarshal(sc.Bytes(), &row) != nil {
				continue
			}
			ts := approvalTimestamp(row)
			if ts > 0 && ts < cutoff {
				continue
			}
			total++
			decision := stringField(row, "decision")
			switch decision {
			case "approved":
				approved++
			case "blocked":
				blocked++
			}
			recent = append(recent, FleetApprovalEvent{
				Timestamp:    ts,
				ISOTimestamp: stringField(row, "ts"),
				Decision:     decision,
				Category:     firstNonEmptyStr(stringField(row, "card_kind"), stringField(row, "category")),
				Tool:         firstNonEmptyStr(stringField(row, "tool"), stringField(row, "subject")),
				Title:        stringField(row, "card_title"),
				Reason:       stringField(row, "reason"),
				ConvID:       firstNonEmptyStr(stringField(row, "conv_id"), stringField(row, "convId")),
			})
		}
		_ = f.Close()
		out.ApprovedCount, out.BlockedCount, out.TotalCount = approved, blocked, total
		if len(recent) > 20 {
			recent = recent[len(recent)-20:]
		}
		out.RecentApprovals = recent
		break
	}
	return out
}

func approvalTimestamp(row map[string]any) int64 {
	for _, key := range []string{"timestamp", "ts_unix", "ts"} {
		v, ok := row[key]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case float64:
			return int64(n)
		case int64:
			return n
		case int:
			return int64(n)
		case string:
			if t, err := time.Parse(time.RFC3339, n); err == nil {
				return t.Unix()
			}
		}
	}
	return 0
}

const guardianLaunchctlTimeout = 10 * time.Second

func checkLaunchAgentPlatform(goos string) error {
	if goos != "darwin" {
		return fmt.Errorf("Guardian LaunchAgent 仅支持 macOS（当前平台：%s）", goos)
	}
	return nil
}

// InstallGuardianLaunchAgent writes and bootstraps the guardian LaunchAgent.
func InstallGuardianLaunchAgent(interval, scope string) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", checkLaunchAgentPlatform(runtime.GOOS)
	}
	interval = strings.TrimSpace(interval)
	if interval == "" {
		interval = "2s"
	}
	dur, err := time.ParseDuration(interval)
	if err != nil || dur < 500*time.Millisecond || dur > 10*time.Minute {
		return "", fmt.Errorf("无效的扫描间隔 %q（期望如 2s / 4s，范围 500ms..10m）", interval)
	}
	scope = strings.TrimSpace(scope)
	if scope == "" {
		scope = "managed"
	}
	if err := ValidateGuardianScope(scope); err != nil {
		return "", err
	}
	bin := config.ResolveCLIBinary("", "")
	home := hostHome()
	logDir := DefaultLogDir()
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(home, "Library", "LaunchAgents"), 0o755); err != nil {
		return "", err
	}
	label := "com.agymate.dock.guardian"
	path := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>dock</string><string>guardian</string><string>loop</string><string>--interval</string><string>%s</string><string>--scope</string><string>%s</string><string>--policy</string><string>%s</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>StandardOutPath</key><string>%s</string>
<key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`,
		html.EscapeString(label),
		html.EscapeString(bin),
		html.EscapeString(interval),
		html.EscapeString(scope),
		html.EscapeString(GuardianPolicyPath()),
		html.EscapeString(filepath.Join(logDir, "guardian.stdout.log")),
		html.EscapeString(filepath.Join(logDir, "guardian.stderr.log")),
	)
	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		return "", err
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	bootoutCtx, bootoutCancel := context.WithTimeout(context.Background(), guardianLaunchctlTimeout)
	_ = exec.CommandContext(bootoutCtx, "launchctl", "bootout", domain+"/"+label).Run()
	bootoutCancel()

	bootCtx, bootCancel := context.WithTimeout(context.Background(), guardianLaunchctlTimeout)
	out, err := exec.CommandContext(bootCtx, "launchctl", "bootstrap", domain, path).CombinedOutput()
	bootCancel()
	if err != nil {
		return "", fmt.Errorf("launchctl bootstrap: %v %s", err, strings.TrimSpace(string(out)))
	}
	return path, nil
}

// UninstallGuardianLaunchAgent removes the guardian LaunchAgent.
func UninstallGuardianLaunchAgent() error {
	if runtime.GOOS != "darwin" {
		return checkLaunchAgentPlatform(runtime.GOOS)
	}
	label := "com.agymate.dock.guardian"
	home := hostHome()
	path := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	bootoutCtx, bootoutCancel := context.WithTimeout(context.Background(), guardianLaunchctlTimeout)
	_ = exec.CommandContext(bootoutCtx, "launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Run()
	bootoutCancel()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// SetGuardianMode writes the approval mode into the AgyMate policy file, ensuring
// restrictive modes (off/pause/strict) clear any leftover auto_session overrides.
func SetGuardianMode(mode string) (string, error) {
	mode = strings.TrimSpace(mode)
	if err := ValidateGuardianMode(mode); err != nil {
		return "", err
	}
	path := GuardianPolicyPath()
	policy := map[string]any{"mode": mode, "sweep_interval_sec": 2.0, "debounce_ms": 50, "allow_tools": []string{}, "deny_patterns": []string{}}
	if raw, err := os.ReadFile(path); err == nil {
		var existing map[string]any
		if json.Unmarshal(raw, &existing) == nil && existing != nil {
			existing["mode"] = mode
			policy = existing
		}
	}
	switch mode {
	case "off", "pause", "strict":
		policy["tool_run"] = "ask_human"
		policy["permission_card"] = "ask_human"
		policy["remote_network"] = "ask_human"
	case "managed", "balanced":
		// Drop full-auto session overrides when downgrading back to managed/balanced.
		for _, k := range []string{"tool_run", "permission_card", "remote_network"} {
			if v, ok := policy[k].(string); ok && v == "auto_session" {
				delete(policy, k)
			}
		}
	}
	raw, _ := json.MarshalIndent(policy, "", "  ")
	if err := AtomicWriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// SetGuardianPrefill updates the new-chat MCP auto-prefill settings in approve-policy.json.
func SetGuardianPrefill(enabled bool, text string) (string, error) {
	path := GuardianPolicyPath()
	// 首次创建策略文件时沿用 managed 安全基线，避免勾选预填开关时静默扩权为 all
	policy := map[string]any{
		"mode":               "managed",
		"sweep_interval_sec": 2.0,
		"debounce_ms":        50,
	}
	if raw, err := os.ReadFile(path); err == nil {
		var existing map[string]any
		if json.Unmarshal(raw, &existing) == nil && existing != nil {
			policy = existing
		}
	}
	policy["prefill_new_chat_mcp"] = enabled
	if text != "" {
		policy["prefill_new_chat_text"] = text
	}
	raw, _ := json.MarshalIndent(policy, "", "  ")
	if err := AtomicWriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// SetGuardianAuto toggles full-auto approval. When enabled the helper skips
// every redline, hard-deny and ask-human branch and always clicks Allow.
// The setting is an explicit local opt-in; fresh installs keep it false.
// Disabling clears all auto_session overrides so no full-auto privilege lingers.
func SetGuardianAuto(enabled bool) (string, error) {
	path := GuardianPolicyPath()
	policy := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &policy)
	}
	if enabled {
		policy["mode"] = "all"
		policy["tool_run"] = "auto_session"
		policy["permission_card"] = "auto_session"
		policy["remote_network"] = "auto_session"
		policy["sweep_interval_sec"] = 2.0
		if _, hasDebounce := policy["debounce_ms"]; !hasDebounce {
			policy["debounce_ms"] = 50
		}
	} else {
		policy["mode"] = "managed"
		delete(policy, "tool_run")
		delete(policy, "permission_card")
		delete(policy, "remote_network")
	}
	raw, err := json.MarshalIndent(policy, "", "  ")
	if err != nil {
		return "", err
	}
	if err := AtomicWriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	// Keep the legacy GeminiDock policy path in sync so manual approve-all /
	// Hub-triggered approvals read the same full-auto switch.
	legacy := filepath.Join(hostHome(), ".config", "geminidock", "approve-policy.json")
	if _, statErr := os.Stat(filepath.Dir(legacy)); statErr == nil {
		_ = AtomicWriteFile(legacy, append(raw, '\n'), 0o600)
	}
	return path, nil
}

// IsTrustedGuardianActive reports whether a live, TCC-trusted guardian daemon
// has written a fresh heartbeat to <stateDir>/guardian.json within maxStale.
func IsTrustedGuardianActive(stateDir string, maxStale time.Duration) bool {
	if strings.TrimSpace(stateDir) == "" {
		stateDir = DefaultStateDir("")
	}
	if maxStale <= 0 {
		maxStale = 30 * time.Second
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, "guardian.json"))
	if err != nil {
		return false
	}
	var rt rawGuardianStatusJSON
	if json.Unmarshal(raw, &rt) != nil {
		return false
	}
	if !rt.Trusted || rt.State != "running" || rt.PID <= 0 || !PIDAlive(rt.PID) {
		return false
	}
	if ts := strings.TrimSpace(rt.UpdatedAt); ts != "" {
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			if time.Since(t) > maxStale {
				return false
			}
		}
	}
	return true
}

func (e *Engine) guardianHelperArgs(interval time.Duration, scope, policyPath string, exitIfLocked bool) []string {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	sweepSec := interval.Seconds()
	if sweepSec < 0.5 {
		sweepSec = 0.5
	}
	pol := strings.TrimSpace(policyPath)
	if pol == "" {
		pol = GuardianPolicyPath()
	} else {
		pol = configExpandPath(pol)
	}
	args := []string{
		"guardian",
		"--policy", pol,
		"--state-dir", e.StateDir(),
		"--sweep-sec", strconv.FormatFloat(sweepSec, 'f', -1, 64),
	}

	// Fail-closed policy check: if the policy file exists and is corrupted, insecure,
	// unknown, or restrictive (off/pause/strict), force --mode pause regardless of scope.
	polState := ResolveEffectiveGuardianPolicy(pol)
	if polState.FailClosed || (polState.Exists && !polState.AllowAutoApprove) {
		args = append(args, "--mode", "pause")
	} else {
		switch strings.TrimSpace(scope) {
		case "all", "managed", "pause":
			args = append(args, "--mode", strings.TrimSpace(scope))
		}
	}
	if exitIfLocked {
		args = append(args, "--exit-if-locked")
	}
	return args
}

// RunGuardianDaemon runs the long-lived, event-driven AXObserver guardian daemon
// inside gemini-ax-helper (replacing cold-start approve-all polling loops).
// It restarts with bounded backoff if the helper exits unexpectedly before ctx is cancelled.
func (e *Engine) RunGuardianDaemon(ctx context.Context, interval time.Duration, scope, policyPath string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s := strings.TrimSpace(scope); s != "" {
		if err := ValidateGuardianScope(s); err != nil {
			return err
		}
	}
	if err := e.ensureStateDirs(); err != nil {
		return err
	}
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return nil
		}
		helper, err := e.EnsureHelperBinary()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[guardian] 准备 gemini-ax-helper 失败: %v\n", err)
		} else if helper == BuiltinWindowsUIAHelper {
			if builtinHelperRunner == nil {
				fmt.Fprintf(os.Stderr, "[guardian] 内置 Windows UIA 守护不可用\n")
			} else {
				sweepInterval := interval
				if sweepInterval <= 0 {
					sweepInterval = 2 * time.Second
				}
				sweepSec := sweepInterval.Seconds()
				if sweepSec < 0.5 {
					sweepSec = 0.5
				}
				builtinArgs := []string{
					"guardian-loop",
					"--interval", strconv.FormatFloat(sweepSec, 'f', -1, 64),
				}
				pol := strings.TrimSpace(policyPath)
				if pol == "" {
					pol = GuardianPolicyPath()
				} else {
					pol = configExpandPath(pol)
				}
				polState := ResolveEffectiveGuardianPolicy(pol)
				if polState.FailClosed || (polState.Exists && !polState.AllowAutoApprove) || strings.TrimSpace(scope) == "pause" {
					builtinArgs = append(builtinArgs, "--dry-run")
				}
				startedAt := time.Now()
				code, resp, ok := builtinHelperRunner(ctx, builtinArgs, 0)
				if ctx.Err() != nil {
					return nil
				}
				if time.Since(startedAt) > 30*time.Second {
					backoff = 2 * time.Second
				}
				if !ok || code != ExitOK || !resp.OK {
					fmt.Fprintf(os.Stderr, "[guardian] 内置事件守护退出（code=%d，将退避 %s 后重拉）: %s\n", code, backoff, firstNonEmptyStr(resp.Error, resp.Message))
				}
			}
		} else {
			args := e.guardianHelperArgs(interval, scope, policyPath, false)
			cmd := exec.Command(helper, args...)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			startedAt := time.Now()
			if startErr := cmd.Start(); startErr != nil {
				fmt.Fprintf(os.Stderr, "[guardian] 启动事件守护失败: %v\n", startErr)
			} else {
				waitCh := make(chan error, 1)
				go func() { waitCh <- cmd.Wait() }()
				select {
				case <-ctx.Done():
					_ = cmd.Process.Signal(os.Interrupt)
					select {
					case <-waitCh:
					case <-time.After(2 * time.Second):
						_ = cmd.Process.Kill()
						<-waitCh
					}
					return nil
				case runErr := <-waitCh:
					if time.Since(startedAt) > 30*time.Second {
						backoff = 2 * time.Second
					}
					if runErr != nil {
						fmt.Fprintf(os.Stderr, "[guardian] 事件守护退出（将退避 %s 后重拉）: %v\n", backoff, runErr)
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func supportsSessionGuardian(goos, helper string) bool {
	if helper == BuiltinWindowsUIAHelper {
		return builtinHelperRunner != nil
	}
	if strings.TrimSpace(helper) == "" {
		return false
	}
	return goos == "darwin" || goos == "windows"
}

// StartSessionGuardian starts an in-session event-driven auto-approval guardian
// (macOS external AX helper or Windows in-process BuiltinWindowsUIAHelper) when no
// trusted background guardian is currently active.
// Callers must invoke the returned stop function on exit.
func (e *Engine) StartSessionGuardian(ctx context.Context) (func(), bool) {
	polState := ResolveEffectiveGuardianPolicy(GuardianPolicyPath())
	if polState.FailClosed || !polState.AllowAutoApprove {
		return nil, false
	}
	if IsTrustedGuardianActive(e.StateDir(), 30*time.Second) {
		return nil, false
	}
	if err := e.ensureStateDirs(); err != nil {
		return nil, false
	}
	helper, err := e.EnsureHelperBinary()
	if err != nil {
		return nil, false
	}
	if !supportsSessionGuardian(runtime.GOOS, helper) {
		return nil, false
	}
	if helper == BuiltinWindowsUIAHelper {
		parentCtx := ctx
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		gctx, gcancel := context.WithCancel(parentCtx)
		done := make(chan struct{})
		runner := builtinHelperRunner
		go func() {
			defer close(done)
			_, _, _ = runner(gctx, []string{"guardian-loop", "--interval", "2"}, 0)
		}()
		var once sync.Once
		stop := func() {
			once.Do(func() {
				gcancel()
				select {
				case <-done:
				case <-time.After(1500 * time.Millisecond):
				}
			})
		}
		return stop, true
	}

	args := e.guardianHelperArgs(2*time.Second, "", GuardianPolicyPath(), true)
	cmd := exec.Command(helper, args...)
	if err := cmd.Start(); err != nil {
		return nil, false
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Signal(os.Interrupt)
			}
			select {
			case <-done:
			case <-time.After(1500 * time.Millisecond):
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				<-done
			}
		})
	}
	if ctx != nil {
		go func() {
			select {
			case <-ctx.Done():
				stop()
			case <-done:
			}
		}()
	}
	return stop, true
}
