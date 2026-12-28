package dock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var cliBackendOutputCap = 10 * 1024 * 1024

// CLIBackend executes tasks via headless coding CLIs (gemini-cli, claude, codex)
// across macOS, Windows, and Linux.
type CLIBackend struct {
	name string
}

// NewCLIBackend constructs a CLIBackend for BackendGeminiCLI, BackendClaude, or BackendCodex.
func NewCLIBackend(name string) *CLIBackend {
	return &CLIBackend{name: NormalizeBackend(name)}
}

// Name returns the canonical backend identifier.
func (b *CLIBackend) Name() string {
	return b.name
}

// Kind returns "cli".
func (b *CLIBackend) Kind() string {
	return "cli"
}

func (b *CLIBackend) envOverrideKey() string {
	switch b.name {
	case BackendGeminiCLI:
		return "AGYMATE_BACKEND_GEMINI_BIN"
	case BackendClaude:
		return "AGYMATE_BACKEND_CLAUDE_BIN"
	case BackendCodex:
		return "AGYMATE_BACKEND_CODEX_BIN"
	default:
		return ""
	}
}

func (b *CLIBackend) defaultBinaryName() string {
	switch b.name {
	case BackendGeminiCLI:
		return "gemini"
	case BackendClaude:
		return "claude"
	case BackendCodex:
		return "codex"
	default:
		return ""
	}
}

func (b *CLIBackend) resolveBinary() (string, string) {
	envKey := b.envOverrideKey()
	if envKey != "" {
		if override := strings.TrimSpace(os.Getenv(envKey)); override != "" {
			expanded := configExpandPath(override)
			if strings.ContainsRune(expanded, filepath.Separator) || strings.ContainsRune(expanded, '/') {
				if st, err := os.Stat(expanded); err == nil && !st.IsDir() {
					return expanded, fmt.Sprintf("环境变量 %s 指定：%s", envKey, expanded)
				}
				return "", fmt.Sprintf("环境变量 %s 指向的可执行文件不存在：%s", envKey, expanded)
			}
			if found, err := exec.LookPath(expanded); err == nil {
				return found, fmt.Sprintf("环境变量 %s 指定：%s", envKey, found)
			}
			return "", fmt.Sprintf("环境变量 %s 指定的命令未找到：%s", envKey, expanded)
		}
	}

	binName := b.defaultBinaryName()
	if binName == "" {
		return "", fmt.Sprintf("不支持的 CLI 后端：%s", b.name)
	}
	found, err := exec.LookPath(binName)
	if err != nil {
		return "", fmt.Sprintf("PATH 中未找到 `%s` 可执行文件", binName)
	}
	return found, fmt.Sprintf("已检测到 `%s`：%s", binName, found)
}

// Available reports whether the backing CLI binary is present and invocable.
func (b *CLIBackend) Available(_ *Engine) (bool, string) {
	exe, detail := b.resolveBinary()
	return exe != "", detail
}

func (b *CLIBackend) buildArgs(prompt, model string) []string {
	cleanModel := sanitizeHeadlessModel(model)
	switch b.name {
	case BackendGeminiCLI:
		args := []string{"-p", prompt, "--yolo"}
		if cleanModel != "" {
			args = append(args, "-m", cleanModel)
		}
		return args
	case BackendClaude:
		args := []string{"-p", prompt, "--dangerously-skip-permissions"}
		if cleanModel != "" {
			args = append(args, "--model", cleanModel)
		}
		return args
	case BackendCodex:
		args := []string{"exec", prompt, "--full-auto"}
		if cleanModel != "" {
			args = append(args, "-m", cleanModel)
		}
		return args
	default:
		return []string{prompt}
	}
}

// Run executes the task via the configured CLI tool with full .gemini-task/<task_id>/ compatibility.
func (b *CLIBackend) Run(ctx context.Context, eng *Engine, opts RunOptions) RunResult {
	if ctx == nil {
		ctx = context.Background()
	}
	binPath, detail := b.resolveBinary()
	if binPath == "" {
		return RunResult{
			ExitCode: ExitAppUnavailable,
			Status:   "failed",
			AppState: "failed",
			Error:    fmt.Sprintf("CLI 后端 %s 不可用：%s", b.name, detail),
		}
	}

	setup, earlyErr := prepareHeadlessTask(eng, b.name, opts)
	if earlyErr != nil {
		return *earlyErr
	}

	prompt := buildHeadlessPrompt(setup.projectDir, setup.briefDst, setup.resultPath, setup.briefText)
	setup.state.Prompt = prompt
	saveTaskState(setup.stateFile, setup.state)

	timeoutDur := time.Duration(setup.timeoutMin * float64(time.Minute))
	rctx, cancel := context.WithTimeout(ctx, timeoutDur)
	defer cancel()

	args := b.buildArgs(prompt, opts.Model)
	cmd := exec.Command(binPath, args...)
	cmd.Dir = setup.projectDir
	cmd.Env = buildShellMCPEnv()
	configureShellExecCmd(cmd)

	stdout := newCappedBuffer(cliBackendOutputCap)
	stderr := newCappedBuffer(cliBackendOutputCap)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		msg := fmt.Sprintf("CLI 后端 %s 启动失败：%v", b.name, err)
		return setup.finalize(ExitHelperError, "failed", "failed", "", msg)
	}

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
	}()

	var runErr error
	select {
	case runErr = <-doneCh:
	case <-rctx.Done():
		killShellExecProcessGroup(cmd)
		select {
		case runErr = <-doneCh:
		case <-time.After(2 * time.Second):
		}
	}

	stdoutBytes, _ := stdout.snapshot()
	stderrBytes, _ := stderr.snapshot()

	if errors.Is(rctx.Err(), context.DeadlineExceeded) {
		msg := fmt.Sprintf("CLI 后端 %s 执行超时（超过 %.2f 分钟）", b.name, setup.timeoutMin)
		return setup.finalize(ExitTimeout, "timeout", "failed", "", msg)
	}
	if ctx.Err() != nil {
		msg := fmt.Sprintf("CLI 后端 %s 任务被中断：%v", b.name, ctx.Err())
		return setup.finalize(ExitInterrupted, "cancelled", "failed", "", msg)
	}

	if runErr != nil {
		rc := ExitHelperError
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.ExitCode() != 0 {
			rc = exitErr.ExitCode()
		}
		errOut := strings.TrimSpace(string(stderrBytes))
		if errOut == "" {
			errOut = strings.TrimSpace(string(stdoutBytes))
		}
		if len(errOut) > 1000 {
			errOut = errOut[:1000] + "..."
		}
		msg := fmt.Sprintf("CLI 后端 %s 退出失败（code=%d）：%s", b.name, rc, firstNonEmptyStr(errOut, runErr.Error()))
		return setup.finalize(rc, "failed", "failed", "", msg)
	}

	resText, err := ensureResultFileWithDone(setup.resultPath, string(stdoutBytes))
	if err != nil {
		msg := fmt.Sprintf("CLI 后端 %s 退出码为 0，但写入结果文件失败：%v", b.name, err)
		return setup.finalize(ExitHelperError, "failed", "failed", "", msg)
	}
	return setup.finalize(ExitOK, "done", "done", resText, "")
}
