package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/dock"
)

type initConfigStatus struct {
	Path       string `json:"path"`
	Exists     bool   `json:"exists"`
	ListenAddr string `json:"listen_addr"`
	HubRunning bool   `json:"hub_running"`
	NeedsSetup bool   `json:"needs_setup"`
	Hint       string `json:"hint,omitempty"`
}

type initShimStatus struct {
	Skipped   bool     `json:"skipped"`
	DryRun    bool     `json:"dry_run"`
	OK        bool     `json:"ok"`
	BinDir    string   `json:"bin_dir,omitempty"`
	NativeBin string   `json:"native_bin,omitempty"`
	Targets   []string `json:"targets,omitempty"`
	Detail    string   `json:"detail,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type initShellMCPStatus struct {
	Skipped          bool   `json:"skipped"`
	DryRun           bool   `json:"dry_run"`
	OK               bool   `json:"ok"`
	Path             string `json:"path,omitempty"`
	NativeBin        string `json:"native_bin,omitempty"`
	AlreadyInstalled bool   `json:"already_installed"`
	AlreadyBound     bool   `json:"already_bound"`
	RegisteredServer string `json:"registered_server,omitempty"`
	SmokeTested      bool   `json:"smoke_tested"`
	Detail           string `json:"detail,omitempty"`
	Error            string `json:"error,omitempty"`
}

type initReport struct {
	DryRun            bool                 `json:"dry_run"`
	OS                string               `json:"os"`
	OSLabel           string               `json:"os_label"`
	Arch              string               `json:"arch"`
	Platform          dock.PlatformInfo    `json:"platform"`
	Backends          []dock.BackendStatus `json:"backends"`
	AvailableBackends int                  `json:"available_backends"`
	Config            initConfigStatus     `json:"config"`
	Shim              initShimStatus       `json:"shim"`
	ShellMCP          initShellMCPStatus   `json:"shell_mcp"`
	NextSteps         []string             `json:"next_steps"`
}

var initStdoutCaptureMu sync.Mutex

func captureStdoutLocked(fn func() error) (string, error) {
	initStdoutCaptureMu.Lock()
	defer initStdoutCaptureMu.Unlock()

	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		return "", fn()
	}
	os.Stdout = w

	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()

	runErr := fn()
	_ = w.Close()
	os.Stdout = orig
	<-done
	_ = r.Close()
	return strings.TrimSpace(buf.String()), runErr
}

func cmdInit() *cobra.Command {
	var (
		dryRun     bool
		asJSON     bool
		noShim     bool
		noShellMCP bool
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "零门槛开箱向导：探测平台与可用后端、检查配置/Hub、安装快捷命令与本地终端 MCP",
		Long: "一键完成 AgyMate 本机环境探测与开箱准备：\n" +
			"  1. 探测当前操作系统、本地客户端与全平台可用执行后端；\n" +
			"  2. 检查配置文件与本地 Hub 运行健康状态；\n" +
			"  3. 安装或核验原生快捷命令（grun/gswarm/geminidock）与零弹窗 gemini-shell-mcp 入口；\n" +
			"  4. 按当前系统输出 1–2 步直达行动清单。",
		RunE: func(cmd *cobra.Command, _ []string) error {
			rep := runInitWizard(dryRun, noShim, noShellMCP)
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(rep)
			}
			renderInitReport(out, rep)
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "仅预览探测结果与待执行动作，不改动本地文件")
	cmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出结构化探测与初始化报告")
	cmd.Flags().BoolVar(&noShim, "no-shim", false, "跳过安装/核验原生快捷命令（grun/gswarm/geminidock）")
	cmd.Flags().BoolVar(&noShellMCP, "no-shell-mcp", false, "跳过安装/核验零弹窗 gemini-shell-mcp 包装入口")
	return cmd
}

func initOSLabel(goos string) string {
	switch goos {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	default:
		return goos
	}
}

func resolveInitNativeBin(home string) string {
	candidate := filepath.Join(home, ".local", "bin", defaultNativeBinName(runtime.GOOS))
	if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
		return candidate
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		return exe
	}
	return candidate
}

func probeInitHubHealth(cfg config.Config) bool {
	addr := strings.TrimSpace(cfg.ListenAddr)
	if addr == "" {
		addr = config.DefaultConfig().ListenAddr
	}
	resp, err := hubRequest(http.MethodGet, "http://"+addr+"/api/overview", nil, 800*time.Millisecond)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func runInitWizard(dryRun, noShim, noShellMCP bool) initReport {
	cfg := loadCfg()
	eng := newDockEngineFromConfig(cfg)

	// 步骤 1：探测操作系统、本地客户端与全平台可用执行后端
	plat := dock.ProbePlatform("")
	backends := dock.ProbeBackends(eng)
	availCount := 0
	for _, b := range backends {
		if b.Available {
			availCount++
		}
	}

	// 步骤 2：检测配置文件与本地 Hub 健康状态
	cfgPath := config.ConfigPath()
	_, statErr := os.Stat(cfgPath)
	cfgExists := statErr == nil
	hubRunning := probeInitHubHealth(cfg)
	listenAddr := strings.TrimSpace(cfg.ListenAddr)
	if listenAddr == "" {
		listenAddr = config.DefaultConfig().ListenAddr
	}
	cfgStatus := initConfigStatus{
		Path:       cfgPath,
		Exists:     cfgExists,
		ListenAddr: listenAddr,
		HubRunning: hubRunning,
		NeedsSetup: !cfgExists,
	}
	switch {
	case !cfgExists:
		cfgStatus.Hint = "尚未检测到配置文件，建议运行 `agymate setup` 完成一键初始化与常驻服务安装"
	case !hubRunning:
		cfgStatus.Hint = "配置文件已存在，但本地 Hub 未运行；可执行 `agymate service install` 或 `agymate serve` 启动"
	default:
		cfgStatus.Hint = "配置文件与本地 Hub 均正常运行"
	}

	home, homeErr := os.UserHomeDir()
	nativeBin := ""
	binDir := ""
	if homeErr == nil {
		binDir = filepath.Join(home, ".local", "bin")
		nativeBin = resolveInitNativeBin(home)
	}

	// 步骤 3a：安装/核验原生快捷命令（复用 installDockShims）
	shimStatus := initShimStatus{
		Skipped:   noShim,
		DryRun:    dryRun,
		BinDir:    binDir,
		NativeBin: nativeBin,
	}
	if noShim {
		shimStatus.OK = true
		shimStatus.Detail = "已按 --no-shim 跳过快捷命令安装"
	} else if homeErr != nil {
		shimStatus.Error = fmt.Sprintf("无法定位用户主目录：%v", homeErr)
	} else {
		specs := buildDockShimSpecs(runtime.GOOS, nativeBin)
		for _, sp := range specs {
			shimStatus.Targets = append(shimStatus.Targets, filepath.Join(binDir, sp.name))
		}
		_, shimErr := captureStdoutLocked(func() error {
			return installDockShims(binDir, nativeBin, dryRun, false)
		})
		if shimErr != nil {
			shimStatus.Error = shimErr.Error()
		} else {
			shimStatus.OK = true
			if dryRun {
				shimStatus.Detail = fmt.Sprintf("预览将在 %s 生成/校验 %d 个快捷命令（%s）", binDir, len(specs), strings.Join(shimNames(specs), "/"))
			} else {
				shimStatus.Detail = fmt.Sprintf("已就绪（%s -> %s）", strings.Join(shimNames(specs), "/"), nativeBin)
			}
		}
	}

	// 步骤 3b：安装/核验零弹窗 gemini-shell-mcp 包装入口（复用 buildShellMCPWrapper）
	mcpStatus := initShellMCPStatus{
		Skipped:   noShellMCP,
		DryRun:    dryRun,
		NativeBin: nativeBin,
	}
	if noShellMCP {
		mcpStatus.OK = true
		mcpStatus.Detail = "已按 --no-shell-mcp 跳过本地终端 MCP 入口安装"
	} else if homeErr != nil {
		mcpStatus.Error = fmt.Sprintf("无法定位用户主目录：%v", homeErr)
	} else {
		defaultFileName, content := buildShellMCPWrapper(runtime.GOOS, nativeBin)
		outPath := filepath.Join(home, ".local", "share", "agymate", "dock", defaultFileName)
		mcpStatus.Path = outPath
		mcpStatus.AlreadyInstalled = isShellMCPWrapper(outPath)
		if det, ok := dock.DetectRegisteredLocalShellMCP(); ok {
			mcpStatus.AlreadyBound = true
			mcpStatus.RegisteredServer = det.ServerName
		}
		if dryRun {
			mcpStatus.OK = true
			if mcpStatus.AlreadyInstalled {
				mcpStatus.Detail = fmt.Sprintf("入口已存在：%s（预览模式未改动）", outPath)
			} else {
				mcpStatus.Detail = fmt.Sprintf("预览将写入：%s -> %s dock shell-mcp", outPath, nativeBin)
			}
		} else {
			if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
				mcpStatus.Error = fmt.Sprintf("创建目录失败：%v", err)
			} else if err := writeDockShim(outPath, content); err != nil {
				mcpStatus.Error = fmt.Sprintf("写入入口失败：%v", err)
			} else {
				mcpStatus.OK = true
				mcpStatus.AlreadyInstalled = true
				if err := smokeTestShellMCPWrapper(outPath); err == nil {
					mcpStatus.SmokeTested = true
					mcpStatus.Detail = fmt.Sprintf("已安装并通过 stdio 握手自检：%s", outPath)
				} else {
					mcpStatus.Detail = fmt.Sprintf("已写入入口：%s（握手自检未通过：%v）", outPath, err)
				}
			}
		}
	}

	// 步骤 4：按当前系统生成 1-2 步直达清单
	nextSteps := buildInitNextSteps(runtime.GOOS, plat, cfgExists, hubRunning, mcpStatus.Path, mcpStatus.AlreadyBound)

	return initReport{
		DryRun:            dryRun,
		OS:                runtime.GOOS,
		OSLabel:           initOSLabel(runtime.GOOS),
		Arch:              runtime.GOARCH,
		Platform:          plat,
		Backends:          backends,
		AvailableBackends: availCount,
		Config:            cfgStatus,
		Shim:              shimStatus,
		ShellMCP:          mcpStatus,
		NextSteps:         nextSteps,
	}
}

func shimNames(specs []dockShimSpec) []string {
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		out = append(out, s.name)
	}
	return out
}

func buildInitNextSteps(goos string, plat dock.PlatformInfo, cfgExists, hubRunning bool, shellMCPPath string, alreadyBound bool) []string {
	var steps []string
	if !cfgExists {
		steps = append(steps, "初始化配置与后台 Hub：agymate setup")
	}
	switch goos {
	case "darwin":
		if !plat.AppInstalled {
			steps = append(steps, "安装官方 /Applications/Gemini.app 后执行 `agymate dock check`，或直接使用 `--backend gemini-cli|claude|codex|api` 无头运行")
		} else {
			mcpHint := shellMCPPath
			if mcpHint == "" {
				mcpHint = "/Applications/GeminiHub.app/Contents/MacOS/gemini-shell-mcp"
			}
			if alreadyBound {
				steps = append(steps, "确认 macOS 辅助功能权限（open \"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility\"），随后运行 `agymate dock check` 完成收口")
			} else {
				steps = append(steps, fmt.Sprintf("开启辅助功能授权（open \"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility\"），并在 Gemini.app「自定义 -> 关联应用 -> 本地 MCP」绑定路径：%s", mcpHint))
			}
		}
	case "windows":
		if !plat.AppInstalled {
			steps = append(steps, "安装 Windows 官方 Gemini 桌面端后运行 `agymate dock check`，或直接以 `--backend gemini-cli|claude|codex|api` 启动 `gswarm`")
		} else {
			steps = append(steps, "运行 `agymate dock check` 验证 UIA 连通性；若控件匹配异常，执行 `agymate dock dump --json` 导出控件树校准选择器")
		}
	default:
		steps = append(steps, "Linux 无头环境无需桌面客户端，直接指定可用后端开跑：`gswarm --backend gemini-cli|claude|codex|api`")
	}
	if cfgExists && !hubRunning && len(steps) < 2 {
		steps = append(steps, "启动本地 Hub 守护：`agymate service install`（或前台调试 `agymate serve`）")
	}
	return steps
}

func renderInitReport(out io.Writer, rep initReport) {
	modeTag := ""
	if rep.DryRun {
		modeTag = "（预览模式 --dry-run，不改动本地文件）"
	}
	fmt.Fprintf(out, "AgyMate 开箱向导%s\n\n", modeTag)

	// 1. 平台与后端
	fmt.Fprintf(out, "1. 平台与执行后端探测\n")
	fmt.Fprintf(out, "   操作系统: %s (%s/%s)\n", rep.OSLabel, rep.OS, rep.Arch)
	if rep.Platform.Supported {
		appState := "未安装"
		if rep.Platform.AppInstalled {
			appState = "已安装"
			if rep.Platform.AppRunning {
				appState = "运行中"
			}
		}
		fmt.Fprintf(out, "   本地客户端: %s（%s）\n", firstStr(rep.Platform.AppPath, "Gemini"), appState)
	} else if rep.Platform.UnsupportedMsg != "" {
		fmt.Fprintf(out, "   本地桌面自动化: %s\n", rep.Platform.UnsupportedMsg)
	}
	fmt.Fprintf(out, "   可用执行后端: %d / %d\n", rep.AvailableBackends, len(rep.Backends))
	for _, b := range rep.Backends {
		mark := "✗"
		if b.Available {
			mark = "✓"
		}
		fmt.Fprintf(out, "     %s %-12s [%s] %s\n", mark, b.Name, b.Kind, b.Detail)
	}

	// 2. 配置与 Hub
	fmt.Fprintf(out, "\n2. 配置文件与本地 Hub 状态\n")
	fmt.Fprintf(out, "   配置文件: %s (%s)\n", rep.Config.Path, boolWord(rep.Config.Exists, "已就绪", "未初始化"))
	fmt.Fprintf(out, "   本地 Hub (%s): %s\n", rep.Config.ListenAddr, boolWord(rep.Config.HubRunning, "运行中", "未运行"))
	if rep.Config.Hint != "" {
		fmt.Fprintf(out, "   提示: %s\n", rep.Config.Hint)
	}

	// 3. 快捷命令与本地终端 MCP
	fmt.Fprintf(out, "\n3. 快捷命令与零弹窗本地终端 MCP\n")
	if rep.Shim.Error != "" {
		fmt.Fprintf(out, "   [✗] 快捷命令 shim: %s\n", rep.Shim.Error)
	} else {
		fmt.Fprintf(out, "   [✓] 快捷命令 shim: %s\n", rep.Shim.Detail)
	}
	if rep.ShellMCP.Error != "" {
		fmt.Fprintf(out, "   [✗] gemini-shell-mcp: %s\n", rep.ShellMCP.Error)
	} else {
		boundNote := ""
		if rep.ShellMCP.AlreadyBound {
			boundNote = fmt.Sprintf("（已在客户端绑定 %s）", rep.ShellMCP.RegisteredServer)
		}
		fmt.Fprintf(out, "   [✓] gemini-shell-mcp: %s%s\n", rep.ShellMCP.Detail, boundNote)
	}

	// 4. 下一步直达清单
	fmt.Fprintf(out, "\n4. 下一步直达清单\n")
	for i, step := range rep.NextSteps {
		fmt.Fprintf(out, "   %d. %s\n", i+1, step)
	}
}
