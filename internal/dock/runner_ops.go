package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"
)

// NewEngine creates a new Engine with resolved state directory and defaults.
func NewEngine(cfg EngineConfig) *Engine {
	return &Engine{
		cfg:      cfg,
		stateDir: DefaultStateDir(cfg.StateDir),
	}
}

// StateDir returns the active persistent state directory.
func (e *Engine) StateDir() string {
	return e.stateDir
}

func (e *Engine) ensureStateDirs() error {
	return os.MkdirAll(e.tasksDirPath(), 0o700)
}

func (e *Engine) logf(format string, args ...any) {
	if e.cfg.LogFunc != nil {
		e.cfg.LogFunc(format, args...)
		return
	}
	fmt.Fprintf(os.Stderr, "[agymate-dock] "+format+"\n", args...)
}

func (e *Engine) emit(ev Event) {
	if e.cfg.OnEvent != nil {
		e.cfg.OnEvent(ev)
	}
}

func (e *Engine) helperCallTimeout() time.Duration {
	if e.cfg.HelperTimeoutSec > 0 {
		sec := math.Max(MinHelperCallTimeoutSec, e.cfg.HelperTimeoutSec)
		return time.Duration(sec * float64(time.Second))
	}
	return time.Duration(envFloat("GEMINI_APP_RUN_HELPER_TIMEOUT_SEC", HelperCallTimeoutSec, MinHelperCallTimeoutSec) * float64(time.Second))
}

func (e *Engine) helperConvStatusTimeout() time.Duration {
	if e.cfg.ConvStatusTimeoutSec > 0 {
		sec := math.Max(MinHelperCallTimeoutSec, e.cfg.ConvStatusTimeoutSec)
		return time.Duration(sec * float64(time.Second))
	}
	return time.Duration(envFloat("GEMINI_APP_RUN_CONV_STATUS_TIMEOUT_SEC", HelperConvStatusTimeoutSec, MinHelperCallTimeoutSec) * float64(time.Second))
}

func (e *Engine) dispatchTimeout() time.Duration {
	if e.cfg.DispatchTimeoutSec > 0 {
		sec := math.Max(MinDispatchTimeoutSec, e.cfg.DispatchTimeoutSec)
		return time.Duration(sec * float64(time.Second))
	}
	return time.Duration(envFloat("GEMINI_APP_RUN_DISPATCH_TIMEOUT_SEC", DispatchTimeoutSec, MinDispatchTimeoutSec) * float64(time.Second))
}

// RunHelperJSON invokes gemini-ax-helper with args, parses the last JSON line from stdout,
// and records conv-status / dispatch latency metrics.
func (e *Engine) RunHelperJSON(ctx context.Context, args []string, timeout time.Duration) (int, HelperResponse) {
	if ctx == nil {
		ctx = context.Background()
	}
	helper, err := e.EnsureHelperBinary()
	if err != nil {
		return ExitHelperError, HelperResponse{
			OK:    false,
			Code:  ExitHelperError,
			Error: err.Error(),
		}
	}

	subcmd := "helper"
	if len(args) > 0 {
		subcmd = args[0]
	}
	if timeout <= 0 {
		if subcmd == "conv-status" || subcmd == "conv-status-batch" {
			timeout = e.helperConvStatusTimeout()
		} else {
			timeout = e.helperCallTimeout()
		}
	}
	minTimeout := time.Duration(MinHelperCallTimeoutSec * float64(time.Second))
	if timeout < minTimeout {
		timeout = minTimeout
	}

	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	t0 := time.Now()
	if helper == BuiltinWindowsUIAHelper {
		if code, resp, handled := RunBuiltinHelper(rctx, args, timeout); handled {
			elapsed := time.Since(t0).Seconds()
			e.RecordHelperMetric(subcmd, elapsed, code == 0 && resp.OK, resp.Timeout, code)
			return code, resp
		}
	}
	cmd := exec.CommandContext(rctx, helper, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	elapsed := time.Since(t0).Seconds()

	if errors.Is(rctx.Err(), context.DeadlineExceeded) {
		e.RecordHelperMetric(subcmd, elapsed, false, true, ExitMountOrPoolFailed)
		return ExitMountOrPoolFailed, HelperResponse{
			OK:      false,
			Code:    ExitMountOrPoolFailed,
			Timeout: true,
			Error:   fmt.Sprintf("gemini-ax-helper %s 超时（超过 %.1fs）", subcmd, timeout.Seconds()),
		}
	}

	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			e.RecordHelperMetric(subcmd, elapsed, false, false, ExitHelperError)
			return ExitHelperError, HelperResponse{
				OK:    false,
				Code:  ExitHelperError,
				Error: fmt.Sprintf("执行 gemini-ax-helper 失败：%v", runErr),
			}
		}
	}

	var resp HelperResponse
	parsed := false
	rawOut := strings.TrimSpace(stdout.String())
	if rawOut != "" {
		lines := strings.Split(rawOut, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			ln := strings.TrimSpace(lines[i])
			if strings.HasPrefix(ln, "{") && strings.HasSuffix(ln, "}") {
				if json.Unmarshal([]byte(ln), &resp) == nil {
					parsed = true
					break
				}
			}
		}
	}
	if !parsed {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = rawOut
		}
		if errMsg == "" {
			errMsg = fmt.Sprintf("gemini-ax-helper 异常退出（退出码 %d）", exitCode)
		}
		resp = HelperResponse{
			OK:    exitCode == 0,
			Code:  exitCode,
			Error: errMsg,
		}
	}
	e.RecordHelperMetric(subcmd, elapsed, exitCode == 0 && resp.OK, resp.Timeout, exitCode)
	return exitCode, resp
}

// Check runs helper environment & TCC accessibility diagnostics.
func (e *Engine) Check(ctx context.Context) (int, HelperResponse) {
	return e.RunHelperJSON(ctx, []string{"check"}, 15*time.Second)
}

// Dump returns raw stdout/stderr from `gemini-ax-helper dump`.
func (e *Engine) Dump(ctx context.Context) (int, string, error) {
	helper, err := e.EnsureHelperBinary()
	if err != nil {
		return ExitHelperError, "", err
	}
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(rctx, helper, "dump")
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), string(out), nil
		}
		return ExitHelperError, string(out), err
	}
	return 0, string(out), nil
}

// ResolveMount resolves the deepest connected parent folder for targetDir without touching Gemini UI.
func (e *Engine) ResolveMount(ctx context.Context, targetDir string) (int, HelperResponse) {
	if strings.TrimSpace(targetDir) == "" {
		return ExitBadArgs, HelperResponse{OK: false, Code: ExitBadArgs, Error: "resolve-mount 必须指定目标目录"}
	}
	canon := CanonicalPath(targetDir)
	return e.RunHelperJSON(ctx, []string{"resolve-mount", "--dir", canon}, 15*time.Second)
}

// ConnectFolder connects a parent folder in Gemini.app under dispatch.lock.
func (e *Engine) ConnectFolder(ctx context.Context, dir string) (int, HelperResponse) {
	canon := CanonicalPath(dir)
	st, err := os.Stat(canon)
	if err != nil || !st.IsDir() {
		return ExitBadArgs, HelperResponse{OK: false, Code: ExitBadArgs, Error: fmt.Sprintf("目录不存在或不是文件夹：%s", canon)}
	}
	_ = e.ensureStateDirs()
	lease, ok, lerr := AcquireFairLock(ctx, e.stateDir, "connect-folder", LockPriorityLow, 60*time.Second)
	if lerr != nil || !ok {
		return ExitMountOrPoolFailed, HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: "等待派发锁超时"}
	}
	defer lease.Release()
	return e.RunHelperJSON(ctx, []string{"connect-folder", "--dir", canon}, e.helperCallTimeout())
}

// SetupRoots pre-connects a list of parent directories (defaults to ~/work, ~/Projects).
func (e *Engine) SetupRoots(ctx context.Context, roots []string) (int, []HelperResponse) {
	if len(roots) == 0 {
		roots = DefaultParentRoots(e.cfg.ParentRoots)
	}
	var results []HelperResponse
	failed := 0
	for _, raw := range roots {
		canon := CanonicalPath(raw)
		st, err := os.Stat(canon)
		if err != nil || !st.IsDir() {
			e.logf("跳过不存在的目录：%s", canon)
			continue
		}
		code, resp := e.ConnectFolder(ctx, canon)
		results = append(results, resp)
		if code != 0 || !resp.OK {
			failed++
		}
	}
	if failed > 0 {
		return ExitMountOrPoolFailed, results
	}
	return ExitOK, results
}

// PoolFree inspects idle reusable slot availability for targetDir without touching Gemini UI.
func (e *Engine) PoolFree(ctx context.Context, targetDir string) (int, PoolFreeReport) {
	canon := CanonicalPath(targetDir)
	code, rm := e.ResolveMount(ctx, canon)
	mountMode := "unconnected"
	mountDir := ""
	if code == 0 && rm.OK {
		if rm.FolderMode != "" {
			mountMode = rm.FolderMode
		}
		if mountMode == "exact" || mountMode == "parent" {
			mountDir = CanonicalPath(rm.MountDir)
		}
	}
	if mountDir == "" {
		return 1, PoolFreeReport{
			OK:          false,
			FolderMode:  mountMode,
			TargetDir:   canon,
			FreeConvIDs: []string{},
		}
	}

	pool := e.LoadPool()
	preferred, _ := e.PoolCandidatesForMount(pool, mountDir, time.Now())
	busyCount := 0
	for _, entry := range pool.Conversations {
		if entry == nil {
			continue
		}
		if CanonicalPath(entry.MountDir) != mountDir {
			continue
		}
		if entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			busyCount++
		}
	}
	freeCount := len(preferred)
	rep := PoolFreeReport{
		OK:            freeCount > 0,
		FreeCount:     freeCount,
		BusyCount:     busyCount,
		TotalForMount: freeCount + busyCount,
		FolderMode:    mountMode,
		MountDir:      mountDir,
		TargetDir:     canon,
		FreeConvIDs:   preferred,
	}
	if freeCount > 0 {
		return 0, rep
	}
	return 1, rep
}

func (e *Engine) waitPreparedSlotIdle(ctx context.Context, cid string, maxWait time.Duration) bool {
	if strings.TrimSpace(cid) == "" || maxWait <= 0 {
		return true
	}
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		code, resp := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", cid}, 10*time.Second)
		if code == 0 && resp.OK && resp.ConvFound {
			if !resp.InProgress && !resp.NeedsAttention {
				return true
			}
		} else {
			return true
		}
		if !sleepCtx(ctx, 500*time.Millisecond) {
			return false
		}
	}
	return false
}

// PreparePoolResult summarizes one pre-created pool slot.
type PreparePoolResult struct {
	ConvID        string `json:"convId"`
	MountDir      string `json:"mountDir"`
	SlotIdleReady bool   `json:"slotIdleReady"`
}

// PreparePool creates count reusable mounted slots under dir.
func (e *Engine) PreparePool(ctx context.Context, dir string, count int) (int, []PreparePoolResult, error) {
	canon := CanonicalPath(dir)
	st, err := os.Stat(canon)
	if err != nil || !st.IsDir() {
		return ExitBadArgs, nil, fmt.Errorf("目录不存在或不是文件夹：%s", canon)
	}
	if count < 1 {
		count = 1
	}
	_ = e.ensureStateDirs()

	var created []PreparePoolResult
	for i := 0; i < count; i++ {
		lease, ok, lerr := AcquireFairLock(ctx, e.stateDir, "prepare-pool", LockPriorityLow, e.dispatchTimeout())
		if lerr != nil {
			return ExitInterrupted, created, lerr
		}
		if !ok {
			return ExitMountOrPoolFailed, created, errors.New("等待派发锁超时")
		}
		code, resp := e.RunHelperJSON(ctx, []string{"prepare-pool-slot", "--dir", canon}, e.helperCallTimeout())
		if code == 0 && resp.OK {
			cid := strings.TrimSpace(resp.ConvID)
			mountDir := CanonicalPath(firstNonEmptyStr(resp.MountDir, canon))
			idleReady := true
			if resp.SlotIdleReady != nil && !*resp.SlotIdleReady {
				idleReady = e.waitPreparedSlotIdle(ctx, cid, time.Duration(DefaultPrepareIdleWaitSec*float64(time.Second)))
			}
			if cid != "" {
				pool := e.LoadPool()
				ReapDeadPoolLeases(pool)
				pool.Conversations[cid] = &PoolEntry{
					MountDir:   mountDir,
					Status:     "idle",
					BusyPID:    0,
					TaskID:     "",
					Turns:      0,
					LastUsedTS: float64(time.Now().UnixNano()) / 1e9,
				}
				e.savePoolWarn(pool, "warmup-add-slot")
				nowISO := time.Now().Format("2006-01-02T15:04:05")
				e.appendConvLedgerWarn(ConvLedgerEntry{
					ConvID:     cid,
					Dir:        mountDir,
					Mode:       "pool",
					CreatedAt:  nowISO,
					FinishedAt: nowISO,
					Status:     "done",
				}, "warmup-add-slot")
			}
			lease.Release()
			created = append(created, PreparePoolResult{
				ConvID:        cid,
				MountDir:      mountDir,
				SlotIdleReady: idleReady,
			})
			e.emit(Event{
				Kind:      EventPoolUpdated,
				Timestamp: time.Now(),
				ConvID:    cid,
				Dir:       mountDir,
			})
		} else {
			lease.Release()
			rc := code
			if rc == 0 {
				rc = ExitMountOrPoolFailed
			}
			return rc, created, fmt.Errorf("%s", firstNonEmptyStr(resp.Error, fmt.Sprintf("预建槽位失败（退出码 %d）", rc)))
		}
	}
	return ExitOK, created, nil
}

// DismissBackupPrompt clicks "继续" on Gemini's backup-limit prompt under low-priority lock.
func (e *Engine) DismissBackupPrompt(ctx context.Context, nonBlocking bool) (bool, HelperResponse) {
	_ = e.ensureStateDirs()
	wait := 15 * time.Second
	if nonBlocking {
		wait = 0
	}
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "dismiss-backup", LockPriorityLow, wait)
	if err != nil || !ok {
		return false, HelperResponse{OK: true, LockBusy: true}
	}
	defer lease.Release()
	code, resp := e.RunHelperJSON(ctx, []string{"dismiss-backup-prompt"}, e.helperCallTimeout())
	return code == 0 && resp.BackupSkipped, resp
}

// TryCheckConvStatus performs a low-priority locked conv-status check.
func (e *Engine) TryCheckConvStatus(ctx context.Context, convID string, allowTool bool) (bool, HelperResponse) {
	_ = e.ensureStateDirs()
	waitSec := envFloat("GEMINI_APP_STATUS_LOCK_WAIT_SEC", StatusLockWaitSec, MinLockWaitTestSec)
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "conv-status", LockPriorityLow, time.Duration(waitSec*float64(time.Second)))
	if err != nil || !ok {
		return false, HelperResponse{OK: true, LockBusy: true}
	}
	defer lease.Release()
	argv := []string{"conv-status", "--conv-id", convID, "--state-dir", e.StateDir()}
	if allowTool {
		polState := ResolveEffectiveGuardianPolicy(GuardianPolicyPath())
		if !polState.FailClosed && polState.AllowAutoApprove {
			argv = append(argv, "--allow-tool-confirmation", "--policy", polState.Path)
		}
	}
	code, resp := e.RunHelperJSON(ctx, argv, e.helperConvStatusTimeout())
	return code == 0 && resp.OK, resp
}

// StopActiveConversation attempts to stop a running conversation via click-stop / stop-conv.
func (e *Engine) StopActiveConversation(ctx context.Context, convID string) bool {
	convID = strings.TrimSpace(convID)
	if convID == "" {
		return false
	}
	_ = e.ensureStateDirs()
	waitSec := envFloat("GEMINI_APP_STOP_LOCK_WAIT_SEC", StopLockWaitSec, MinLockWaitTestSec)
	// Use a detached context with bounded timeout so cancellation signals still verify stop.
	stopCtx, cancel := context.WithTimeout(context.Background(), time.Duration((waitSec+StopHelperTimeoutSec*2)*float64(time.Second)))
	defer cancel()
	lease, ok, err := AcquireFairLock(stopCtx, e.stateDir, "stop-conv", LockPriorityHigh, time.Duration(waitSec*float64(time.Second)))
	if err != nil || !ok {
		e.logf("暂不能核实会话 %s 已停：派发锁忙", convID)
		return false
	}
	defer lease.Release()
	helperTimeout := time.Duration(StopHelperTimeoutSec * float64(time.Second))
	code, resp := e.RunHelperJSON(stopCtx, []string{"click-stop", "--conv-id", convID}, helperTimeout)
	if code == ExitBadArgs || (code != 0 && !resp.Stopped && strings.Contains(strings.ToLower(resp.Error), "click-stop")) {
		code, resp = e.RunHelperJSON(stopCtx, []string{"stop-conv", "--conv-id", convID}, helperTimeout)
	}
	stopped := code == 0 && resp.Stopped
	if !stopped {
		e.logf("未核实会话 %s 已停：%s", convID, firstNonEmptyStr(resp.Error, fmt.Sprintf("exit %d", code)))
	}
	return stopped
}

// CheckConvHealthLocked verifies that convID is idle and healthy for followup while holding lock.
func (e *Engine) CheckConvHealthLocked(ctx context.Context, convID string, pool *PoolState) (bool, int, string, HelperResponse) {
	if pool != nil {
		if entry := pool.Conversations[convID]; entry != nil && entry.Status == "busy" && PIDAlive(entry.BusyPID) {
			return false, ExitConvUnhealthy, fmt.Sprintf("原会话 %s 仍在运行中（PID %d），无法追问，请改用新派", convID, entry.BusyPID), HelperResponse{ConvID: convID, InProgress: true}
		}
	}
	code, resp := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", convID}, e.helperConvStatusTimeout())
	if code != 0 || !resp.OK || !resp.ConvFound {
		return false, ExitConvUnhealthy, fmt.Sprintf("原会话 %s 未找到或不可用，无法追问，请改用新派", convID), resp
	}
	if resp.NeedsAttention {
		return false, ExitNeedsAttention, fmt.Sprintf("原会话 %s 处于「需要注意」(等人确认)，无法追问，请改用新派", convID), resp
	}
	if resp.InProgress {
		return false, ExitConvUnhealthy, fmt.Sprintf("原会话 %s 仍在运行中，无法追问，请改用新派", convID), resp
	}
	return true, 0, "ok", resp
}

// ConvHealth acquires dispatch.lock and checks whether convID is healthy for followup.
func (e *Engine) ConvHealth(ctx context.Context, convID string) (bool, int, string, HelperResponse) {
	if strings.TrimSpace(convID) == "" {
		return false, ExitBadArgs, "conv-health 需要 --conv-id <会话ID>", HelperResponse{}
	}
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "conv-health", LockPriorityLow, 60*time.Second)
	if err != nil || !ok {
		return false, ExitMountOrPoolFailed, "等待派发锁超时", HelperResponse{}
	}
	defer lease.Release()
	pool := e.LoadPool()
	if ReapDeadPoolLeases(pool) {
		e.savePoolWarn(pool, "check-conv-health-reap")
	}
	return e.CheckConvHealthLocked(ctx, convID, pool)
}

// SteerConvLocked interrupts a running conversation if needed and sends a redirected prompt.
func (e *Engine) SteerConvLocked(ctx context.Context, convID, mountDir, prompt string) (bool, string, HelperResponse) {
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "steer-conv", LockPriorityHigh, 60*time.Second)
	if err != nil || !ok {
		return false, "等待派发锁超时", HelperResponse{}
	}
	defer lease.Release()

	stCode, stResp := e.RunHelperJSON(ctx, []string{"conv-status", "--conv-id", convID}, e.helperConvStatusTimeout())
	if stCode != 0 || !stResp.OK || !stResp.ConvFound {
		return false, firstNonEmptyStr(stResp.Error, fmt.Sprintf("侧边栏未找到会话 %s", convID)), stResp
	}
	if stResp.InProgress {
		stopCode, stopResp := e.RunHelperJSON(ctx, []string{"stop-conv", "--conv-id", convID}, e.helperCallTimeout())
		if stopCode != 0 || !stopResp.OK || !stopResp.Stopped {
			return false, firstNonEmptyStr(stopResp.Error, fmt.Sprintf("停止会话 %s 失败", convID)), stopResp
		}
	}
	cCode, cResp := e.RunHelperJSON(ctx, []string{
		"continue-conv",
		"--conv-id", convID,
		"--mount-dir", mountDir,
		"--prompt", prompt,
	}, e.helperCallTimeout())
	if cCode == 0 && cResp.OK && cResp.Continued {
		return true, "ok", cResp
	}
	return false, firstNonEmptyStr(cResp.Error, cResp.Message, "发送中途插话指令失败"), cResp
}

// ContinueConvLocked sends a continuation prompt to an already-leased conversation.
func (e *Engine) ContinueConvLocked(ctx context.Context, convID, mountDir, prompt string) (int, HelperResponse) {
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "continue-conv", LockPriorityHigh, 60*time.Second)
	if err != nil || !ok {
		return ExitMountOrPoolFailed, HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: "等待派发锁超时"}
	}
	defer lease.Release()
	return e.RunHelperJSON(ctx, []string{
		"continue-conv",
		"--conv-id", convID,
		"--mount-dir", mountDir,
		"--prompt", prompt,
	}, e.helperCallTimeout())
}

// RenameConv renames a sidebar conversation title (best-effort, <=28 runes).
func (e *Engine) RenameConv(ctx context.Context, convID, title string) (int, HelperResponse) {
	convID = strings.TrimSpace(convID)
	title = truncateRunes(title, MaxConvTitleChars)
	if convID == "" || title == "" {
		return ExitBadArgs, HelperResponse{OK: false, Code: ExitBadArgs, Error: "rename-conv 需要 --conv-id 和 --title"}
	}
	_ = e.ensureStateDirs()
	lease, ok, err := AcquireFairLock(ctx, e.stateDir, "rename-conv", LockPriorityLow, 30*time.Second)
	if err != nil || !ok {
		return ExitMountOrPoolFailed, HelperResponse{OK: false, Code: ExitMountOrPoolFailed, Error: "等待派发锁超时"}
	}
	defer lease.Release()
	return e.RunHelperJSON(ctx, []string{"rename-conv", "--conv-id", convID, "--title", title}, time.Duration(RenameHelperTimeoutSec*float64(time.Second)))
}

func (e *Engine) renameConversationBestEffort(ctx context.Context, convID, title string) (bool, string) {
	// 派发流程默认跳过自动重命名，避免侧栏 AXSheet 弹窗把 Gemini.app 拉到前台打断工作；
	// 如确需派发自动改名，可显式设置环境变量 GEMINI_APP_ENABLE_RENAME=1，或单独执行 grun rename-conv。
	if strings.TrimSpace(os.Getenv("GEMINI_APP_ENABLE_RENAME")) != "1" {
		return false, ""
	}
	cid := strings.TrimSpace(convID)
	title = truncateRunes(title, MaxConvTitleChars)
	if cid == "" || title == "" {
		return false, ""
	}
	code, resp := e.RunHelperJSON(ctx, []string{"rename-conv", "--conv-id", cid, "--title", title}, time.Duration(RenameHelperTimeoutSec*float64(time.Second)))
	if code == 0 && resp.OK {
		return true, ""
	}
	errStr := firstNonEmptyStr(resp.Error, resp.Message, fmt.Sprintf("exit %d", code))
	if code == ExitSendFailed && strings.Contains(errStr, "跳过重命名") {
		return false, errStr
	}
	e.logf("警告：重命名会话 %s 为「%s」失败（code=%d：%s），不影响任务继续。", cid, title, code, errStr)
	return false, errStr
}

// ProbeModelTier reads Gemini.app's active model tier via AX without guessing.
func (e *Engine) ProbeModelTier(ctx context.Context) (bool, string, string) {
	t := 5 * time.Second
	if ht := e.helperCallTimeout(); ht < t {
		t = ht
	}
	code, resp := e.RunHelperJSON(ctx, []string{"read-model"}, t)
	if code == 0 && resp.OK {
		return resp.ModelReadable, resp.ModelTier, resp.Message
	}
	return false, "", firstNonEmptyStr(resp.Error, fmt.Sprintf("read-model 不可读（退出码 %d）", code))
}
