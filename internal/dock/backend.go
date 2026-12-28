package dock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Supported execution backend identifiers.
const (
	BackendAuto       = "auto"
	BackendDesktop    = "desktop"
	BackendGeminiApp  = "gemini-app"
	BackendWindowsUIA = "windows-uia"
	BackendGeminiCLI  = "gemini-cli"
	BackendClaude     = "claude"
	BackendCodex      = "codex"
	BackendAPI        = "api"
)

const defaultHeadlessTimeoutMin = 20.0

// WorkerBackend defines the unified execution contract for headless CLI and API backends.
type WorkerBackend interface {
	Name() string
	Kind() string
	Available(eng *Engine) (bool, string)
	Run(ctx context.Context, eng *Engine, opts RunOptions) RunResult
}

// BackendStatus describes host availability and diagnostics for a single backend.
type BackendStatus struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"` // desktop | cli | api
	Available  bool   `json:"available"`
	Executable string `json:"executable,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// probePlatformFn is overridable in unit tests to simulate macOS/Windows/Linux hosts.
var probePlatformFn = ProbePlatform

// NormalizeBackend canonicalizes user-provided backend names and aliases.
func NormalizeBackend(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "auto":
		return BackendAuto
	case "desktop":
		return BackendDesktop
	case "gemini-app", "gemini_app", "geminiapp", "macos", "darwin":
		return BackendGeminiApp
	case "windows-uia", "windows_uia", "win-uia", "uia":
		return BackendWindowsUIA
	case "gemini-cli", "gemini_cli", "geminicli", "gemini":
		return BackendGeminiCLI
	case "claude", "claude-code", "claude_code", "claude-cli":
		return BackendClaude
	case "codex", "codex-cli", "codex_cli":
		return BackendCodex
	case "api", "rest", "http", "openai", "gemini-api":
		return BackendAPI
	default:
		return s
	}
}

// IsDesktopBackend reports whether name refers to a desktop UI automation backend.
func IsDesktopBackend(name string) bool {
	switch NormalizeBackend(name) {
	case BackendDesktop, BackendGeminiApp, BackendWindowsUIA:
		return true
	default:
		return false
	}
}

func desktopBackendNameForPlatform(info PlatformInfo) string {
	goos := strings.ToLower(strings.TrimSpace(info.GOOS))
	if goos == "" {
		goos = runtime.GOOS
	}
	if goos == "windows" {
		return BackendWindowsUIA
	}
	return BackendGeminiApp
}

func probePlatformForEngine(eng *Engine) PlatformInfo {
	helperOverride := ""
	if eng != nil {
		helperOverride = eng.cfg.HelperBin
	}
	return probePlatformFn(helperOverride)
}

func desktopBackendStatus(eng *Engine) BackendStatus {
	info := probePlatformForEngine(eng)
	name := desktopBackendNameForPlatform(info)
	avail := info.Supported && info.AppInstalled
	detail := ""
	switch {
	case avail:
		if name == BackendWindowsUIA {
			detail = "Windows UI Automation 桌面后端就绪"
		} else {
			detail = "macOS Gemini.app 原生桌面任务模式就绪"
		}
	case !info.Supported:
		detail = firstNonEmptyStr(info.UnsupportedMsg, fmt.Sprintf("当前平台 %s/%s 不支持桌面自动化后端", info.GOOS, info.GOARCH))
	default:
		detail = fmt.Sprintf("未检测到已安装的桌面应用（%s）", firstNonEmptyStr(info.AppPath, "Gemini.app"))
	}
	return BackendStatus{
		Name:       name,
		Kind:       "desktop",
		Available:  avail,
		Executable: info.AppPath,
		Detail:     detail,
	}
}

// ProbeBackends inspects all supported desktop, CLI, and API backends on the current host.
func ProbeBackends(eng *Engine) []BackendStatus {
	out := make([]BackendStatus, 0, 5)
	out = append(out, desktopBackendStatus(eng))

	for _, cliName := range []string{BackendGeminiCLI, BackendClaude, BackendCodex} {
		b := NewCLIBackend(cliName)
		ok, detail := b.Available(eng)
		exe, _ := b.resolveBinary()
		out = append(out, BackendStatus{
			Name:       b.Name(),
			Kind:       b.Kind(),
			Available:  ok,
			Executable: exe,
			Detail:     detail,
		})
	}

	apiBackend := NewAPIBackend()
	apiOK, apiDetail := apiBackend.Available(eng)
	out = append(out, BackendStatus{
		Name:      apiBackend.Name(),
		Kind:      apiBackend.Kind(),
		Available: apiOK,
		Detail:    apiDetail,
	})

	return out
}

// ResolveBackend selects the execution backend for requested ("", "auto", or explicit name).
// A nil WorkerBackend with nil error means the caller should dispatch via Engine's native desktop flow.
func ResolveBackend(requested string, eng *Engine) (string, WorkerBackend, error) {
	norm := NormalizeBackend(requested)
	switch norm {
	case BackendAuto:
		desk := desktopBackendStatus(eng)
		if desk.Available {
			return desk.Name, nil, nil
		}
		for _, cliName := range []string{BackendGeminiCLI, BackendClaude, BackendCodex} {
			b := NewCLIBackend(cliName)
			if ok, _ := b.Available(eng); ok {
				return b.Name(), b, nil
			}
		}
		apiBackend := NewAPIBackend()
		if ok, _ := apiBackend.Available(eng); ok {
			return apiBackend.Name(), apiBackend, nil
		}
		return "", nil, fmt.Errorf(
			"未检测到可用的任务执行后端（桌面端：%s）。请任选以下方式接入：\n"+
				"  1. 安装并登录桌面端（macOS Gemini.app 或 Windows UIA 宿主）；\n"+
				"  2. 安装无头 CLI 工具：gemini (gemini-cli)、claude 或 codex；\n"+
				"  3. 配置 API 环境变量：GEMINI_API_KEY、OPENAI_API_KEY / AGYMATE_API_KEY，或设置 AGYMATE_API_BASE_URL 指向本地 127.0.0.1 OpenAI 兼容端点。",
			desk.Detail,
		)

	case BackendDesktop:
		info := probePlatformForEngine(eng)
		return desktopBackendNameForPlatform(info), nil, nil

	case BackendGeminiApp, BackendWindowsUIA:
		return norm, nil, nil

	case BackendGeminiCLI, BackendClaude, BackendCodex:
		b := NewCLIBackend(norm)
		ok, detail := b.Available(eng)
		if !ok {
			return "", nil, fmt.Errorf("后端 %s 不可用：%s", norm, detail)
		}
		return b.Name(), b, nil

	case BackendAPI:
		b := NewAPIBackend()
		ok, detail := b.Available(eng)
		if !ok {
			return "", nil, fmt.Errorf("后端 %s 不可用：%s", norm, detail)
		}
		return b.Name(), b, nil

	default:
		return "", nil, fmt.Errorf(
			"未知的执行后端 %q（可选值：auto、desktop、gemini-app、windows-uia、gemini-cli、claude、codex、api）",
			requested,
		)
	}
}

func isInternalModelAlias(model string) bool {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "neon", "helium", "carbon":
		return true
	default:
		return false
	}
}

func sanitizeHeadlessModel(model string) string {
	m := strings.TrimSpace(model)
	if m == "" || isInternalModelAlias(m) {
		return ""
	}
	return m
}

type headlessTaskSetup struct {
	eng         *Engine
	projectDir  string
	taskID      string
	taskDir     string
	briefSrc    string
	briefDst    string
	briefText   string
	resultPath  string
	stateFile   string
	timeoutMin  float64
	startedTime time.Time
	state       *TaskState
}

func prepareHeadlessTask(eng *Engine, backendName string, opts RunOptions) (*headlessTaskSetup, *RunResult) {
	if eng == nil {
		eng = NewEngine(EngineConfig{})
	}
	if err := eng.ensureStateDirs(); err != nil {
		res := RunResult{ExitCode: ExitBadArgs, Status: "failed", AppState: "failed", Error: fmt.Sprintf("初始化状态目录失败：%v", err)}
		return nil, &res
	}

	projectDir := CanonicalPath(opts.Dir)
	if st, err := os.Stat(projectDir); err != nil || !st.IsDir() {
		res := RunResult{ExitCode: ExitBadArgs, Status: "failed", AppState: "failed", Error: fmt.Sprintf("项目文件夹不存在或不是目录：%s", projectDir)}
		return nil, &res
	}

	var briefContent []byte
	var briefSrcPath string
	if strings.TrimSpace(opts.BriefPath) != "" {
		briefSrcPath = CanonicalPath(opts.BriefPath)
		raw, err := os.ReadFile(briefSrcPath)
		if err != nil {
			res := RunResult{ExitCode: ExitBadArgs, Status: "failed", AppState: "failed", Error: fmt.Sprintf("任务书文件不存在或不可读：%s (%v)", briefSrcPath, err)}
			return nil, &res
		}
		briefContent = raw
	} else if strings.TrimSpace(opts.BriefText) != "" {
		briefContent = []byte(opts.BriefText)
	} else {
		res := RunResult{ExitCode: ExitBadArgs, Status: "failed", AppState: "failed", Error: "必须指定任务书文件 (--brief) 或任务内容 (brief_text)"}
		return nil, &res
	}

	timeoutMin := opts.TimeoutMin
	if timeoutMin == 0 {
		timeoutMin = defaultHeadlessTimeoutMin
	}
	if timeoutMin < 0 {
		res := RunResult{ExitCode: ExitBadArgs, Status: "failed", AppState: "failed", Error: "--timeout 必须大于 0（单位：分钟）"}
		return nil, &res
	}

	taskID, taskDir, err := createTaskDir(projectDir)
	if err != nil {
		res := RunResult{ExitCode: ExitBadArgs, Status: "failed", AppState: "failed", Error: fmt.Sprintf("创建任务目录失败：%v", err)}
		return nil, &res
	}

	briefDst := filepath.Join(taskDir, "brief.md")
	resultPath := filepath.Join(taskDir, "result.md")
	if err := os.WriteFile(briefDst, briefContent, 0o600); err != nil {
		res := RunResult{ExitCode: ExitBadArgs, Status: "failed", AppState: "failed", Error: fmt.Sprintf("写入任务书副本失败：%v", err)}
		return nil, &res
	}

	startedTime := time.Now()
	startedTS := float64(startedTime.UnixNano()) / 1e9
	startedISO := startedTime.Format("2006-01-02T15:04:05")
	stateFile := filepath.Join(eng.tasksDirPath(), taskID+".json")

	state := &TaskState{
		Line:         strings.TrimSpace(opts.Line),
		AppTag:       strings.TrimSpace(opts.AppTag),
		ConvTitle:    truncateRunes(opts.ConvTitle, MaxConvTitleChars),
		TaskID:       taskID,
		BatchID:      opts.BatchID,
		Profile:      opts.Profile,
		Mode:         firstNonEmptyStr(opts.Mode, backendName),
		Model:        opts.Model,
		PID:          os.Getpid(),
		Status:       "running",
		AppState:     "working",
		AppCheckedAt: startedISO,
		Dir:          projectDir,
		ProjectDir:   projectDir,
		MountDir:     projectDir,
		BriefSrc:     briefSrcPath,
		BriefCopy:    briefDst,
		ResultPath:   resultPath,
		TimeoutMin:   timeoutMin,
		StartedAt:    startedISO,
		StartedTS:    startedTS,
		QueuedAt:     startedTS,
		DispatchedAt: startedTS,
		DeadlineTS:   startedTS + timeoutMin*60.0,
		DispatchMode: backendName,
		FolderMode:   "exact",
		ManagedByHub: opts.ManagedByHub,
		StateFile:    stateFile,
	}
	saveTaskState(stateFile, state)
	eng.emit(Event{
		Kind:       EventTaskStarted,
		Timestamp:  startedTime,
		TaskID:     taskID,
		Dir:        projectDir,
		ResultPath: resultPath,
		Title:      firstNonEmptyStr(state.ConvTitle, filepath.Base(projectDir)),
		Message:    fmt.Sprintf("后端=%s · 目录=%s", backendName, projectDir),
	})

	return &headlessTaskSetup{
		eng:         eng,
		projectDir:  projectDir,
		taskID:      taskID,
		taskDir:     taskDir,
		briefSrc:    briefSrcPath,
		briefDst:    briefDst,
		briefText:   string(briefContent),
		resultPath:  resultPath,
		stateFile:   stateFile,
		timeoutMin:  timeoutMin,
		startedTime: startedTime,
		state:       state,
	}, nil
}

func (s *headlessTaskSetup) finalize(exitCode int, status, appState, resultText, errMsg string) RunResult {
	doneTime := time.Now()
	el := round2(doneTime.Sub(s.startedTime).Seconds())
	doneISO := doneTime.Format("2006-01-02T15:04:05")
	rc := exitCode

	s.state.Status = status
	s.state.AppState = appState
	s.state.AppCheckedAt = doneISO
	s.state.FinishedAt = doneISO
	s.state.ElapsedSec = &el
	s.state.GenerateSeconds = el
	s.state.ExitCode = &rc
	s.state.Error = errMsg
	saveTaskState(s.stateFile, s.state)
	s.eng.RecordTaskPerf(s.state)

	evKind := EventTaskFailed
	switch status {
	case "done":
		evKind = EventTaskDone
	case "timeout":
		evKind = EventTaskTimeout
	case "cancelled":
		evKind = EventTaskCancelled
	}
	s.eng.emit(Event{
		Kind:       evKind,
		Timestamp:  doneTime,
		TaskID:     s.taskID,
		Dir:        s.projectDir,
		ResultPath: s.resultPath,
		Title:      firstNonEmptyStr(s.state.ConvTitle, filepath.Base(s.projectDir)),
		Message:    errMsg,
		ElapsedSec: el,
		ExitCode:   rc,
	})

	return RunResult{
		ExitCode:   rc,
		TaskID:     s.taskID,
		ResultPath: s.resultPath,
		ResultText: resultText,
		Status:     status,
		AppState:   appState,
		MountDir:   s.projectDir,
		ElapsedSec: el,
		Error:      errMsg,
		StateFile:  s.stateFile,
	}
}

func ensureResultFileWithDone(resultPath, fallbackText string) (string, error) {
	if done, _ := CheckResultDone(resultPath); done {
		raw, err := os.ReadFile(resultPath)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	}

	body := strings.TrimSpace(fallbackText)
	if body == "" {
		if existing, err := os.ReadFile(resultPath); err == nil && strings.TrimSpace(string(existing)) != "" {
			body = strings.TrimSpace(string(existing))
		}
	}
	if body == "" {
		return "", fmt.Errorf("未生成结果内容且 %s 不存在或为空", resultPath)
	}

	formatted := strings.TrimRight(body, "\r\n") + "\n\nDONE\n"
	if err := os.MkdirAll(filepath.Dir(resultPath), 0o700); err != nil {
		return "", err
	}
	if err := AtomicWriteFile(resultPath, []byte(formatted), 0o600); err != nil {
		return "", err
	}
	return formatted, nil
}

func buildHeadlessPrompt(projectDir, briefPath, resultPath, briefText string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "工作目录：%s\n", projectDir)
	fmt.Fprintf(&b, "任务书路径：%s\n", briefPath)
	fmt.Fprintf(&b, "结果输出路径：%s\n\n", resultPath)
	b.WriteString("请严格在工作目录内按以下任务书完成全部改动与验证。\n")
	fmt.Fprintf(&b, "完成后将最终结果报告写入 %s，并在最后一行单独写 DONE。\n\n", resultPath)
	b.WriteString("=== 任务书内容 ===\n")
	b.WriteString(strings.TrimSpace(briefText))
	b.WriteString("\n")
	return b.String()
}
